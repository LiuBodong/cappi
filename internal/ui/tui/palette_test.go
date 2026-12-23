package tui

import (
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/config"
	"github.com/LiuBodong/cappi/internal/prompt"
)

func testModel(t *testing.T, cfg Config) *Model {
	t.Helper()
	if cfg.Agent == nil {
		cfg.Agent = agent.New(nil, nil, "", 0, 10)
	}
	if cfg.Version == "" {
		cfg.Version = "test"
	}
	if cfg.UI.CursorStyle == "" {
		cfg.UI = config.DefaultTUIConfig()
		cfg.UI.Icons.Mode = "unicode"
	}
	return newModel(cfg)
}

func TestFuzzyMatch(t *testing.T) {
	if _, ok := fuzzyMatch("mod", "model"); !ok {
		t.Fatal("expected mod to match model")
	}
	if _, ok := fuzzyMatch("xyz", "model"); ok {
		t.Fatal("expected xyz not to match model")
	}
	near, _ := fuzzyMatch("m", "model")
	far, _ := fuzzyMatch("l", "model")
	if near <= far {
		t.Fatalf("near=%d far=%d, want near > far", near, far)
	}
}

func TestPaletteFiltersCommands(t *testing.T) {
	m := testModel(t, Config{Skills: []prompt.Skill{{Name: "pdf-tools", Description: "PDF helper."}}})

	m.editor.SetValue("/")
	items := m.paletteItems()
	if len(items) == 0 {
		t.Fatal("no palette items for /")
	}
	if hasPaletteItem(items, "/skill:pdf-tools") {
		t.Fatalf("skill commands should not appear in palette: %v", labels(items))
	}

	m.editor.SetValue("/sk")
	items = m.paletteItems()
	if len(items) != 2 || !hasPaletteItem(items, "/skills") || !hasPaletteItem(items, "/skill:") {
		t.Fatalf("expected /skills and /skill: for /sk, got %v", labels(items))
	}

	m.editor.SetValue("/skills")
	items = m.paletteItems()
	if len(items) != 1 || items[0].value != "/skills" {
		t.Fatalf("exact /skills should only show itself, got %v", labels(items))
	}

	m.editor.SetValue("/skill")
	items = m.paletteItems()
	if len(items) != 2 || !hasPaletteItem(items, "/skills") || !hasPaletteItem(items, "/skill:") {
		t.Fatalf("/skill should show /skills and /skill:, got %v", labels(items))
	}

	m.editor.SetValue("/skill:")
	items = m.paletteItems()
	if len(items) != 1 || items[0].value != "/skill:pdf-tools" {
		t.Fatalf("/skill: should list skills, got %v", labels(items))
	}

	// 选择 /skill: 补全项只填充前缀并展开技能，不会发送消息。
	m.editor.SetValue("/sk")
	m.paletteIndex = 1
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || m.editor.Value() != "/skill:" || m.running {
		t.Fatalf("enter on /skill: should complete prefix: value=%q running=%v cmd=%v", m.editor.Value(), m.running, cmd != nil)
	}
	items = m.paletteItems()
	if len(items) != 1 || items[0].value != "/skill:pdf-tools" {
		t.Fatalf("after completion expected skills, got %v", labels(items))
	}

	m.editor.SetValue("/nonsense")
	if items := m.paletteItems(); len(items) != 0 {
		t.Fatalf("expected no items for nonsense, got %v", labels(items))
	}
}

func TestPaletteModelArgs(t *testing.T) {
	m := testModel(t, Config{Models: []ModelChoice{{Selector: "p/model-a", Name: "Model A"}}})
	m.editor.SetValue("/model ")
	items := m.paletteItems()
	if len(items) != 1 || items[0].value != "/model p/model-a" || !items[0].arg {
		t.Fatalf("unexpected items: %v", items)
	}
}

func TestSplitCommand(t *testing.T) {
	for _, tc := range []struct {
		input string
		name  string
		args  string
	}{
		{"/model", "model", ""},
		{"/model p/m", "model", "p/m"},
		{"/skill:pdf-tools extract a.pdf", "skill:pdf-tools", "extract a.pdf"},
		{"plain text", "plain", "text"},
	} {
		name, args := splitCommand(tc.input)
		if name != tc.name || args != tc.args {
			t.Fatalf("splitCommand(%q) = (%q, %q), want (%q, %q)", tc.input, name, args, tc.name, tc.args)
		}
	}
}

func hasPaletteItem(items []paletteItem, label string) bool {
	for _, item := range items {
		if item.label == label {
			return true
		}
	}
	return false
}

func labels(items []paletteItem) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.label
	}
	return out
}
