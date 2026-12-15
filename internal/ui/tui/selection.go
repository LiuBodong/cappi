package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type textPos struct {
	Line int
	Rune int
}

// editorSelectionState 记录输入框里的鼠标手势；具体选区保存在 textarea 自身。
type editorSelectionState struct {
	dragging  bool
	moved     bool
	word      bool
	anchor    textarea.Position
	coords    map[textarea.Position][2]int
	wordRow   int
	wordStart int
	wordEnd   int
}

type selectionState struct {
	active   bool
	dragging bool
	moved    bool
	// word 表示选区来自双击选词；释放时保留词边界而不是用鼠标位置收窄。
	word   bool
	anchor textPos
	focus  textPos
	// pressX/pressY 是按下时的屏幕坐标。流式输出会让内容在指针下滚动，
	// 只有指针真的离开按下位置才算拖选。
	pressX int
	pressY int
}

type visualRow struct {
	line      int
	startRune int // 视觉行第一个字符在行内的 rune 下标
	endRune   int // 视觉行最后一个字符之后的下标
}

const doubleClickWindow = 500 * time.Millisecond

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
	if m.tree == nil {
		if x, y, ok := m.editorClickPoint(msg.X, msg.Y); ok {
			return m.handleEditorClick(msg, x, y)
		}
	}
	pos, ok := m.positionAt(msg.X, msg.Y)
	if !ok {
		return nil
	}
	if m.isDoubleClick(msg.X, msg.Y) && !m.toggleRowAt(msg.Y) {
		if start, end, hit := m.wordRangeAt(pos); hit {
			m.selection = selectionState{
				active:   true,
				dragging: true,
				moved:    true,
				word:     true,
				anchor:   textPos{Line: pos.Line, Rune: start},
				focus:    textPos{Line: pos.Line, Rune: end - 1},
				pressX:   msg.X,
				pressY:   msg.Y,
			}
			m.refreshViewport()
			return nil
		}
	}
	m.selection = selectionState{
		dragging: true,
		anchor:   pos,
		focus:    pos,
		pressX:   msg.X,
		pressY:   msg.Y,
	}
	m.refreshViewport()
	return nil
}

// isDoubleClick 记录本次点击，并判断是否与上一次点击构成双击。
func (m *Model) isDoubleClick(x, y int) bool {
	dx := x - m.lastClickX
	if dx < 0 {
		dx = -dx
	}
	double := !m.lastClickAt.IsZero() &&
		time.Since(m.lastClickAt) <= doubleClickWindow &&
		y == m.lastClickY && dx <= 1
	m.lastClickAt = time.Now()
	m.lastClickX, m.lastClickY = x, y
	if double {
		// 双击已消费，避免三连击再次命中选词。
		m.lastClickAt = time.Time{}
	}
	return double
}

// editorOrigin 返回输入框在整屏中的位置与可见尺寸。
func (m *Model) editorOrigin() (x, y, width, height int) {
	headerRows := 0
	if m.ui.Header {
		headerRows = 1
	}
	x = 2
	y = headerRows + m.viewport.Height() + 1 + len(m.editorAboveContent())
	width = m.contentWidth()
	height = m.editor.Height()
	if height < 1 {
		height = 1
	}
	return x, y, width, height
}

// editorClickPoint 把屏幕坐标换成输入框内的相对坐标，要求落在输入框文本区域内。
func (m *Model) editorClickPoint(x, y int) (int, int, bool) {
	ox, oy, width, height := m.editorOrigin()
	if y < oy || y >= oy+height || x < ox || x >= ox+width {
		return 0, 0, false
	}
	return x - ox, y - oy, true
}

// editorDragPoint 把屏幕坐标换成输入框内的相对坐标，拖出边界时贴到最近的行列。
func (m *Model) editorDragPoint(x, y int) (int, int, bool) {
	ox, oy, width, height := m.editorOrigin()
	if width <= 0 || height <= 0 {
		return 0, 0, false
	}
	rx, ry := x-ox, y-oy
	if rx < 0 {
		rx = 0
	} else if rx >= width {
		rx = width - 1
	}
	if ry < 0 {
		ry = 0
	} else if ry >= height {
		ry = height - 1
	}
	return rx, ry, true
}

func (m *Model) handleEditorClick(msg tea.MouseClickMsg, x, y int) tea.Cmd {
	pos := m.editor.PositionAt(x, y)
	if m.isDoubleClick(msg.X, msg.Y) {
		if start, end, hit := m.editorWordRange(pos); hit {
			coords := m.editorCoordMap()
			if m.editorSelectRange(
				coords,
				textarea.Position{Row: pos.Row, Col: start},
				textarea.Position{Row: pos.Row, Col: end},
			) {
				m.editorSel = editorSelectionState{
					dragging:  true,
					moved:     true,
					word:      true,
					anchor:    textarea.Position{Row: pos.Row, Col: start},
					coords:    coords,
					wordRow:   pos.Row,
					wordStart: start,
					wordEnd:   end,
				}
				return nil
			}
		}
	}
	m.editor.BeginSelection(x, y)
	m.editorSel = editorSelectionState{
		dragging: true,
		anchor:   pos,
	}
	return nil
}

// editorWordRange 返回输入框逻辑位置所在单词的 rune 区间 [start, end)。
func (m *Model) editorWordRange(pos textarea.Position) (int, int, bool) {
	lines := strings.Split(m.editor.Value(), "\n")
	if pos.Row < 0 || pos.Row >= len(lines) {
		return 0, 0, false
	}
	runes := []rune(lines[pos.Row])
	if pos.Col < 0 || pos.Col >= len(runes) || !isWordRune(runes[pos.Col]) {
		return 0, 0, false
	}
	start := pos.Col
	for start > 0 && isWordRune(runes[start-1]) {
		start--
	}
	end := pos.Col + 1
	for end < len(runes) && isWordRune(runes[end]) {
		end++
	}
	return start, end, true
}

func editorPosBefore(a, b textarea.Position) bool {
	if a.Row != b.Row {
		return a.Row < b.Row
	}
	return a.Col < b.Col
}

func editorPosEqual(a, b textarea.Position) bool {
	return a.Row == b.Row && a.Col == b.Col
}

// editorCoordMap 记录输入框可见区域内每个逻辑位置对应的坐标，
// 一次鼠标手势只构建一次，避免拖选时反复扫描换算。
func (m *Model) editorCoordMap() map[textarea.Position][2]int {
	width := m.contentWidth()
	height := m.editor.Height()
	if height < 1 {
		height = 1
	}
	coords := make(map[textarea.Position][2]int, height*(width+1))
	for y := 0; y < height; y++ {
		for x := 0; x <= width; x++ {
			pos := m.editor.PositionAt(x, y)
			if _, ok := coords[pos]; !ok {
				coords[pos] = [2]int{x, y}
			}
		}
	}
	return coords
}

// editorSelectRange 按 textarea 的半开区间 [start, end) 设置选区。
func (m *Model) editorSelectRange(coords map[textarea.Position][2]int, start, end textarea.Position) bool {
	s, ok := coords[start]
	if !ok {
		return false
	}
	e, ok := coords[end]
	if !ok {
		return false
	}
	m.editor.BeginSelection(s[0], s[1])
	m.editor.ExtendSelection(e[0], e[1])
	return true
}

// editorGraphemeEnd 返回位置所在 grapheme 之后的下一个插入点。
func (m *Model) editorGraphemeEnd(pos textarea.Position) textarea.Position {
	lines := strings.Split(m.editor.Value(), "\n")
	if pos.Row < 0 || pos.Row >= len(lines) {
		return pos
	}
	runes := []rune(lines[pos.Row])
	if pos.Col < 0 || pos.Col >= len(runes) {
		return pos
	}
	cluster, _ := ansi.FirstGraphemeCluster(string(runes[pos.Col:]), ansi.GraphemeWidth)
	if cluster == "" {
		return pos
	}
	return textarea.Position{Row: pos.Row, Col: pos.Col + utf8.RuneCountInString(cluster)}
}

// editorSelectInclusive 选中 anchor 与 focus 覆盖的字符，两端字符都包含。
// 两端相同且 single 为 false 时只收起选区。
func (m *Model) editorSelectInclusive(coords map[textarea.Position][2]int, anchor, focus textarea.Position, single bool) bool {
	if editorPosBefore(focus, anchor) {
		anchor, focus = focus, anchor
	}
	end := focus
	if editorPosBefore(anchor, focus) || single {
		end = m.editorGraphemeEnd(focus)
	}
	return m.editorSelectRange(coords, anchor, end)
}

func (m *Model) editorSelectionCoords() map[textarea.Position][2]int {
	if m.editorSel.coords == nil {
		m.editorSel.coords = m.editorCoordMap()
	}
	return m.editorSel.coords
}

func (m *Model) handleEditorMotion(msg tea.MouseMotionMsg) tea.Cmd {
	x, y, ok := m.editorDragPoint(msg.X, msg.Y)
	if !ok {
		return nil
	}
	pos := m.editor.PositionAt(x, y)
	if m.editorSel.word {
		// 双击后在词内轻微抖动不应改变词边界。
		if pos.Row == m.editorSel.wordRow && pos.Col >= m.editorSel.wordStart && pos.Col < m.editorSel.wordEnd {
			return nil
		}
		m.editorSel.word = false
	}
	if editorPosEqual(pos, m.editorSel.anchor) && !m.editorSel.moved {
		return nil
	}
	if !editorPosEqual(pos, m.editorSel.anchor) {
		m.editorSel.moved = true
	}
	m.editorSelectInclusive(m.editorSelectionCoords(), m.editorSel.anchor, pos, m.editorSel.moved)
	return nil
}

func (m *Model) handleEditorRelease(msg tea.MouseReleaseMsg) tea.Cmd {
	if !m.editorSel.word {
		if x, y, ok := m.editorDragPoint(msg.X, msg.Y); ok {
			pos := m.editor.PositionAt(x, y)
			if !editorPosEqual(pos, m.editorSel.anchor) {
				m.editorSel.moved = true
			}
			if m.editorSel.moved {
				m.editorSelectInclusive(m.editorSelectionCoords(), m.editorSel.anchor, pos, true)
			}
		}
	}
	m.editor.EndSelection()
	if !m.editorSel.moved {
		m.editor.ClearSelection()
		m.editorSel = editorSelectionState{}
		return nil
	}
	text := m.editor.SelectedText()
	m.editor.ClearSelection()
	m.editorSel = editorSelectionState{}
	if strings.TrimSpace(text) == "" {
		m.addWarn("没有选中文本")
		return nil
	}
	m.addSuccess(fmt.Sprintf("copied %d characters", utf8.RuneCountInString(text)))
	return tea.SetClipboard(text)
}

// wordRangeAt 返回 pos 所在单词的 rune 区间 [start, end)。
func (m *Model) wordRangeAt(pos textPos) (int, int, bool) {
	lines := m.contentLines()
	if pos.Line < 0 || pos.Line >= len(lines) {
		return 0, 0, false
	}
	runes := []rune(ansi.Strip(lines[pos.Line]))
	if pos.Rune < 0 || pos.Rune >= len(runes) || !isWordRune(runes[pos.Rune]) {
		return 0, 0, false
	}
	start := pos.Rune
	for start > 0 && isWordRune(runes[start-1]) {
		start--
	}
	end := pos.Rune + 1
	for end < len(runes) && isWordRune(runes[end]) {
		end++
	}
	return start, end, true
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func (m *Model) handleMouseMotion(msg tea.MouseMotionMsg) tea.Cmd {
	if m.editorSel.dragging {
		return m.handleEditorMotion(msg)
	}
	if !m.selection.dragging {
		return nil
	}
	if !m.selection.moved && msg.X == m.selection.pressX && msg.Y == m.selection.pressY {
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
	if m.selection.word {
		// 双击后在词内轻微抖动不应改变词边界。
		start, end := orderPositions(m.selection.anchor, m.selection.focus)
		if pos.Line == start.Line && pos.Rune >= start.Rune && pos.Rune <= end.Rune {
			return nil
		}
		m.selection.word = false
	}
	if selectionMoved(m.selection.anchor, pos) {
		m.selection.moved = true
		m.selection.active = true
	}
	m.selection.focus = pos
	if m.selection.active {
		m.refreshViewport()
	}
	return nil
}

func (m *Model) handleMouseRelease(msg tea.MouseReleaseMsg) tea.Cmd {
	if m.editorSel.dragging {
		return m.handleEditorRelease(msg)
	}
	if !m.selection.dragging {
		return nil
	}
	if !m.selection.word && (msg.X != m.selection.pressX || msg.Y != m.selection.pressY) {
		if pos, ok := m.positionAt(msg.X, msg.Y); ok {
			if selectionMoved(m.selection.anchor, pos) {
				m.selection.moved = true
				m.selection.active = true
			}
			m.selection.focus = pos
		}
	}
	m.selection.dragging = false
	m.selection.active = false

	if !m.selection.moved {
		m.selection = selectionState{}
		m.refreshViewport()
		m.toggleBlockAt(msg.Y)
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
	pos, ok := m.positionAt(x, y)
	if !ok {
		return 0, 0, false
	}
	lines := m.contentLines()
	runes := []rune(ansi.Strip(lines[pos.Line]))
	return pos.Line, ansi.StringWidth(string(runes[:clampInt(pos.Rune, 0, len(runes))])), true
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
	row := y - headerRows + m.viewport.YOffset()
	vr, ok := m.visualRowAt(row)
	if !ok {
		return textPos{}, false
	}
	lines := m.contentLines()
	if vr.line < 0 || vr.line >= len(lines) {
		return textPos{}, false
	}
	spans := runeSpans(ansi.Strip(lines[vr.line]))
	local := 0
	for _, span := range spans {
		if span.rune < vr.startRune {
			continue
		}
		if span.rune >= vr.endRune {
			break
		}
		if max(0, x) < local+span.w {
			return textPos{Line: vr.line, Rune: span.rune}, true
		}
		local += span.w
	}
	return textPos{Line: vr.line, Rune: vr.endRune}, true
}

// visualRowAt 返回全局视觉行对应的行内字符区间；只对命中的行做宽字符切分。
func (m *Model) visualRowAt(row int) (visualRow, bool) {
	width := m.viewport.Width()
	if width <= 0 {
		width = m.contentWidth()
	}
	if width <= 0 || row < 0 {
		return visualRow{}, false
	}
	lines := m.contentLines()
	if len(lines) == 0 {
		return visualRow{}, false
	}
	rowCount := 0
	for index, line := range lines {
		lineWidth := ansi.StringWidth(line)
		height := 1
		if lineWidth > 0 {
			height = (lineWidth + width - 1) / width
		}
		if row < rowCount+height {
			chunks := wrapRuneRows(index, ansi.Strip(line), width)
			chunk := row - rowCount
			if chunk >= len(chunks) {
				chunk = len(chunks) - 1
			}
			if chunk < 0 {
				chunk = 0
			}
			return chunks[chunk], true
		}
		rowCount += height
	}
	// 点击位置在内容下方：贴到最后一行。
	last := len(lines) - 1
	chunks := wrapRuneRows(last, ansi.Strip(lines[last]), width)
	return chunks[len(chunks)-1], true
}

type runeSpan struct {
	rune int // 起始 rune 下标
	n    int // 覆盖的 rune 数
	cell int // 起始显示列
	w    int // 显示宽度
}

// runeSpans 按 grapheme cluster 切分文本并记录每个簇的 rune 下标和显示宽度，
// 宽度口径与 ansi.StringWidth 一致。
func runeSpans(plain string) []runeSpan {
	var spans []runeSpan
	runeIndex, cell := 0, 0
	for s := plain; s != ""; {
		cluster, width := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
		if cluster == "" {
			break
		}
		n := utf8.RuneCountInString(cluster)
		spans = append(spans, runeSpan{rune: runeIndex, n: n, cell: cell, w: width})
		runeIndex += n
		cell += width
		s = s[len(cluster):]
	}
	return spans
}

// wrapRuneRows 复刻 viewport 的软换行：每行按宽度切成若干视觉行，
// 越过右边界的宽字符整体移到下一行（和 ansi.Cut 的行为一致）。
func wrapRuneRows(index int, plain string, width int) []visualRow {
	spans := runeSpans(plain)
	total := 0
	if len(spans) > 0 {
		last := spans[len(spans)-1]
		total = last.cell + last.w
	}
	if total == 0 {
		return []visualRow{{line: index}}
	}
	var rows []visualRow
	for boundary := 0; boundary < total; boundary += width {
		end := boundary + width
		first, last := -1, -1
		for i, span := range spans {
			if span.cell+span.w <= boundary {
				continue
			}
			if first < 0 {
				first = i
			}
			if span.cell+span.w > end {
				break
			}
			last = i
		}
		if first < 0 {
			break
		}
		if last < first {
			// 视口比单个字符还窄：这一行留空，字符留给下一行。
			rows = append(rows, visualRow{line: index, startRune: spans[first].rune, endRune: spans[first].rune})
			continue
		}
		rows = append(rows, visualRow{
			line:      index,
			startRune: spans[first].rune,
			endRune:   spans[last].rune + spans[last].n,
		})
	}
	if len(rows) == 0 {
		rows = append(rows, visualRow{line: index})
	}
	return rows
}

// visualRows 返回全部视觉行（测试和整表场景使用）。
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
		rows = append(rows, wrapRuneRows(index, ansi.Strip(line), width)...)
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
		endRune := clampInt(end.Rune+1, 0, len(text))
		return string(text[startRune:endRune])
	}
	var parts []string
	first := plain(start.Line)
	parts = append(parts, string(first[clampInt(start.Rune, 0, len(first)):]))
	for line := start.Line + 1; line < end.Line; line++ {
		parts = append(parts, string(plain(line)))
	}
	last := plain(end.Line)
	parts = append(parts, string(last[:clampInt(end.Rune+1, 0, len(last))]))
	return strings.Join(parts, "\n")
}

// selectionMoved 判断拖选是否真的移动过：端点按“光标下的字符”解释，
// 落在相邻字符上就意味着至少选中了两个字符。
func selectionMoved(anchor, pos textPos) bool {
	if anchor.Line != pos.Line {
		return true
	}
	return anchor.Rune != pos.Rune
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
			to = end.Rune + 1
		}
		from = clampInt(from, 0, length)
		to = clampInt(to, 0, length)
		if from >= to {
			continue
		}
		out[line] = reverseRunes(out[line], [][2]int{{from, to}})
	}
	return out
}

// toggleBlockAt 在单击（而不是拖选）时切换工具块或思考块的展开状态；
// 没有可折叠内容的短块不响应。
func (m *Model) toggleBlockAt(y int) {
	r := m.rangeAtRow(y)
	if r == nil || r.block == nil {
		return
	}
	b := r.block
	switch r.kind {
	case blockTool:
		if !m.toolFoldable(b) {
			return
		}
		b.expanded = !b.expanded
	case blockThinking:
		if !m.thinkingFoldable(b) {
			return
		}
		if m.thinkingExpanded(b) {
			b.thinking = thinkingClosed
		} else {
			b.thinking = thinkingOpen
		}
	default:
		return
	}
	m.rebuildHistory()
}

// toggleRowAt 判断屏幕行是否落在单击会切换展开状态的块内。
func (m *Model) toggleRowAt(y int) bool {
	r := m.rangeAtRow(y)
	if r == nil || r.block == nil {
		return false
	}
	switch r.kind {
	case blockTool:
		return m.toolFoldable(r.block)
	case blockThinking:
		return m.thinkingFoldable(r.block)
	}
	return false
}

func (m *Model) rangeAtRow(y int) *blockRange {
	headerRows := 0
	if m.ui.Header {
		headerRows = 1
	}
	line := y - headerRows + m.viewport.YOffset()
	for i := range m.ranges {
		r := &m.ranges[i]
		if line < r.start || line >= r.end || r.block == nil {
			continue
		}
		return r
	}
	// 流式块不在 m.ranges 里（内容一直在变），按当前渲染结果现场补一个范围，
	// 让输出中的块也能点击折叠/展开。
	if m.current != nil {
		if rendered := m.renderBlock(m.current); rendered != "" {
			start := len(m.visualHistory)
			end := start + len(wrappedBlockLines(m.current, rendered, m.viewportWrapWidth()))
			if line >= start && line < end {
				return &blockRange{start: start, end: end, kind: m.current.kind, block: m.current}
			}
		}
	}
	return nil
}
