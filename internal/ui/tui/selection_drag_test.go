package tui

import (
	"testing"

	"charm.land/bubbletea/v2"
)

func TestMouseDragSelection(t *testing.T) {
	m, start := selectionModel(t)
	row := -1
	for i, visual := range m.visualRows() {
		if visual.line == start && visual.startRune == 0 {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatal("visual row not found")
	}
	y := row - m.viewport.YOffset() + 1
	_, _ = m.Update(tea.MouseClickMsg{X: 1, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseMotionMsg{X: 4, Y: y + 2, Button: tea.MouseLeft})
	if !m.selection.active || !m.selection.moved {
		t.Fatalf("selection = %+v", m.selection)
	}
	if text := m.selectedText(); text == "" {
		t.Fatal("empty selection text")
	}
	_, _ = m.Update(tea.MouseReleaseMsg{X: 4, Y: y + 2, Button: tea.MouseLeft})
	if m.selection.active {
		t.Fatal("selection should clear after release")
	}
}
