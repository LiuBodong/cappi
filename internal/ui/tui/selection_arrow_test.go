package tui

import (
	"strings"
	"testing"
)

func TestPickerSelectedRowHasArrow(t *testing.T) {
	m := testModel(t, Config{
		Cwd:      "/tmp",
		Model:    "y",
		Provider: "a",
		Models: []ModelChoice{
			{Selector: "a/x", ID: "x", Name: "X"},
			{Selector: "a/y", ID: "y", Name: "Y"},
		},
	})
	m.cmdModel("")
	view := stripANSI(m.picker.view(m))
	if !strings.Contains(view, "-> ✓ a/y") {
		t.Fatalf("selected row missing arrow:\n%s", view)
	}
	if !strings.Contains(view, "    a/x") {
		t.Fatalf("unselected row should keep alignment:\n%s", view)
	}
}

func TestPaletteSelectedRowHasArrow(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.editor.SetValue("/")
	m.paletteIndex = 1
	view := stripANSI(m.paletteView())
	lines := strings.Split(view, "\n")
	if len(lines) < 2 {
		t.Fatalf("palette too short:\n%s", view)
	}
	if !strings.Contains(lines[1], "-> /") {
		t.Fatalf("selected palette row missing arrow: %q", lines[1])
	}
	if !strings.HasPrefix(lines[0], "    /") {
		t.Fatalf("unselected palette row should keep alignment: %q", lines[0])
	}
}

func TestSettingsSelectedRowHasArrow(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.width = 80
	m.openSettings()
	view := stripANSI(strings.Join(m.settingsView(20), "\n"))
	if !strings.Contains(view, "-> [") {
		t.Fatalf("settings selected row missing arrow:\n%s", view)
	}
	if !strings.Contains(view, "    [ ] 内嵌底栏") {
		t.Fatalf("unselected settings row should keep alignment:\n%s", view)
	}
}
