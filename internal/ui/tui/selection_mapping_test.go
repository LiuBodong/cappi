package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func mappingModel(t *testing.T, content string, width int) *Model {
	t.Helper()
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	m.blocks = nil
	m.current = nil
	m.historyBuf = ""
	m.rebuildHistory()
	m.addFinal(&block{kind: blockInfo, rendered: content})
	return m
}

// 屏幕第 y 行对应的 model 坐标。
func screenY(m *Model, line int) int {
	for i, visual := range m.visualRows() {
		if visual.line == line && visual.startRune == 0 {
			return i - m.viewport.YOffset() + 1
		}
	}
	return -1
}

// 宽字符恰好跨在软换行边界上时，viewport 会把它整体推到下一行，
// 选区换算必须使用同样的切分，否则中文行会横向错一格。
func TestWideCharWrapMapping(t *testing.T) {
	line := strings.Repeat("A", 19) + "中文字"
	m := mappingModel(t, line, 20)
	rows := m.visualRows()
	var chunks []visualRow
	for _, row := range rows {
		if row.line == 0 {
			chunks = append(chunks, row)
		}
	}
	if len(chunks) != 2 {
		t.Fatalf("chunks = %+v, want 2 rows", chunks)
	}
	if chunks[0].startRune != 0 || chunks[0].endRune != 19 {
		t.Fatalf("first chunk = %+v", chunks[0])
	}
	if chunks[1].startRune != 19 || chunks[1].endRune != 22 {
		t.Fatalf("second chunk = %+v", chunks[1])
	}

	y := screenY(m, 0) + 1
	cases := []struct {
		x    int
		rune int
	}{
		{0, 19}, // 中
		{1, 19}, // 中（右半格）
		{2, 20}, // 文
		{4, 21}, // 字
		{9, 22}, // 行尾
	}
	for _, c := range cases {
		pos, ok := m.positionAt(c.x, y)
		if !ok {
			t.Fatalf("x=%d no position", c.x)
		}
		if pos.Line != 0 || pos.Rune != c.rune {
			t.Fatalf("x=%d pos = %+v, want rune %d", c.x, pos, c.rune)
		}
	}
}

// 拖选两个端点都按“光标下的字符”算，首尾字符都要包含。
func TestDragSelectionIncludesCursorChar(t *testing.T) {
	m := mappingModel(t, "alpha beta", 40)
	y := screenY(m, 0)
	if y < 0 {
		t.Fatal("line not visible")
	}
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseMotionMsg{X: 6, Y: y, Button: tea.MouseLeft})
	if got := m.selectedText(); got != "pha b" {
		t.Fatalf("forward drag = %q, want %q", got, "pha b")
	}
	_, _ = m.Update(tea.MouseReleaseMsg{X: 6, Y: y, Button: tea.MouseLeft})

	_, _ = m.Update(tea.MouseClickMsg{X: 6, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseMotionMsg{X: 2, Y: y, Button: tea.MouseLeft})
	if got := m.selectedText(); got != "pha b" {
		t.Fatalf("reverse drag = %q, want %q", got, "pha b")
	}
}

// 软换行 + 滚动时，屏幕每一行的文本必须和 positionAt 的结果一致。
func TestScrollMappingMatchesViewport(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 24})
	for i := 0; i < 40; i++ {
		m.addFinal(&block{kind: blockInfo, rendered: fmt.Sprintf("L%02d-%s", i, strings.Repeat("中", i%9))})
	}
	for _, off := range []int{0, 3, 17, 60, m.viewport.Height()*3 + 5} {
		m.viewport.SetYOffset(off)
		view := m.View()
		screen := strings.Split(view.Content, "\n")
		rows := m.visualRows()
		lines := m.contentLines()
		offset := m.viewport.YOffset()
		for y := 1; y < 1+m.viewport.Height(); y++ {
			row := offset + y - 1
			if row >= len(rows) {
				continue
			}
			vr := rows[row]
			plain := ansi.Strip(lines[vr.line])
			runes := []rune(plain)
			end := min(len(runes), vr.startRune+4)
			want := strings.TrimRight(string(runes[vr.startRune:end]), " ")
			got := strings.TrimRight(ansi.Strip(screen[y]), " ")
			if want != "" && !strings.HasPrefix(got, want) {
				t.Fatalf("off=%d y=%d rendered=%q want prefix=%q (line=%d rune=%d)", off, y, got, want, vr.line, vr.startRune)
			}
			pos, ok := m.positionAt(0, y)
			if !ok || pos.Line != vr.line {
				t.Fatalf("off=%d y=%d positionAt line=%d want %d", off, y, pos.Line, vr.line)
			}
		}
	}
}
