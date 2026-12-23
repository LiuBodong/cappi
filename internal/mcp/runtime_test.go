package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

func testServer() *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "test-server", Version: "1"}, &sdk.ServerOptions{PageSize: 1})
	schema := json.RawMessage(`{"type":"object","properties":{"message":{"type":"string"}},"required":["message"]}`)
	for _, name := range []string{"echo.text", "fail", "wait"} {
		s.AddTool(&sdk.Tool{Name: name, Description: "Test " + name, InputSchema: schema}, func(ctx context.Context, r *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			if name == "wait" {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
				}

			}
			var args struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal(r.Params.Arguments, &args); err != nil {
				return nil, err
			}
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: args.Message}}, IsError: name == "fail"}, nil
		})
	}
	for _, name := range []string{"one", "two"} {
		uri := "test:///" + name
		s.AddResource(&sdk.Resource{Name: name, URI: uri}, func(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, Text: name}}}, nil
		})
	}
	return s
}

// Re-exec the test binary as a real stdio server, keeping test logs off stdout.
func TestStdioHelper(t *testing.T) {
	if os.Getenv("CAPPI_MCP_TEST_HELPER") != "yes" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil || cwd != os.Getenv("CAPPI_MCP_EXPECT_CWD") {
		os.Exit(2)
	}
	if err := testServer().Run(context.Background(), &sdk.StdioTransport{}); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func TestStdioAndHTTPThroughRegistry(t *testing.T) {
	for _, transport := range []string{"stdio", "http"} {
		t.Run(transport, func(t *testing.T) {
			home, cwd := t.TempDir(), t.TempDir()
			cfg := ServerConfig{Timeout: 5}
			if transport == "stdio" {
				exe, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(cwd, "server")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("TEST_HELPER", "yes")
				cfg.Command = exe
				cfg.Args = []string{"-test.run=^TestStdioHelper$"}
				cfg.Cwd = "server"
				cfg.Env = map[string]string{"CAPPI_MCP_TEST_HELPER": "${TEST_HELPER}", "CAPPI_MCP_EXPECT_CWD": dir}
			} else {
				s := testServer()
				handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return s }, nil)
				h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "Bearer test" {
						http.Error(w, "bad token", 401)
						return
					}
					handler.ServeHTTP(w, r)
				}))
				defer h.Close()
				t.Setenv("TEST_TOKEN", "test")
				cfg.URL = h.URL
				cfg.Headers = map[string]string{"Authorization": "Bearer ${TEST_TOKEN}"}
			}
			path := Path(home, cwd, false)
			if err := SaveServer(path, "my-server", &cfg); err != nil {
				t.Fatal(err)
			}
			if err := SaveServer(path, "broken", &ServerConfig{Command: "/missing-mcp-binary"}); err != nil {
				t.Fatal(err)
			}
			runtime := Open(t.Context(), home, cwd, "test", false)
			defer runtime.Close()
			if warnings := runtime.Warnings(); len(warnings) != 1 || !strings.Contains(warnings[0], "broken") {
				t.Fatalf("unexpected diagnostics: %v", warnings)
			}
			registry := tools.NewRegistry(runtime.Tools...)
			decls := registry.Declarations()
			if len(decls) != 6 || decls[0].Name != "mcp__my_server__echo_text" || !strings.Contains(string(decls[0].Parameters), `"message"`) {
				t.Fatalf("unexpected tool catalog: %v", decls)
			}
			run := func(name, args string) tools.CallResult {
				return registry.RunBatch(t.Context(), []ai.ToolCall{{Name: name, ID: "id", Arguments: json.RawMessage(args)}})[0]
			}
			for _, tc := range []struct {
				name, args, want string
				isError          bool
			}{
				{"mcp__my_server__echo_text", `{"message":"hello"}`, "hello", false},
				{"mcp__my_server__fail", `{"message":"server error"}`, "server error", true},
				{"read_mcp_resource", `{"server":"my-server","uri":"test:///one"}`, "one", false},
			} {
				got := run(tc.name, tc.args)
				if got.Err != nil || got.Message.Text() != tc.want || got.Message.IsError != tc.isError || got.Message.ToolCallID != "id" {
					t.Fatalf("%s: %+v", tc.name, got)
				}
			}
			got := run("list_mcp_resources", `{}`)
			for _, v := range []string{"test:///one", "test:///two", `"server":"my-server"`} {
				if !strings.Contains(got.Message.Text(), v) {
					t.Errorf("resource list: %s", got.Message.Text())
				}
			}
			got = run("list_mcp_resources", `{"server":"my-server"}`)
			if !strings.Contains(got.Message.Text(), "nextCursor") {
				t.Errorf("single-server page: %s", got.Message.Text())
			}
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			cancelled := registry.RunBatch(ctx, []ai.ToolCall{{Name: "mcp__my_server__wait", Arguments: json.RawMessage(`{"message":"wait"}`)}})
			if cancelled[0].Err == nil {
				t.Fatal("blocking call ignored deadline")
			}
			if err := runtime.SetEnabled(t.Context(), "my-server", false); err != nil {
				t.Fatal(err)
			}
			if err := runtime.SetEnabled(t.Context(), "my-server", true); err != nil {
				t.Fatal(err)
			}
			registry = tools.NewRegistry(runtime.Tools...)
			if got := run("mcp__my_server__echo_text", `{"message":"reconnected"}`); got.Message.Text() != "reconnected" || got.Err != nil {
				t.Fatal(got)
			}
		})
	}
}

func TestProjectLoadsByDefaultAndOverridesUser(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	path := Path(home, cwd, false)
	cfg := ServerConfig{Command: "example", Env: map[string]string{"KEY": "preserved"}}
	if err := SaveServer(path, "demo", &cfg); err != nil {
		t.Fatal(err)
	}
	project := Path(home, cwd, true)
	if err := os.MkdirAll(filepath.Dir(project), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(project, []byte(`{"mcpServers":{"demo":{"enabled":false},"other":{"command":"project"},"bad":{"type":"sse","url":"https://example.com"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	entries, warnings := load(home, cwd)
	if len(warnings) != 0 || len(entries) != 3 || entries[0].err == nil || entries[1].config.Enabled == nil || *entries[1].config.Enabled || entries[1].config.Env["KEY"] != "preserved" || entries[2].config.Command != "project" {
		t.Fatal(entries, warnings)
	}
}

func TestProjectMcpJSONLoadsAndOverrides(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	if err := SaveServer(Path(home, cwd, false), "demo", &ServerConfig{Command: "global", Env: map[string]string{"KEY": "preserved"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".mcp.json"), []byte(`{"mcpServers":{"demo":{"enabled":false},"shared":{"command":"standard"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	project := Path(home, cwd, true)
	if err := os.MkdirAll(filepath.Dir(project), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(project, []byte(`{"mcpServers":{"shared":{"exposure":"hidden"},"local":{"command":"cappi"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	entries, warnings := load(home, cwd)
	if len(warnings) != 0 || len(entries) != 3 {
		t.Fatal(entries, warnings)
	}
	demo, local, shared := entries[0], entries[1], entries[2]
	if demo.name != "demo" || demo.config.Enabled == nil || *demo.config.Enabled || demo.config.Command != "global" || demo.config.Env["KEY"] != "preserved" {
		t.Fatalf("demo: %+v", demo)
	}
	if local.name != "local" || local.config.Command != "cappi" || local.source != project {
		t.Fatalf("local: %+v", local)
	}
	if shared.name != "shared" || shared.config.Command != "standard" || shared.config.Exposure != "hidden" || shared.source != project {
		t.Fatalf("shared: %+v", shared)
	}
}

func TestDisableOnlySelectedServer(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	s := testServer()
	h := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return s }, nil))
	defer h.Close()
	user, project := Path(home, cwd, false), Path(home, cwd, true)
	for _, name := range []string{"first", "second"} {
		if err := SaveServer(user, name, &ServerConfig{URL: h.URL}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(project), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(project, []byte(`{"mcpServers":{"first":{"exposure":"direct"}},"extra":42}`), 0600); err != nil {
		t.Fatal(err)
	}
	r := Open(t.Context(), home, cwd, "test", false)
	defer r.Close()
	if warnings := r.Warnings(); len(warnings) > 0 {
		t.Fatal(warnings)
	}
	if err := r.SetEnabled(t.Context(), "first", false); err != nil {
		t.Fatal(err)
	}
	info := r.Servers()
	if len(info) != 2 || info[0].Enabled || info[0].State != "disabled" || !info[1].Enabled {
		t.Fatalf("servers: %+v", info)
	}
	root, overrides, err := readDocument(project)
	if err != nil || string(root["extra"]) != "42" {
		t.Fatalf("project document: %v, %v", root, err)
	}
	var fields map[string]any
	if err := json.Unmarshal(overrides["first"], &fields); err != nil || len(fields) != 2 || fields["exposure"] != "direct" || fields["enabled"] != false {
		t.Fatalf("override changed: %v, %v", fields, err)
	}
	_, userServers, err := readDocument(user)
	if err != nil || strings.Contains(string(userServers["first"]), "enabled") {
		t.Fatalf("unexpected user config change: %v", err)
	}
	registry := tools.NewRegistry(r.Tools...)
	for _, decl := range registry.Declarations() {
		if strings.HasPrefix(decl.Name, "mcp__first__") {
			t.Fatalf("disabled tool declared: %s", decl.Name)
		}
	}
	results := registry.RunBatch(t.Context(), []ai.ToolCall{
		{Name: "mcp__second__echo_text", Arguments: json.RawMessage(`{"message":"still connected"}`)},
		{Name: "read_mcp_resource", Arguments: json.RawMessage(`{"server":"first","uri":"test:///one"}`)},
		{Name: "read_mcp_resource", Arguments: json.RawMessage(`{"server":"second","uri":"test:///two"}`)},
	})
	if results[0].Message.Text() != "still connected" || !results[1].Message.IsError || results[2].Message.Text() != "two" {
		t.Fatal(results)
	}
	secondSession := r.servers[1].session
	if err := r.SetEnabled(t.Context(), "first", true); err != nil {
		t.Fatal(err)
	}
	if r.servers[1].session != secondSession {
		t.Fatal("unrelated server reconnected")
	}
	registry = tools.NewRegistry(r.Tools...)
	restored := registry.RunBatch(t.Context(), []ai.ToolCall{
		{Name: "mcp__first__echo_text", Arguments: json.RawMessage(`{"message":"back"}`)},
		{Name: "read_mcp_resource", Arguments: json.RawMessage(`{"server":"first","uri":"test:///one"}`)},
	})
	if restored[0].Message.Text() != "back" || restored[1].Message.Text() != "one" {
		t.Fatal(restored)
	}
	_, overrides, err = readDocument(project)
	if err != nil {
		t.Fatal(err)
	}
	fields = nil
	if err := json.Unmarshal(overrides["first"], &fields); err != nil || len(fields) != 2 || fields["enabled"] != true || fields["exposure"] != "direct" {
		t.Fatalf("unexpected override: %v (%v)", fields, err)
	}
	if err := r.SetEnabled(t.Context(), "first", false); err != nil {
		t.Fatal(err)
	}
	// A failed config write must leave the live session usable.
	if err := os.Rename(user, user+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(t.Context(), "second", false); err == nil || !r.Servers()[1].Enabled {
		t.Fatal("disable unexpectedly applied")
	}
	if err := os.Rename(user+".bak", user); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(t.Context(), "second", false); err != nil {
		t.Fatal(err)
	}
	if len(r.Tools) != 0 {
		t.Fatalf("tools after disabling last server: %v", r.Tools)
	}
	reopened := Open(t.Context(), home, cwd, "test", false)
	defer reopened.Close()
	if len(reopened.Tools) != 0 || len(reopened.Warnings()) != 0 {
		t.Fatal(reopened.Status())
	}
}

func TestToolNamesAndExposure(t *testing.T) {
	s := &server{entry: entry{name: "dev", config: ServerConfig{ToolExposure: map[string]string{"private": "hidden"}}}}
	for _, name := range []string{"a.b", "a_b", strings.Repeat("z", 80), "private"} {
		s.listed = append(s.listed, &sdk.Tool{Name: name})
	}
	got := serverTools(s, false, map[string]bool{})
	seen := map[string]bool{}
	for _, tool := range got {
		name := tool.Name()
		if seen[name] || len(name) > 64 || unsafeName.MatchString(name) || !strings.HasPrefix(name, "mcp__dev__") || strings.Contains(name, "private") {
			t.Fatalf("invalid model tool name %q", name)
		}
		seen[name] = true
	}
	if len(seen) != 3 {
		t.Fatal(seen)
	}
}
