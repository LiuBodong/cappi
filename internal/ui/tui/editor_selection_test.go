package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func editorTestModel(t *testing.T, value string) *Model {
	t.Helper()
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.editor.SetValue(value)
	m.layout()
	return m
}

// editorCell 返回输入框第 row 行第 col 个字符对应的屏幕坐标（测试只用 ASCII）。
func editorCell(m *Model, row, col int) (int, int) {
	ox, oy, _, _ := m.editorOrigin()
	return ox + lipgloss.Width(m.editor.Prompt) + col, oy + row
}

func TestEditorOriginMatchesRenderedRow(t *testing.T) {
	m := editorTestModel(t, "hello world")
	_, oy, _, _ := m.editorOrigin()
	lines := strings.Split(stripANSI(m.View().Content), "\n")
	if oy < 0 || oy >= len(lines) {
		t.Fatalf("editor row %d outside view (%d lines)", oy, len(lines))
	}
	if !strings.Contains(lines[oy], "› hello world") {
		t.Fatalf("editor rendered at row %q, origin says %d", lines[oy], oy)
	}
}

func TestEditorDragSelectCopies(t *testing.T) {
	m := editorTestModel(t, "hello world")
	x0, y := editorCell(m, 0, 1) // e
	x1, _ := editorCell(m, 0, 4) // o
	_, _ = m.Update(tea.MouseClickMsg{X: x0, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseMotionMsg{X: x1, Y: y, Button: tea.MouseLeft})
	if got := m.editor.SelectedText(); got != "ello" {
		t.Fatalf("during drag selected = %q, want ello", got)
	}
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x1, Y: y, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("expected clipboard command")
	}
	if m.editor.HasSelection() {
		t.Fatal("selection should clear after release")
	}
	if len(m.toasts) == 0 || m.toasts[len(m.toasts)-1].text != "copied 4 characters" {
		t.Fatalf("toasts = %+v", m.toasts)
	}

	// 反向拖选也包含两端字符。
	m.lastClickAt = m.lastClickAt.Add(-time.Second)
	_, _ = m.Update(tea.MouseClickMsg{X: x1, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseMotionMsg{X: x0, Y: y, Button: tea.MouseLeft})
	if got := m.editor.SelectedText(); got != "ello" {
		t.Fatalf("reverse selected = %q, want ello", got)
	}
}

func TestEditorDragSelectAcrossLines(t *testing.T) {
	m := editorTestModel(t, "line1\nline2")
	x0, y0 := editorCell(m, 0, 2) // n
	x1, y1 := editorCell(m, 1, 2) // n
	_, _ = m.Update(tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	if got := m.editor.SelectedText(); got != "ne1\nlin" {
		t.Fatalf("selected = %q, want %q", got, "ne1\nlin")
	}
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("expected clipboard command")
	}
}

func TestEditorDoubleClickSelectsWord(t *testing.T) {
	m := editorTestModel(t, "hello world")
	x, y := editorCell(m, 0, 7) // o in world
	_, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if got := m.editor.SelectedText(); got != "world" {
		t.Fatalf("selected = %q, want world", got)
	}

	// 双击后在词内轻微抖动不应收窄词边界。
	xj, _ := editorCell(m, 0, 9)
	_, _ = m.Update(tea.MouseMotionMsg{X: xj, Y: y, Button: tea.MouseLeft})
	if got := m.editor.SelectedText(); got != "world" {
		t.Fatalf("selected after jitter = %q", got)
	}
	_, cmd := m.Update(tea.MouseReleaseMsg{X: xj, Y: y, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatal("expected clipboard command")
	}
	if m.editor.HasSelection() {
		t.Fatal("selection should clear after release")
	}
	if len(m.toasts) == 0 || m.toasts[len(m.toasts)-1].text != "copied 5 characters" {
		t.Fatalf("toasts = %+v", m.toasts)
	}
}

func TestEditorPlainClickMovesCursor(t *testing.T) {
	m := editorTestModel(t, "hello")
	x, y := editorCell(m, 0, 3)
	_, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if cmd != nil {
		t.Fatal("plain click should not copy")
	}
	if m.editor.HasSelection() {
		t.Fatal("plain click should not keep selection")
	}
	if m.editor.Line() != 0 || m.editor.Column() != 3 {
		t.Fatalf("cursor = %d:%d, want 0:3", m.editor.Line(), m.editor.Column())
	}
}
