package tui

import (
	"strings"
	"testing"
	"time"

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

// 端点按“光标下的字符”解释，首尾字符都包含在选区里。
func TestSelectedTextAcrossLines(t *testing.T) {
	m, start := selectionModel(t)
	m.selection = selectionState{
		active: true,
		moved:  true,
		anchor: textPos{Line: start, Rune: 1},
		focus:  textPos{Line: start + 2, Rune: 3},
	}
	if got := m.selectedText(); got != "lpha\nbeta\ngamm" {
		t.Fatalf("selected = %q", got)
	}

	m.selection = selectionState{
		active: true,
		moved:  true,
		anchor: textPos{Line: start + 1, Rune: 2},
		focus:  textPos{Line: start, Rune: 1},
	}
	if got := m.selectedText(); got != "lpha\nbet" {
		t.Fatalf("reverse selected = %q", got)
	}
}

func TestPositionAtMapsVisualRows(t *testing.T) {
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

func TestDoubleClickSelectsWord(t *testing.T) {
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
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	if got := m.selectedText(); got != "alpha" {
		t.Fatalf("selected = %q, want alpha", got)
	}

	// 双击后在词内轻微抖动不应收窄词边界。
	_, _ = m.Update(tea.MouseMotionMsg{X: 4, Y: y, Button: tea.MouseLeft})
	if got := m.selectedText(); got != "alpha" {
		t.Fatalf("selected after jitter = %q", got)
	}

	_, cmd := m.Update(tea.MouseReleaseMsg{X: 4, Y: y, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("expected clipboard command")
	}
	if m.selection.active {
		t.Fatal("selection should clear after release")
	}
	if len(m.toasts) == 0 || m.toasts[len(m.toasts)-1].text != "copied 5 characters" {
		t.Fatalf("toasts = %+v", m.toasts)
	}
}

func TestDoubleClickOutsideWindowDoesNotSelectWord(t *testing.T) {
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
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: y, Button: tea.MouseLeft})
	m.lastClickAt = m.lastClickAt.Add(-time.Second)
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	// 超出双击窗口：不选词，也不进入选区高亮。
	if m.selection.active {
		t.Fatal("single click should not activate selection")
	}
	if got := m.selectedText(); got != "" {
		t.Fatalf("selected = %q, want empty", got)
	}
}

func TestSingleClickDoesNotHighlight(t *testing.T) {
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
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	if m.selection.active {
		t.Fatal("single click should not activate selection")
	}
	if strings.Contains(m.viewport.View(), reverseOn) {
		t.Fatal("single click should not render reverse highlight")
	}
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: y, Button: tea.MouseLeft})
	if m.selection.active || m.selection.dragging {
		t.Fatal("single click should leave no selection state")
	}
}
