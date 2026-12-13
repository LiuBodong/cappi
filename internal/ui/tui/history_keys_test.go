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
