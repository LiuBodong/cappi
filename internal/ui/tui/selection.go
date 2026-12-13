package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

type textPos struct {
	Line int
	Rune int
}

type selectionState struct {
	active   bool
	dragging bool
	moved    bool
	anchor   textPos
	focus    textPos
}

type visualRow struct {
	line      int
	startCell int
}

func (m *Model) handleMouseClick(msg tea.MouseClickMsg) tea.Cmd {
	if m.settings != nil || m.picker != nil || m.prompt != nil {
		return nil
	}
	if msg.Button != tea.MouseLeft {
		return nil
	}
	if line, cell, ok := m.cellAt(msg.X, msg.Y); ok {
		if text, hit := m.codeCopyAt(line, cell); hit {
			m.addSuccess("copied code")
			return tea.SetClipboard(text)
		}
	}
	pos, ok := m.positionAt(msg.X, msg.Y)
	if !ok {
		return nil
	}
	m.selection = selectionState{
		active:   true,
		dragging: true,
		anchor:   pos,
		focus:    pos,
	}
	m.refreshViewport()
	return nil
}

func (m *Model) handleMouseMotion(msg tea.MouseMotionMsg) tea.Cmd {
	if !m.selection.dragging {
		return nil
	}
	headerRows := 0
	if m.ui.Header {
		headerRows = 1
	}
	top := headerRows
	bottom := headerRows + m.viewport.Height() - 1
	y := msg.Y
	if y < top {
		m.viewport.SetYOffset(max(0, m.viewport.YOffset()-1))
		y = top
	} else if y > bottom {
		m.viewport.SetYOffset(m.viewport.YOffset() + 1)
		y = bottom
	}
	pos, ok := m.positionAt(msg.X, y)
	if !ok {
		return nil
	}
	if selectionMoved(m.selection.anchor, pos) {
		m.selection.moved = true
	}
	m.selection.focus = pos
	m.refreshViewport()
	return nil
}

func (m *Model) handleMouseRelease(msg tea.MouseReleaseMsg) tea.Cmd {
	if !m.selection.dragging {
		return nil
	}
	if pos, ok := m.positionAt(msg.X, msg.Y); ok {
		if selectionMoved(m.selection.anchor, pos) {
			m.selection.moved = true
		}
		m.selection.focus = pos
	}
	m.selection.dragging = false
	m.selection.active = false

	if !m.selection.moved {
		m.selection = selectionState{}
		m.refreshViewport()
		m.toggleToolAt(msg.Y)
		return nil
	}
	text := m.selectedText()
	m.selection = selectionState{}
	m.refreshViewport()
	if strings.TrimSpace(text) == "" {
		m.addWarn("没有选中文本")
		return nil
	}
	m.addSuccess(fmt.Sprintf("copied %d characters", utf8.RuneCountInString(text)))
	return tea.SetClipboard(text)
}

// cellAt 把屏幕坐标换算成内容行 + 显示列。
func (m *Model) cellAt(x, y int) (int, int, bool) {
	headerRows := 0
	if m.ui.Header {
		headerRows = 1
	}
	if y < headerRows || y >= headerRows+m.viewport.Height() {
		return 0, 0, false
	}
	rows := m.visualRows()
	if len(rows) == 0 {
		return 0, 0, false
	}
	row := clampInt(y-headerRows+m.viewport.YOffset(), 0, len(rows)-1)
	return rows[row].line, rows[row].startCell + max(0, x), true
}

// codeCopyAt 返回被点中的代码块原文。
func (m *Model) codeCopyAt(line, cell int) (string, bool) {
	for _, b := range m.blocks {
		if len(b.copies) == 0 {
			continue
		}
		start := b.lineStart
		if b == m.current {
			start = m.currentLineStart()
		}
		if line < start {
			continue
		}
		rel := line - start
		for _, target := range b.copies {
			if target.line == rel && cell >= target.col && cell < target.col+target.width {
				return target.text, true
			}
		}
	}
	return "", false
}

// positionAt 把屏幕坐标换算成内容行 + rune 列。
func (m *Model) positionAt(x, y int) (textPos, bool) {
	headerRows := 0
	if m.ui.Header {
		headerRows = 1
	}
	if y < headerRows || y >= headerRows+m.viewport.Height() {
		return textPos{}, false
	}
	rows := m.visualRows()
	if len(rows) == 0 {
		return textPos{}, false
	}
	row := clampInt(y-headerRows+m.viewport.YOffset(), 0, len(rows)-1)
	lines := m.contentLines()
	if row < 0 || row >= len(rows) || rows[row].line >= len(lines) {
		return textPos{}, false
	}
	line := lines[rows[row].line]
	plain := ansi.Strip(line)
	width := ansi.StringWidth(plain)
	cell := rows[row].startCell + max(0, x)
	if cell > width {
		cell = width
	}
	return textPos{Line: rows[row].line, Rune: runeAtCell(plain, cell)}, true
}

func runeAtCell(plain string, cell int) int {
	if cell <= 0 {
		return 0
	}
	width := 0
	index := 0
	for _, r := range plain {
		next := width + runewidth.RuneWidth(r)
		if next > cell {
			return index
		}
		width = next
		index++
	}
	return index
}

// visualRows 复刻 viewport 的软换行：每行按宽度切成若干视觉行。
func (m *Model) visualRows() []visualRow {
	width := m.viewport.Width()
	if width <= 0 {
		width = m.contentWidth()
	}
	if width <= 0 {
		return nil
	}
	var rows []visualRow
	for index, line := range m.contentLines() {
		lineWidth := ansi.StringWidth(line)
		height := 1
		if lineWidth > 0 {
			height = (lineWidth + width - 1) / width
		}
		for chunk := 0; chunk < height; chunk++ {
			rows = append(rows, visualRow{line: index, startCell: chunk * width})
		}
	}
	return rows
}

func (m *Model) selectedText() string {
	if !m.selection.active && !m.selection.moved {
		return ""
	}
	start, end := orderPositions(m.selection.anchor, m.selection.focus)
	lines := m.contentLines()
	if start.Line < 0 || start.Line >= len(lines) || end.Line < 0 || end.Line >= len(lines) {
		return ""
	}
	plain := func(index int) []rune {
		return []rune(strings.TrimRight(ansi.Strip(lines[index]), " "))
	}
	if start.Line == end.Line {
		text := plain(start.Line)
		startRune := clampInt(start.Rune, 0, len(text))
		endRune := clampInt(end.Rune, 0, len(text))
		return string(text[startRune:endRune])
	}
	var parts []string
	first := plain(start.Line)
	parts = append(parts, string(first[clampInt(start.Rune, 0, len(first)):]))
	for line := start.Line + 1; line < end.Line; line++ {
		parts = append(parts, string(plain(line)))
	}
	last := plain(end.Line)
	parts = append(parts, string(last[:clampInt(end.Rune, 0, len(last))]))
	return strings.Join(parts, "\n")
}

func selectionMoved(anchor, pos textPos) bool {
	if anchor.Line != pos.Line {
		return true
	}
	delta := anchor.Rune - pos.Rune
	if delta < 0 {
		delta = -delta
	}
	return delta >= 2
}

func orderPositions(a, b textPos) (textPos, textPos) {
	if a.Line < b.Line || (a.Line == b.Line && a.Rune <= b.Rune) {
		return a, b
	}
	return b, a
}

func (m *Model) decorateSelection(lines []string) []string {
	if !m.selection.active {
		return lines
	}
	start, end := orderPositions(m.selection.anchor, m.selection.focus)
	out := make([]string, len(lines))
	copy(out, lines)
	for line := start.Line; line <= end.Line && line < len(out); line++ {
		if line < 0 {
			continue
		}
		length := utf8.RuneCountInString(ansi.Strip(out[line]))
		from, to := 0, length
		if line == start.Line {
			from = start.Rune
		}
		if line == end.Line {
			to = end.Rune
		}
		if from >= to {
			continue
		}
		out[line] = reverseRunes(out[line], [][2]int{{from, to}})
	}
	return out
}

// toggleToolAt 在单击（而不是拖选）时保留原来的工具行展开行为。
func (m *Model) toggleToolAt(y int) {
	headerRows := 0
	if m.ui.Header {
		headerRows = 1
	}
	line := y - headerRows + m.viewport.YOffset()
	for _, r := range m.ranges {
		if line < r.start || line >= r.end || r.block == nil {
			continue
		}
		if r.kind == blockTool {
			r.block.expanded = !r.block.expanded
			m.rebuildHistory()
		}
		break
	}
}
