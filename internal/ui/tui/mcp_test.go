package tui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LiuBodong/cappi/internal/mcp"
)

func TestMCPPickerTogglesSelectedServer(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	path := mcp.Path(home, cwd, true)
	for _, name := range []string{"first", "second"} {
		if err := mcp.SaveServer(path, name, &mcp.ServerConfig{Command: filepath.Join(cwd, "missing")}); err != nil {
			t.Fatal(err)
		}
	}
	r := mcp.Open(t.Context(), home, cwd, "test", false)
	defer r.Close()
	m := testModel(t, Config{Cwd: cwd, MCP: r, SetMCPEnabled: func(name string, enabled bool) error {
		return r.SetEnabled(t.Context(), name, enabled)
	}})
	m.cmdMCP("")
	if m.picker == nil || len(m.picker.items) != 2 {
		t.Fatal("expected a server picker")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	servers := r.Servers()
	if m.picker != nil || !servers[0].Enabled || servers[1].Enabled {
		t.Fatalf("selection was not applied: %+v", servers)
	}
	m.cmdMCP("enable second")
	if r.Servers()[1].Enabled {
		t.Fatal("failed enable changed live state")
	}
	service := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	h := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return service }, nil))
	t.Cleanup(h.Close)
	if err := mcp.SaveServer(path, "second", &mcp.ServerConfig{URL: h.URL, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	m.cmdMCP("")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !r.Servers()[1].Enabled || r.Servers()[1].State != "connected · 0 tools" {
		t.Fatal(r.Status())
	}
}
