package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
)

func selectionModel(t *testing.T) (*Model, int) {
	t.Helper()
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.addFinal(&block{kind: blockInfo, rendered: "alpha\nbeta\ngamma"})
	lines := m.contentLines()
	for i, line := range lines {
		if line == "alpha" {
			return m, i
		}
	}
	t.Fatalf("alpha line not found: %v", lines)
	return nil, 0
}

func TestSelectedTextAcrossLines(t *testing.T) {
	m, start := selectionModel(t)
	m.selection = selectionState{
		active: true,
		moved:  true,
		anchor: textPos{Line: start, Rune: 1},
		focus:  textPos{Line: start + 2, Rune: 3},
	}
	if got := m.selectedText(); got != "lpha\nbeta\ngam" {
		t.Fatalf("selected = %q", got)
	}

	m.selection = selectionState{
		active: true,
		moved:  true,
		anchor: textPos{Line: start + 1, Rune: 2},
		focus:  textPos{Line: start, Rune: 1},
	}
	if got := m.selectedText(); got != "lpha\nbe" {
		t.Fatalf("reverse selected = %q", got)
	}
}

func TestPositionAtMapsVisualRows(t *testing.T) {
	m, start := selectionModel(t)
	row := -1
	for i, visual := range m.visualRows() {
		if visual.line == start && visual.startCell == 0 {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatal("visual row not found")
	}
	pos, ok := m.positionAt(2, row-m.viewport.YOffset()+1)
	if !ok {
		t.Fatal("position not found")
	}
	if pos.Line != start || pos.Rune != 2 {
		t.Fatalf("pos = %+v", pos)
	}
}

func TestSelectionHighlightKeepsANSI(t *testing.T) {
	line := "\x1b[32malpha beta\x1b[0m"
	out := reverseRunes(line, [][2]int{{0, 5}})
	if !strings.Contains(out, "\x1b[32m") || !strings.Contains(out, reverseOn) {
		t.Fatalf("highlight = %q", out)
	}
}
