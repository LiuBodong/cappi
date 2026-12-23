package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LiuBodong/cappi/internal/tools"
)

type server struct {
	entry
	session   *sdk.ClientSession
	listed    []*sdk.Tool
	tools     []tools.Tool
	resources bool
}

type Runtime struct {
	Tools              []tools.Tool
	fileWarnings       []string
	servers            []*server
	images             bool
	home, cwd, version string
}

// Open connects independently so one broken server cannot hide healthy tools.
func Open(ctx context.Context, home, cwd, version string, images bool) *Runtime {
	entries, warnings := load(home, cwd)
	r := &Runtime{fileWarnings: warnings, images: images, home: home, cwd: cwd, version: version}
	var group sync.WaitGroup
	for _, e := range entries {
		s := &server{entry: e}
		r.servers = append(r.servers, s)
		if s.err != nil || s.config.Enabled != nil && !*s.config.Enabled {
			continue
		}
		group.Go(func() { s.err = s.connect(ctx, cwd, version) })
	}
	group.Wait()
	used := map[string]bool{}
	for _, s := range r.servers {
		if s.session != nil {
			s.tools = serverTools(s, images, used)
		}
	}
	r.refreshTools()
	return r
}

func (r *Runtime) refreshTools() {
	r.Tools = nil
	var resources []*server
	for _, s := range r.servers {
		if s.session == nil {
			continue
		}
		r.Tools = append(r.Tools, s.tools...)
		if s.resources && s.config.Exposure != "hidden" {
			resources = append(resources, s)
		}
	}
	if len(resources) > 0 {
		r.Tools = append(r.Tools, resourceTools(resources, r.images)...)
	}
}

// SetImages 更新模型是否接受图片输入，并重建现有工具适配器的图片处理行为。
// 不需要重连 MCP 服务器。
func (r *Runtime) SetImages(images bool) {
	if r == nil || r.images == images {
		return
	}
	r.images = images
	used := map[string]bool{}
	for _, s := range r.servers {
		if s.session == nil {
			continue
		}
		s.tools = serverTools(s, images, used)
	}
	r.refreshTools()
}

func (s *server) connect(ctx context.Context, cwd, version string) error {
	ctx, cancel := context.WithTimeout(ctx, s.config.timeout())
	defer cancel()
	t, err := transport(s.config, cwd)
	if err != nil {
		return err
	}
	c := sdk.NewClient(&sdk.Implementation{Name: "cappi", Version: version}, nil)
	c.AddRoots(&sdk.Root{URI: (&url.URL{Scheme: "file", Path: cwd}).String()})
	protocol := "2025-11-25" // initialize first for compatibility with existing stdio servers.
	if s.config.Protocol == "2026-07-28" {
		protocol = s.config.Protocol
	}
	session, err := c.Connect(ctx, t, &sdk.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		return err
	}
	caps := session.InitializeResult().Capabilities
	if caps != nil && caps.Tools != nil {
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				session.Close()
				return fmt.Errorf("tools/list: %w", err)
			}
			if tool == nil || tool.Name == "" {
				session.Close()
				return errors.New("tools/list returned an unnamed tool")
			}
			schema, ok := tool.InputSchema.(map[string]any)
			if !ok || schema["type"] != "object" {
				session.Close()
				return fmt.Errorf("tool %q: expected an object inputSchema", tool.Name)
			}
			s.listed = append(s.listed, tool)
		}
	}
	s.session = session
	s.resources = caps != nil && caps.Resources != nil
	return nil
}

func transport(cfg ServerConfig, cwd string) (sdk.Transport, error) {
	if cfg.URL != "" {
		headers, err := expandValues(cfg.Headers)
		if err != nil {
			return nil, err
		}
		client := &http.Client{
			Transport: headerTransport(headers),
			// Never send configured credentials to a redirect target.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		return &sdk.StreamableClientTransport{
			Endpoint: cfg.URL, HTTPClient: client, DisableStandaloneSSE: true,
		}, nil
	}
	env, err := expandValues(cfg.Env)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	expandHome := func(p string) string {
		if strings.HasPrefix(p, "~/") {
			return filepath.Join(home, p[2:])
		}
		return p
	}
	dir := expandHome(cfg.Cwd)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	args := slices.Clone(cfg.Args)
	for i, a := range args {
		args[i] = expandHome(a)
	}
	cmd := exec.Command(expandHome(cfg.Command), args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = cmd.Environ()
	for _, k := range slices.Sorted(maps.Keys(env)) {
		cmd.Env = append(cmd.Env, k+"="+env[k])
	}
	return commandGroup{&sdk.CommandTransport{Command: cmd, TerminateDuration: time.Second}}, nil
}

// Package launchers can leave a child server holding the protocol pipes open.
// Let the SDK shut the launcher down first, then reap any remaining group members.
type commandGroup struct{ *sdk.CommandTransport }

func (t commandGroup) Connect(ctx context.Context) (sdk.Connection, error) {
	conn, err := t.CommandTransport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	pid := t.Command.Process.Pid
	return &groupConnection{Connection: conn, closeGroup: sync.OnceValue(func() error {
		err := conn.Close()
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return err
	})}, nil
}

type groupConnection struct {
	sdk.Connection
	closeGroup func() error
}

func (c *groupConnection) Close() error { return c.closeGroup() }

type headerTransport map[string]string

func (h headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (r *Runtime) Close() {
	for _, s := range r.servers {
		if s.session != nil {
			_ = s.session.Close()
		}
	}
}

// SetEnabled changes one server between agent turns. Publish a new catalog only
// after connection/discovery (on enable) and the source config update succeed.
func (r *Runtime) SetEnabled(ctx context.Context, name string, enabled bool) error {
	if r == nil {
		return errors.New("MCP disabled (--no-mcp)")
	}
	for i, s := range r.servers {
		if s.name != name {
			continue
		}
		if enabled {
			if s.session != nil {
				return nil
			}
			connected, err := r.enable(ctx, s)
			if err != nil {
				return err
			}
			r.servers[i] = connected
		} else {
			if s.config.Enabled != nil && !*s.config.Enabled {
				return nil
			}
			if err := setEntryEnabled(s.source, name, false); err != nil {
				return err
			}
			if s.session != nil {
				_ = s.session.Close()
			}
			s.config.Enabled = new(false)
			r.servers[i] = &server{entry: s.entry}
			r.servers[i].err = nil
		}
		r.refreshTools()
		return nil
	}
	return fmt.Errorf("unknown MCP server %q", name)
}

func (r *Runtime) enable(ctx context.Context, selected *server) (*server, error) {
	// Reread the effective config so edits made while disabled are used for this connection.
	entries, warnings := load(r.home, r.cwd)
	for _, e := range entries {
		if e.name != selected.name || e.source != selected.source {
			continue
		}
		if e.err != nil {
			return nil, fmt.Errorf("%s: %w", e.name, e.err)
		}
		s := &server{entry: e}
		if err := s.connect(ctx, r.cwd, r.version); err != nil {
			return nil, fmt.Errorf("%s: %w", e.name, err)
		}
		if err := setEntryEnabled(e.source, e.name, true); err != nil {
			_ = s.session.Close()
			return nil, err
		}
		s.config.Enabled = new(true)
		used := make(map[string]bool, len(r.Tools))
		for _, tool := range r.Tools {
			used[tool.Name()] = true
		}
		s.tools = serverTools(s, r.images, used)
		return s, nil
	}
	if len(warnings) > 0 {
		return nil, errors.New(strings.Join(warnings, "\n"))
	}
	return nil, fmt.Errorf("server %q no longer configured in %s", selected.name, selected.source)
}

func (r *Runtime) Warnings() []string {
	warnings := slices.Clone(r.fileWarnings)
	for _, s := range r.servers {
		if s.err != nil {
			warnings = append(warnings, fmt.Sprintf("%s (%s): %v", s.name, s.source, s.err))
		}
	}
	return warnings
}

type ServerInfo struct {
	Name, Source, State string
	Enabled             bool
}

func (r *Runtime) Servers() []ServerInfo {
	if r == nil {
		return nil
	}
	var servers []ServerInfo
	for _, s := range r.servers {
		state := "disabled"
		switch {
		case s.err != nil:
			state = "failed"
		case s.session != nil:
			state = fmt.Sprintf("connected · %d tools", len(s.tools))
			if s.resources && s.config.Exposure != "hidden" {
				state += " · resources"
			}
		}
		servers = append(servers, ServerInfo{Name: s.name, Source: s.source, State: state, Enabled: s.config.Enabled == nil || *s.config.Enabled})
	}
	return servers
}

// Status describes the current catalog without printing environment or header values.
func (r *Runtime) Status() string {
	if r == nil {
		return "MCP disabled (--no-mcp)"
	}
	var lines []string
	for i, info := range r.Servers() {
		s := r.servers[i]
		lines = append(lines, fmt.Sprintf("%s  %s  (%s)", info.Name, info.State, info.Source))
		if s.config.Description != "" {
			lines = append(lines, "  "+s.config.Description)
		}
		for _, tool := range s.tools {
			lines = append(lines, "  "+tool.Name())
		}
	}
	lines = append(lines, r.Warnings()...)
	if len(lines) == 0 {
		return "No MCP servers configured"
	}
	return strings.Join(lines, "\n")
}
