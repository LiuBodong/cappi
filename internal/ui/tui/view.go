package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func (m *Model) layout() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	if m.editor.Width() != m.contentWidth() {
		m.editor.SetWidth(m.contentWidth())
	}
	editorHeight := m.editor.Height()
	if editorHeight < 1 {
		editorHeight = 1
	}
	paletteHeight := 0
	if m.picker != nil {
		paletteHeight = strings.Count(m.picker.view(m), "\n") + 1
	} else if view := m.shellCompletionView(); view != "" {
		paletteHeight = strings.Count(view, "\n") + 1
	} else if view := m.paletteView(); view != "" {
		paletteHeight = strings.Count(view, "\n") + 1
	}
	extra := 0
	if m.search.active {
		extra = 1
	}
	if m.prompt != nil {
		extra++
	}
	if len(m.pendingImages) > 0 {
		extra++
	}
	frameHeight := 2 + editorHeight + paletteHeight + extra
	footerRows := 2
	if m.ui.InlineFooter {
		footerRows = 0
	}
	headerRows := 1
	if !m.ui.Header {
		headerRows = 0
	}
	viewportHeight := m.height - headerRows - frameHeight - footerRows
	if viewportHeight < 3 {
		viewportHeight = 3
	}
	oldWidth, oldHeight := m.viewport.Width(), m.viewport.Height()
	atBottom := m.viewport.AtBottom()
	m.viewport.SetWidth(m.width)
	m.viewport.SetHeight(viewportHeight)
	// 只有宽度变化会改变换行和 Markdown 排版，才需要重建整段转写。
	if oldWidth != m.width {
		m.rebuildHistory()
		return
	}
	if oldHeight != viewportHeight && atBottom {
		m.viewport.GotoBottom()
	}
}

func (m *Model) View() tea.View {
	var view tea.View
	view.AltScreen = true
	view.WindowTitle = "cappi"
	view.MouseMode = tea.MouseModeCellMotion

	var body strings.Builder
	if m.tree != nil {
		// 树面板占满整屏，和 pi 的 Session Tree 一样不保留应用头。
		height := m.height
		if height < 8 {
			height = 8
		}
		lines := m.treeView(height)
		for i := 0; i < height; i++ {
			if i < len(lines) {
				body.WriteString(lines[i])
			}
			body.WriteString("\n")
		}
		view.SetContent(m.overlayToasts(body.String()))
		return view
	}
	if m.settings != nil {
		if m.ui.Header {
			body.WriteString(m.headerView())
			body.WriteString("\n")
		}
		height := m.height - 1
		if !m.ui.Header {
			height = m.height
		}
		lines := m.settingsView(height)
		for i := 0; i < height; i++ {
			if i > 0 {
				body.WriteString("\n")
			}
			if i < len(lines) {
				body.WriteString(lines[i])
			}
		}
		view.SetContent(m.overlayToasts(body.String()))
		return view
	}

	if m.ui.Header {
		body.WriteString(m.headerView())
		body.WriteString("\n")
	}
	body.WriteString(m.viewport.View())
	body.WriteString("\n")
	prefix := body.String()
	panelLines, editorLine := m.editorPanel()
	for _, line := range panelLines {
		body.WriteString(line)
		body.WriteString("\n")
	}
	if cursor := m.editorCursor(strings.Count(prefix, "\n"), editorLine); cursor != nil {
		view.Cursor = cursor
	}
	if !m.ui.InlineFooter {
		row1, row2 := m.footerView()
		body.WriteString(row1)
		body.WriteString("\n")
		body.WriteString(row2)
	}
	view.SetContent(m.overlayToasts(body.String()))
	return view
}

func (m *Model) headerView() string {
	title := m.theme.Header.Render("cappi " + m.cfg.Version)
	hint := m.theme.Dim.Render("  / 查看命令 · ctrl+j 换行 · esc 中断")
	if m.width > 0 && lipgloss.Width(title)+lipgloss.Width(hint) > m.width {
		return title
	}
	return title + hint
}

func (m *Model) pendingImageView() string {
	count := len(m.pendingImages)
	label := fmt.Sprintf("[image %d]", count)
	return m.theme.Accent.Render(label) + m.theme.Dim.Render("  ctrl+v 继续粘贴 · esc 清除")
}

// editorCursor 把 textarea 的内部光标坐标换算到整屏，并套上 settings 里的形状。
// 选择器、提示输入和搜索占用键盘时不显示，避免光标停在不可输入的输入框里。
func (m *Model) editorCursor(prefixLines, editorLine int) *tea.Cursor {
	if m.picker != nil || m.prompt != nil || m.search.active {
		return nil
	}
	cursor := m.editor.Cursor()
	if cursor == nil {
		return nil
	}
	// 滚轮把输入框滚离光标时，光标不在可见区域，不显示。
	height := m.editor.Height()
	if height < 1 {
		height = 1
	}
	if cursor.Position.Y < 0 || cursor.Position.Y >= height {
		return nil
	}
	// 面板内容行以 "│ " 开头。
	cursor.Position.X += 2
	cursor.Position.Y += prefixLines + editorLine
	cursor.Shape = cursorShape(m.ui.CursorStyle)
	return cursor
}

// editorAboveContent 返回输入框上方出现在同一面板里的行。
func (m *Model) editorAboveContent() []string {
	var content []string
	if m.search.active {
		content = append(content, m.searchView())
	}
	if m.prompt != nil {
		content = append(content, m.promptView())
	}
	if len(m.pendingImages) > 0 {
		content = append(content, m.pendingImageView())
	}
	if m.picker != nil {
		content = append(content, strings.Split(m.picker.view(m), "\n")...)
	} else if view := m.shellCompletionView(); view != "" {
		content = append(content, strings.Split(view, "\n")...)
	} else if view := m.paletteView(); view != "" {
		content = append(content, strings.Split(view, "\n")...)
	}
	return content
}

// editorPanel 返回面板行，以及编辑器首行在面板行里的下标（含顶边框）。
func (m *Model) editorPanel() ([]string, int) {
	width := m.width
	if width <= 0 {
		width = 80
	}
	content := m.editorAboveContent()
	editorLine := len(content)
	content = append(content, strings.Split(m.editor.View(), "\n")...)
	title := ""
	hint := "enter 发送 · ctrl+j 换行 · ctrl+o 工具展开/收起 · ctrl+t 思考展开/收起 · / 命令 · esc 中断"
	if m.running {
		hint = "enter 排队 steering · alt+enter follow-up · ctrl+o 工具 · ctrl+t 思考 · esc 中断"
	}
	if lipgloss.Width(hint) > width-6 {
		hint = "enter 发送 · ctrl+o 工具 · ctrl+t 思考 · / 命令"
	}
	if lipgloss.Width(hint) > width-6 {
		hint = "enter 发送 · / 命令"
	}
	if width-4 < 28 {
		hint = ""
	}
	if m.ui.InlineFooter {
		return inlinePanel(m.footerRow1(max(8, width-2)), m.footerRow2(max(8, width-2)), content, width, m.theme.Border), editorLine + 1
	}
	return panel(title, hint, content, width, m.theme.Border), editorLine + 1
}
