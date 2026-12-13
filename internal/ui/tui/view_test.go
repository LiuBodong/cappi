package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
)

func TestViewRendersSettingsAndSearch(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	m.addFinal(&block{kind: blockUser, text: "hello needle"})
	m.rebuildHistory()

	m.openSearch()
	m.search.query = "needle"
	m.recomputeSearch()
	if view := m.View(); !strings.Contains(view.Content, "needle") {
		t.Fatalf("search view missing content:\n%s", view.Content)
	}
	m.closeSearch()

	m.openSettings()
	view := m.View()
	plain := stripANSI(view.Content)
	if !strings.Contains(plain, "设置") || !strings.Contains(plain, "底栏") {
		t.Fatalf("settings view missing tabs:\n%s", plain)
	}
	if lines := strings.Count(view.Content, "\n") + 1; lines > 30 {
		t.Fatalf("settings view has %d lines", lines)
	}
}
