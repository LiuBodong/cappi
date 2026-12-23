package tui

import (
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/LiuBodong/cappi/internal/ai"
)

func (m *Model) reseed() {
	all := m.cfg.Agent.Messages()
	m.lastAssistant = ""
	for _, msg := range all {
		if msg.Role == ai.RoleAssistant {
			if text := msg.Text(); text != "" {
				m.lastAssistant = text
			}
		}
	}
	messages := all
	const maxMessages = 20
	if len(messages) > maxMessages {
		messages = messages[len(messages)-maxMessages:]
	}
	for _, msg := range messages {
		switch msg.Role {
		case ai.RoleUser:
			text := msg.Text()
			if strings.TrimSpace(text) == "" {
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(text), "<conversation_summary>") {
				m.addNotice("history: compacted summary")
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(text), interruptTag) {
				m.addFinal(&block{kind: blockNotice, text: interruptText})
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(text), workspaceTag) {
				m.addFinal(&block{kind: blockNotice, text: workspaceNoticeTx})
				continue
			}
			m.addFinal(&block{kind: blockUser, text: text})
		case ai.RoleAssistant:
			if text := msg.Text(); text != "" {
				m.addFinal(&block{kind: blockAssistant, text: text})
			}
			for _, call := range msg.ToolCalls() {
				m.addFinal(&block{
					kind:      blockTool,
					toolID:    call.ID,
					toolName:  call.Name,
					toolArgs:  toolSummary(call),
					toolStats: toolCallStats(call),
					toolRaw:   call.Arguments,
					toolDone:  true,
				})
			}
		case ai.RoleTool:
			for i := len(m.blocks) - 1; i >= 0; i-- {
				blk := m.blocks[i]
				if blk.kind == blockTool && blk.toolID == msg.ToolCallID {
					blk.toolOutput = msg.Text()
					blk.toolErr = msg.IsError
					break
				}
			}
		}
	}
	m.rebuildHistory()
}

func (m *Model) rebuildHistory() {
	var b strings.Builder
	if len(m.historyBuf) > 0 {
		b.Grow(len(m.historyBuf) + 256)
	}
	m.ranges = make([]blockRange, 0, len(m.blocks))
	visual := 0
	lineStart := 0
	width := m.viewportWrapWidth()
	visualLines := make([]string, 0, len(m.visualHistory)+16)
	for _, blk := range m.blocks {
		if blk == m.current {
			continue
		}
		rendered := m.renderBlock(blk)
		if rendered == "" {
			continue
		}
		blk.lineStart = lineStart
		lineStart += strings.Count(rendered, "\n") + 1
		b.WriteString(rendered)
		b.WriteString("\n")
		wrapped := wrappedBlockLines(blk, rendered, width)
		visualLines = append(visualLines, wrapped...)
		m.ranges = append(m.ranges, blockRange{
			start: visual,
			end:   visual + len(wrapped),
			kind:  blk.kind,
			block: blk,
		})
		// 块之间没有空行：每个块写入后只补了一个换行符。
		visual += len(wrapped)
	}
	m.historyBuf = b.String()
	m.historyLines = strings.Split(m.historyBuf, "\n")
	m.visualHistory = trimTrailingEmptyLines(visualLines)
	m.visualWidth = width
	m.recomputeSearch()
	m.refreshViewport()
}

// visualHeight 计算一段渲染文本在 viewport 软换行下占用的行数。
func (m *Model) visualHeight(text string) int {
	width := m.viewport.Width()
	if width <= 0 {
		width = m.contentWidth()
	}
	if width <= 0 {
		return strings.Count(text, "\n") + 1
	}
	total := 0
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			total++
			continue
		}
		lines := int(math.Ceil(float64(ansi.StringWidth(line)) / float64(width)))
		if lines < 1 {
			lines = 1
		}
		total += lines
	}
	return total
}

// visualOffsetForLine 把内容行号换算成 viewport 的视觉行偏移。
func (m *Model) visualOffsetForLine(target int) int {
	lines := m.contentLines()
	offset := 0
	for i := 0; i < target && i < len(lines); i++ {
		if lines[i] == "" {
			offset++
			continue
		}
		width := m.viewport.Width()
		if width <= 0 {
			width = m.contentWidth()
		}
		height := int(math.Ceil(float64(ansi.StringWidth(lines[i])) / float64(width)))
		if height < 1 {
			height = 1
		}
		offset += height
	}
	return offset
}

func (m *Model) refreshViewport() {
	atBottom := m.viewport.AtBottom()
	width := m.viewportWrapWidth()
	var lines []string
	if !m.search.active && !m.selection.active && m.visualWidth == width {
		lines = m.visualHistory
		if m.current != nil {
			if rendered := m.renderBlock(m.current); rendered != "" {
				lines = append(lines[:len(lines):len(lines)], wrappedBlockLines(m.current, rendered, width)...)
				lines = trimTrailingEmptyLines(lines)
			}
		}
	} else {
		lines = m.contentLines()
		if m.search.active {
			lines = m.decorateSearch(lines)
		}
		if m.selection.active {
			lines = m.decorateSelection(lines)
		}
		lines = wrapVisualLines(lines, width)
	}
	m.viewport.SetContentLines(lines)
	if atBottom {
		m.viewport.GotoBottom()
	}
}

// viewportWrapWidth 返回转写区预换行使用的显示宽度。
func (m *Model) viewportWrapWidth() int {
	if width := m.viewport.Width(); width > 0 {
		return width
	}
	return m.contentWidth()
}

// wrapRenderedLines 把一个块渲染结果按显示宽度拆成视觉行。
func wrapRenderedLines(rendered string, width int) []string {
	return wrapVisualLines(strings.Split(rendered, "\n"), width)
}

// wrappedBlockLines 缓存块的换行结果，只有渲染内容或宽度变化时才重新扫描行宽。
func wrappedBlockLines(blk *block, rendered string, width int) []string {
	if blk.wrapped != nil && blk.wrapWidth == width && blk.wrapSrc == rendered {
		return blk.wrapped
	}
	wrapped := wrapRenderedLines(rendered, width)
	blk.wrapSrc = rendered
	blk.wrapWidth = width
	blk.wrapped = wrapped
	return wrapped
}

func wrapVisualLines(lines []string, width int) []string {
	if width <= 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		lineWidth := ansi.StringWidth(line)
		if lineWidth <= width {
			out = append(out, line)
			continue
		}
		for cut := 0; cut < lineWidth; cut += width {
			out = append(out, ansi.Cut(line, cut, cut+width))
		}
	}
	return out
}

func trimTrailingEmptyLines(lines []string) []string {
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
