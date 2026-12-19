package tui

import (
	"testing"

	"charm.land/bubbletea/v2"
)

func TestHistoryKeysArePlainArrows(t *testing.T) {
	k := DefaultKeymap()
	if action, ok := k.Action("up"); !ok || action != ActionHistoryPrev {
		t.Fatalf("up = %s %v", action, ok)
	}
	if action, ok := k.Action("down"); !ok || action != ActionHistoryNext {
		t.Fatalf("down = %s %v", action, ok)
	}
}

func TestUpCyclesHistoryOnSingleLine(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.history = []string{"first", "second"}
	m.editor.SetValue("draft")
	m.editor.MoveToEnd()

	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.editor.Value() != "second" {
		t.Fatalf("editor = %q", m.editor.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.editor.Value() != "first" {
		t.Fatalf("editor = %q", m.editor.Value())
	}
}

func TestUpAtOldestHistoryEntryStaysPut(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.history = []string{"first", "second"}
	m.editor.MoveToEnd()

	for i := 0; i < 2; i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	}
	if m.editor.Value() != "first" || m.historyIndex != 0 {
		t.Fatalf("editor = %q index = %d, want first at 0", m.editor.Value(), m.historyIndex)
	}
	for i := 0; i < 2; i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	}
	if m.editor.Value() != "first" || m.historyIndex != 0 {
		t.Fatalf("after more ups editor = %q index = %d", m.editor.Value(), m.historyIndex)
	}
}

func TestUpAtOldestMultilineHistoryDoesNotResetCursor(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.history = []string{"line1\nline2", "second"}
	m.editor.MoveToEnd()

	m.Update(tea.KeyPressMsg{Code: tea.KeyUp}) // second
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp}) // line1\nline2, cursor at end
	if m.editor.Value() != "line1\nline2" || m.editor.Line() != 1 {
		t.Fatalf("editor = %q line = %d", m.editor.Value(), m.editor.Line())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp}) // move cursor to first line
	if m.editor.Line() != 0 {
		t.Fatalf("cursor line = %d, want 0", m.editor.Line())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp}) // already at oldest
	if m.editor.Line() != 0 || m.historyIndex != 0 {
		t.Fatalf("cursor jumped back: line = %d index = %d", m.editor.Line(), m.historyIndex)
	}
}

func TestUpMovesCursorBeforeHistoryInMultiline(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.history = []string{"old"}
	m.editor.SetValue("a\nb")
	m.editor.MoveToEnd()

	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.editor.Value() != "a\nb" || m.historyIndex != -1 {
		t.Fatalf("cursor movement should not recall history: %q index=%d", m.editor.Value(), m.historyIndex)
	}
	if line := m.editor.Line(); line != 0 {
		t.Fatalf("line = %d", line)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.editor.Value() != "old" {
		t.Fatalf("editor = %q", m.editor.Value())
	}
}
