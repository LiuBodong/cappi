// Package mcp connects configured MCP servers to cappi's tool registry.
package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ServerConfig struct {
	Type         string            `json:"type,omitempty"`
	Command      string            `json:"command,omitempty"`
	Args         []string          `json:"args,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	Cwd          string            `json:"cwd,omitempty"`
	URL          string            `json:"url,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Enabled      *bool             `json:"enabled,omitempty"`
	Timeout      int               `json:"timeout,omitempty"`
	Protocol     string            `json:"protocol,omitempty"`
	Description  string            `json:"description,omitempty"`
	Exposure     string            `json:"exposure,omitempty"`
	ToolExposure map[string]string `json:"toolExposure,omitempty"`
}

var serverName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var variable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func (s ServerConfig) validate(name string) error {
	if !serverName.MatchString(name) {
		return errors.New("server name must use letters, digits, '_' or '-'")
	}
	if (s.Command == "") == (s.URL == "") {
		return errors.New("set exactly one of command and url")
	}
	if s.Command != "" {
		if s.Type != "" && s.Type != "stdio" || len(s.Headers) != 0 {
			return errors.New("command requires stdio and does not accept headers")
		}
	} else {
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return errors.New("url must be an HTTP(S) URL without user info")
		}
		if s.Type != "" && s.Type != "http" && s.Type != "streamable-http" || len(s.Args) > 0 || len(s.Env) > 0 || s.Cwd != "" {
			return errors.New("url requires streamable HTTP and does not accept args, env or cwd")
		}
	}
	if s.Timeout < 0 || int64(s.Timeout) > int64((1<<63-1)/time.Second) {
		return errors.New("invalid timeout in seconds")
	}
	if s.Protocol != "" && s.Protocol != "auto" && s.Protocol != "2026-07-28" {
		return errors.New("protocol must be auto or 2026-07-28")
	}
	if s.Exposure != "" && s.Exposure != "direct" && s.Exposure != "hidden" {
		return errors.New("supported exposure modes: direct, hidden")
	}
	for tool, mode := range s.ToolExposure {
		if strings.Contains(tool, "*") || (mode != "direct" && mode != "hidden") {
			return errors.New("toolExposure requires exact names and direct or hidden exposure")
		}
	}
	return nil
}

func (s ServerConfig) timeout() time.Duration {
	if s.Timeout == 0 {
		return time.Minute
	}
	return time.Duration(s.Timeout) * time.Second
}

func Path(home, cwd string, local bool) string {
	if local {
		return filepath.Join(cwd, ".cappi", "mcp.json")
	}
	return filepath.Join(home, "mcp.json")
}

type entry struct {
	name, source string
	config       ServerConfig
	err          error
}

// readDocument retains unrelated fields for add/remove. Never rewrite malformed files.
func readDocument(path string) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	root := map[string]json.RawMessage{}
	servers := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return root, servers, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if err = json.Unmarshal(data, &root); err != nil || root == nil {
		return nil, nil, errors.New("expected a JSON object")
	}
	if raw, ok := root["mcpServers"]; ok {
		if err = json.Unmarshal(raw, &servers); err != nil || servers == nil {
			return nil, nil, errors.New("mcpServers must be an object")
		}
	}
	return root, servers, nil
}

func load(home, cwd string) ([]entry, []string) {
	entries := map[string]entry{}
	var diagnostics []string
	sources := []struct {
		path  string
		local bool
	}{
		{Path(home, cwd, false), false},
		{filepath.Join(cwd, ".mcp.json"), true},
		{Path(home, cwd, true), true},
	}
	seen := map[string]bool{}
	for _, src := range sources {
		path, local := src.path, src.local
		if seen[path] {
			continue
		}
		seen[path] = true
		_, raw, err := readDocument(path)
		if err != nil {
			diagnostics = append(diagnostics, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		for name, data := range raw {
			e := entry{name: name, source: path}
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.DisallowUnknownFields()
			if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
				e.err = errors.New("server configuration must be an object")
			} else {
				e.err = dec.Decode(&e.config)
			}
			s := e.config
			// A project may change a user's exposure/enabled flags without copying credentials.
			if base, ok := entries[name]; local && ok && base.err == nil && e.err == nil && s.Type == "" && s.Command == "" && s.URL == "" {
				var fields map[string]json.RawMessage
				_ = json.Unmarshal(data, &fields)
				for key := range fields {
					if key != "enabled" && key != "exposure" && key != "toolExposure" {
						e.err = fmt.Errorf("invalid project override field %q", key)
						break
					}
				}
				e.config = base.config
				if s.Enabled != nil {
					e.config.Enabled = s.Enabled
				}
				if s.Exposure != "" {
					e.config.Exposure = s.Exposure
				}
				if s.ToolExposure != nil {
					e.config.ToolExposure = s.ToolExposure
				}
			}
			if e.err == nil {
				e.err = e.config.validate(name)
			}
			entries[name] = e
		}
	}
	var out []entry
	namespaces := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		e := entries[name]
		ns := strings.ReplaceAll(name, "-", "_")
		if other, ok := namespaces[ns]; ok {
			e.err = fmt.Errorf("namespace conflicts with %q", other)
		} else if e.err == nil {
			namespaces[ns] = name
		}
		out = append(out, e)
	}
	return out, diagnostics
}

// SaveServer atomically changes one entry. A nil config removes it.
func SaveServer(path, name string, cfg *ServerConfig) error {
	if cfg != nil {
		if err := cfg.validate(name); err != nil {
			return err
		}
	}
	root, servers, err := readDocument(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if cfg == nil {
		if _, ok := servers[name]; !ok {
			return fmt.Errorf("server %q not found in %s", name, path)
		}
		delete(servers, name)
	} else {
		servers[name], err = json.Marshal(cfg)
		if err != nil {
			return err
		}
	}
	return writeDocument(path, root, servers)
}

// setEntryEnabled patches the source entry, which may be a project override with
// no command or URL. Never serialize the merged config (it may contain user credentials).
func setEntryEnabled(path, name string, enabled bool) error {
	root, servers, err := readDocument(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	raw, ok := servers[name]
	if !ok {
		return fmt.Errorf("server %q no longer exists in %s", name, path)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("%s: server %q must be an object", path, name)
	}
	fields["enabled"] = json.RawMessage(strconv.FormatBool(enabled))
	servers[name], err = json.Marshal(fields)
	if err != nil {
		return err
	}
	return writeDocument(path, root, servers)
}

func writeDocument(path string, root, servers map[string]json.RawMessage) error {
	var err error
	root["mcpServers"], err = json.Marshal(servers)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".mcp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(data, '\n'))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func expandValues(values map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(values))
	for key, value := range values {
		if strings.HasPrefix(value, "!") {
			return nil, fmt.Errorf("%s: command substitution is unsupported", key)
		}
		var err error
		out[key] = variable.ReplaceAllStringFunc(value, func(ref string) string {
			name := ref[2 : len(ref)-1]
			v, ok := os.LookupEnv(name)
			if !ok {
				err = fmt.Errorf("%s: environment variable %s is unset", key, name)
			}
			return v
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
