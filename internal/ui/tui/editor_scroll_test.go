package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
)

func TestEditorWheelScrollsInput(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, "line")
	}
	m := editorTestModel(t, strings.Join(lines, "\n"))
	_ = m.View()
	m.editor.MoveToEnd()
	m.layout()
	_ = m.View()

	before := m.editor.ScrollYOffset()
	if before <= 0 {
		t.Fatalf("expected editor to be scrolled at bottom, offset=%d height=%d", before, m.editor.Height())
	}
	if m.editor.Height() < 2 {
		t.Fatalf("editor height = %d, want multi-line", m.editor.Height())
	}
	transcriptBefore := m.viewport.YOffset()
	_, oy, _, _ := m.editorOrigin()

	_, _ = m.Update(tea.MouseWheelMsg{X: 4, Y: oy, Button: tea.MouseWheelUp})
	if got := m.editor.ScrollYOffset(); got != before-editorWheelDelta {
		t.Fatalf("wheel up offset = %d, want %d", got, before-editorWheelDelta)
	}
	if got := m.viewport.YOffset(); got != transcriptBefore {
		t.Fatalf("transcript scrolled by editor wheel: %d -> %d", transcriptBefore, got)
	}

	_, _ = m.Update(tea.MouseWheelMsg{X: 4, Y: oy, Button: tea.MouseWheelDown})
	if got := m.editor.ScrollYOffset(); got != before {
		t.Fatalf("wheel down offset = %d, want %d", got, before)
	}
}
