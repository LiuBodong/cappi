package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

type blockKind int

const (
	blockUser blockKind = iota
	blockAssistant
	blockThinking
	blockTool
	blockNotice
	blockError
	blockInfo
	blockWelcome
	blockTelemetry
)

type block struct {
	kind          blockKind
	text          string
	rendered      string
	renderedWidth int
	renderedBytes int
	renderedAt    time.Time
	// renderedThinking 记住渲染时的展开状态，状态切换后缓存失效。
	renderedThinking bool
	renderedDark     bool
	renderedLatex    bool
	wrapWidth        int
	wrapSrc          string
	wrapped          []string
	copies           []codeCopy
	lineStart        int
	skill            string
	final            bool

	toolID       string
	toolName     string
	toolArgs     string
	toolStats    string
	toolRaw      json.RawMessage
	toolStart    time.Time
	toolDone     bool
	toolErr      bool
	toolDetail   string
	toolOutput   string
	toolProgress string
	toolDur      time.Duration
	expanded     bool
	thinking     thinkingView
	userCache    userRenderCache
	toolCache    toolRenderCache
}

// userRenderCache 缓存用户消息的样式渲染，避免每次重建历史都重新套用整行背景。
type userRenderCache struct {
	computed bool
	rendered string
	width    int
	dark     bool
	text     string
	skill    string
}

// toolRenderCache 缓存已结束工具块的渲染结果。旧工具块每次重建历史都重新渲染，
// 尤其 edit/write 会反复解析 JSON、算 diff 和高亮代码，长会话里开销很大。
type toolRenderCache struct {
	computed bool
	rendered string
	width    int
	dark     bool
	expanded bool
	native   bool
	glyph    string
	result   string
	done     bool
	err      bool
	dur      time.Duration
	name     string
	args     string
	stats    string
	detail   string
	output   string
	raw      json.RawMessage
}

func (m *Model) toolRenderCacheValid(c *toolRenderCache, b *block, width int, native, expanded bool) bool {
	return c.computed &&
		c.width == width &&
		c.dark == m.theme.Dark &&
		c.expanded == expanded &&
		c.native == native &&
		c.glyph == m.glyphs.ToolCall &&
		c.result == m.glyphs.ToolResult &&
		c.done == b.toolDone &&
		c.err == b.toolErr &&
		c.dur == b.toolDur &&
		c.name == b.toolName &&
		c.args == b.toolArgs &&
		c.stats == b.toolStats &&
		c.detail == b.toolDetail &&
		c.output == b.toolOutput &&
		bytes.Equal(c.raw, b.toolRaw)
}

func (m *Model) storeToolRenderCache(c *toolRenderCache, b *block, width int, native, expanded bool, rendered string) {
	*c = toolRenderCache{
		computed: true,
		rendered: rendered,
		width:    width,
		dark:     m.theme.Dark,
		expanded: expanded,
		native:   native,
		glyph:    m.glyphs.ToolCall,
		result:   m.glyphs.ToolResult,
		done:     b.toolDone,
		err:      b.toolErr,
		dur:      b.toolDur,
		name:     b.toolName,
		args:     b.toolArgs,
		stats:    b.toolStats,
		detail:   b.toolDetail,
		output:   b.toolOutput,
		raw:      b.toolRaw,
	}
}

// thinkingView 是单个思考块的展开状态，零值跟随全局 hideThinking。
type thinkingView int

const (
	thinkingDefault thinkingView = iota
	thinkingOpen
	thinkingClosed
)

const (
	toolPreviewLines = 4
	// streamRenderInterval 限制流式消息重排 Markdown 的频率，避免每个 delta 都全量渲染。
	streamRenderInterval = 150 * time.Millisecond

	// interruptTag 是取消时写进会话的消息标签，界面只显示 interruptText。
	interruptTag  = "<user_interrupt>"
	interruptText = "用户取消"
	// workspaceTag 与 agent.WorkspaceTag 对应：对话回退了但文件未回退时写给模型的上下文提示。
	workspaceTag      = "<workspace_state>"
	workspaceNoticeTx = "文件未随对话回退，当前磁盘差异已告知模型"
	canceledText      = "已取消"
)

func (m *Model) renderBlock(b *block) string {
	width := m.width
	if width <= 0 {
		width = 80
	}
	switch b.kind {
	case blockUser:
		if b.userCache.computed && b.userCache.width == width && b.userCache.dark == m.theme.Dark &&
			b.userCache.text == b.text && b.userCache.skill == b.skill {
			return b.userCache.rendered
		}
		label := "› "
		if b.skill != "" {
			label = "› /" + b.skill + "  "
		}
		rendered := m.theme.UserBg.Inherit(m.theme.Text).Width(width).Padding(0, 1).Render(label + b.text)
		b.userCache = userRenderCache{
			computed: true,
			rendered: rendered,
			width:    width,
			dark:     m.theme.Dark,
			text:     b.text,
			skill:    b.skill,
		}
		return rendered
	case blockAssistant:
		width := m.contentWidth()
		// 文本还在增长时不能只按宽度命中缓存，否则整段流式输出都停在第一次的渲染结果。
		if b.rendered != "" && b.renderedWidth == width && b.renderedBytes == len(b.text) &&
			b.renderedDark == m.theme.Dark && b.renderedLatex == m.ui.RenderMath {
			return b.rendered
		}
		// 流式期间按固定间隔重排 Markdown；宽度、主题或公式设置变化或消息定稿时立即重排。
		if b.final || b.rendered == "" || b.renderedWidth != width ||
			b.renderedDark != m.theme.Dark || b.renderedLatex != m.ui.RenderMath ||
			time.Since(b.renderedAt) >= streamRenderInterval {
			rendered := renderMarkdownWith(b.text, width, m.theme.Dark, b.final, m.ui.RenderMath)
			b.rendered = rendered.text
			b.copies = rendered.copies
			b.renderedWidth = width
			b.renderedBytes = len(b.text)
			b.renderedDark = m.theme.Dark
			b.renderedLatex = m.ui.RenderMath
			b.renderedAt = time.Now()
		}
		if b.rendered != "" {
			return b.rendered
		}
		return m.theme.Text.Render(b.text)
	case blockThinking:
		// 折叠状态、闪烁标记和 Running 计时都在渲染结果里，定稿后缓存才可靠；
		// 展开状态或宽度变化时必须立即重排。
		expanded := m.thinkingExpanded(b)
		stateOK := b.rendered != "" && b.renderedThinking == expanded && b.renderedWidth == m.width && b.renderedDark == m.theme.Dark
		if b.final && stateOK && b.renderedBytes == len(b.text) {
			return b.rendered
		}
		if !stateOK || time.Since(b.renderedAt) >= streamRenderInterval {
			b.rendered = m.renderThinking(b)
			b.renderedThinking = expanded
			b.renderedWidth = m.width
			b.renderedDark = m.theme.Dark
			b.renderedBytes = len(b.text)
			b.renderedAt = time.Now()
		}
		return b.rendered
	case blockTool:
		return m.renderTool(b, width)
	case blockNotice:
		return m.theme.Yellow.Render("! " + b.text)
	case blockError:
		return m.theme.Red.Render("✗ " + b.text)
	case blockInfo:
		if b.rendered != "" {
			return b.rendered
		}
		return m.theme.Text.Render(b.text)
	case blockWelcome:
		return m.renderWelcome(width)
	case blockTelemetry:
		return m.theme.Green.Render("✓ ") + m.theme.Dim.Render(b.text)
	}
	return b.text
}

// thinkingFoldable 判断折叠后能否省出空间：至少要有一行藏在预览和提示行之后。
func (m *Model) thinkingFoldable(b *block) bool {
	return len(nonEmptyLines(b.text)) > m.ui.ThinkingPeek.Lines+1
}

// thinkingExpanded 决定思考块是否显示完整内容：单击切换会覆盖全局 hideThinking，
// 内容太短、折叠没有意义的块始终展开。
func (m *Model) thinkingExpanded(b *block) bool {
	if !m.thinkingFoldable(b) {
		return true
	}
	switch b.thinking {
	case thinkingOpen:
		return true
	case thinkingClosed:
		return false
	}
	return !m.hideThinking
}

// toolFoldable 判断折叠时是否有被藏起来的输出行。
func (m *Model) toolFoldable(b *block) bool {
	if b.expanded {
		return true
	}
	native := m.ui.ToolView.Mode == "native" || slicesContains(m.ui.ToolView.Exclude, b.toolName)
	if lines, _ := diffPreviewLines(b); len(lines) > 0 {
		limit := diffPreviewMaxLines
		if native {
			limit = toolPreviewLines + 2
		}
		return len(lines) > limit
	}
	output := strings.TrimRight(b.toolOutput, "\n")
	if output == "" {
		return false
	}
	limit := toolPreviewLines
	if native {
		limit = toolPreviewLines + 2
	}
	return strings.Count(output, "\n")+1 > limit
}

// invalidateThinkingRenders 清掉思考块的渲染缓存（标记图标、预览行数等设置变化时）。
func (m *Model) invalidateThinkingRenders() {
	for _, b := range m.blocks {
		if b.kind == blockThinking {
			b.rendered = ""
		}
	}
}

// blinkOn 每 500ms 翻转一次，给运行中的块做闪烁标记。
func blinkOn() bool {
	return time.Now().UnixMilli()/500%2 == 0
}

// toolMarker 是工具块行首的圆点：绿=完成、红=失败、黄=运行中（闪烁）。
func (m *Model) toolMarker(b *block) string {
	glyph := m.glyphs.ToolCall
	switch {
	case b.toolDone && b.toolErr:
		return m.theme.Red.Render(glyph)
	case b.toolDone:
		return m.theme.Green.Render(glyph)
	case blinkOn():
		return m.theme.Yellow.Render(glyph)
	default:
		return m.theme.Dim.Render(glyph)
	}
}

// thinkingMarker 思考中显示旋转指示，完成后变成实心圆。
func (m *Model) thinkingMarker(b *block) string {
	if b.final {
		return m.theme.Accent.Render(m.glyphs.ToolCall)
	}
	return m.spinner.View()
}

// renderThinking 渲染思考块：首行是标记和 think 标题，正文可折叠。
func (m *Model) renderThinking(b *block) string {
	header := m.thinkingMarker(b) + " " + m.theme.Text.Render("think")
	var out strings.Builder
	out.WriteString(header)

	// 思考内容是原始文本，模型偶尔会输出一长串空行。逐行渲染非空行，
	// 既不会留下大片空白，也不会被多行样式对齐补成整行空格。
	if m.thinkingExpanded(b) {
		for _, line := range nonBlankLines(b.text) {
			out.WriteString("\n  ")
			out.WriteString(m.theme.Dim.Italic(true).Render(line))
		}
		return out.String()
	}
	lines := nonEmptyLines(b.text)
	if len(lines) == 0 {
		return out.String()
	}
	peekLines := m.ui.ThinkingPeek.Lines
	start := len(lines) - peekLines
	if start < 0 {
		start = 0
	}
	width := max(16, m.contentWidth()-lipgloss.Width(header)-2)
	for _, line := range lines[start:] {
		out.WriteString("\n  ")
		out.WriteString(m.theme.Dim.Render(truncate(line, width)))
	}
	out.WriteString("\n  ")
	out.WriteString(m.theme.Dim.Render("… 已折叠，点击或 ctrl+t 可展开"))
	return out.String()
}

// nonBlankLines 丢掉空白行和行尾空白，保留行首缩进，供思考块紧凑显示。
func nonBlankLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

func nonEmptyLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

func (m *Model) renderTool(b *block, width int) string {
	native := m.ui.ToolView.Mode == "native" || slicesContains(m.ui.ToolView.Exclude, b.toolName)
	expanded := m.expanded || b.expanded
	// 运行中的工具块有闪烁和计时，不缓存；已完成块在状态不变时直接复用结果。
	if b.toolDone && m.toolRenderCacheValid(&b.toolCache, b, width, native, expanded) {
		return b.toolCache.rendered
	}
	rendered := m.renderToolUncached(b, width, native, expanded)
	if b.toolDone {
		m.storeToolRenderCache(&b.toolCache, b, width, native, expanded, rendered)
	}
	return rendered
}

func (m *Model) renderToolUncached(b *block, width int, native, expanded bool) string {
	if native {
		return m.renderToolNative(b, width)
	}

	title := m.toolMarker(b) + " " + m.theme.Bold.Render(b.toolName) + "(" + m.theme.Muted.Render(b.toolArgs) + ")"
	status := m.theme.Yellow.Render("Running")
	if b.toolDone {
		status = m.theme.Green.Render("Done")
		if b.toolErr {
			status = m.theme.Red.Render("Failed")
		}
	}
	detail := b.toolStats
	if detail == "" {
		detail = b.toolDetail
	}
	if b.toolDone && detail != "" {
		status += m.theme.Dim.Render(" · " + detail)
	}
	if b.toolDone && b.toolDur > 0 {
		status += m.theme.Dim.Render(" · " + formatDuration(b.toolDur))
	}
	if !b.toolDone && !b.toolStart.IsZero() {
		if elapsed := time.Since(b.toolStart); elapsed >= time.Second {
			status += m.theme.Dim.Render(" · " + formatElapsed(elapsed))
		}
	}
	summary := m.theme.Dim.Render("  "+m.glyphs.ToolResult+"  ") + status

	var out strings.Builder
	out.WriteString(title)
	out.WriteString("\n")
	out.WriteString(summary)

	if !b.toolDone && b.toolProgress != "" {
		for _, line := range tailLines(b.toolProgress, 3) {
			out.WriteString("\n")
			out.WriteString(m.theme.Dim.Render("    " + truncate(line, max(8, width-4))))
		}
		return out.String()
	}

	if diff := m.renderDiffPreview(b, width); diff != "" {
		out.WriteString("\n")
		out.WriteString(diff)
		return out.String()
	}

	output := strings.TrimRight(b.toolOutput, "\n")
	if output == "" {
		return out.String()
	}
	lines := strings.Split(output, "\n")
	limit := toolPreviewLines
	if expanded {
		limit = len(lines)
	}
	for i := 0; i < len(lines) && i < limit; i++ {
		out.WriteString("\n")
		out.WriteString(m.theme.Dim.Render("    " + truncate(lines[i], max(8, width-4))))
	}
	if limit < len(lines) {
		out.WriteString("\n")
		out.WriteString(m.theme.Dim.Render(fmt.Sprintf("    … %d more lines · 点击或 ctrl+o 可展开", len(lines)-limit)))
	}
	return out.String()
}

func slicesContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (m *Model) renderToolNative(b *block, width int) string {
	style := m.theme.ToolPendingBg
	if b.toolDone {
		style = m.theme.ToolSuccessBg
		if b.toolErr {
			style = m.theme.ToolErrorBg
		}
	}
	header := m.toolMarker(b) + " " + m.theme.Bold.Render(b.toolName) + " " + m.theme.Muted.Render(b.toolArgs)
	lines := []string{header}
	if !b.toolDone && !b.toolStart.IsZero() {
		status := "Running"
		if elapsed := time.Since(b.toolStart); elapsed >= time.Second {
			status += " · " + formatElapsed(elapsed)
		}
		lines = append(lines, m.theme.Dim.Render(status))
	}
	if detail := firstNonEmpty(b.toolStats, b.toolDetail); detail != "" && b.toolDone {
		lines = append(lines, m.theme.Dim.Render(detail+" · "+formatDuration(b.toolDur)))
	}
	limit := toolPreviewLines + 2
	if m.expanded || b.expanded {
		limit = 40
	}
	if diff := m.renderDiffPreview(b, width-4); diff != "" {
		for i, line := range strings.Split(diff, "\n") {
			if i >= limit {
				break
			}
			lines = append(lines, line)
		}
	} else if output := strings.TrimRight(b.toolOutput, "\n"); output != "" {
		for i, line := range strings.Split(output, "\n") {
			if i >= limit {
				lines = append(lines, m.theme.Dim.Render(fmt.Sprintf("… %d more lines · 点击或 ctrl+o 可展开", len(strings.Split(output, "\n"))-limit)))
				break
			}
			lines = append(lines, m.theme.Dim.Render(truncate(line, max(8, width-8))))
		}
	}
	return style.Width(width).Padding(0, 1).Render(strings.Join(lines, "\n"))
}

func tailLines(text string, n int) []string {
	lines := nonEmptyLines(text)
	if len(lines) <= n {
		return lines
	}
	return lines[len(lines)-n:]
}

func (m *Model) renderWelcome(width int) string {
	level := m.cfg.Agent.ThinkingLevel()
	meta := m.cfg.Model
	if level != "" {
		meta += " · think " + level
	}
	left := []string{
		m.theme.Text.Render("终端编码智能体"),
		"",
		m.theme.Muted.Render(meta),
		m.theme.Dim.Render(m.displayPath(max(16, width-8))),
	}
	right := []string{m.theme.Bold.Render("Commands")}
	for _, item := range [][2]string{
		{"/help", "命令"},
		{"/skills", "技能"},
		{"/model", "模型"},
		{"/reload", "重载"},
		{"/quit", "退出"},
	} {
		right = append(right, m.theme.Accent.Render(item[0])+" "+m.theme.Dim.Render(item[1]))
	}

	inner := width - 4
	var lines []string
	if inner >= 64 {
		rightWidth := 0
		for _, line := range right {
			rightWidth = max(rightWidth, lipgloss.Width(line))
		}
		leftWidth := inner - rightWidth - 3
		rows := max(len(left), len(right))
		for i := 0; i < rows; i++ {
			l, r := "", ""
			if i < len(left) {
				l = left[i]
			}
			if i < len(right) {
				r = right[i]
			}
			lines = append(lines, padWidth(l, leftWidth)+"   "+r)
		}
	} else {
		lines = append(lines, left...)
		lines = append(lines, "")
		lines = append(lines, right...)
	}

	servers := m.cfg.MCP.Servers()
	if len(m.cfg.Agents) > 0 || len(m.cfg.Skills) > 0 || len(servers) > 0 {
		lines = append(lines, "")
	}
	if len(m.cfg.Agents) > 0 {
		lines = append(lines, m.theme.Accent.Render("[AGENTS.md]"))
		const maxAgentPaths = 4
		shown := min(len(m.cfg.Agents), maxAgentPaths)
		for _, instruction := range m.cfg.Agents[:shown] {
			path := m.displayHomePath(instruction.Path)
			if instruction.Truncated {
				path += " (truncated)"
			}
			lines = append(lines, m.theme.Dim.Render(truncateDisplay("  "+path, max(8, inner))))
		}
		if rest := len(m.cfg.Agents) - shown; rest > 0 {
			lines = append(lines, m.theme.Dim.Render(fmt.Sprintf("  +%d more", rest)))
		}
	}
	if len(m.cfg.Skills) > 0 {
		lines = append(lines, m.theme.Accent.Render("[Skills]"))
		for _, skill := range m.cfg.Skills {
			lines = append(lines, m.theme.Dim.Render(truncateDisplay("  "+skill.Name, max(8, inner))))
		}
	}
	if len(servers) > 0 {
		lines = append(lines, m.theme.Accent.Render("[MCP]"))
		for _, server := range servers {
			marker := m.theme.Green.Render("✓")
			switch {
			case !server.Enabled:
				marker = m.theme.Dim.Render("○")
			case server.State == "failed":
				marker = m.theme.Red.Render("✗")
			}
			text := server.Name
			if server.State != "" {
				text += "  " + server.State
			}
			lines = append(lines, marker+" "+m.theme.Dim.Render(truncateDisplay(text, max(8, inner-2))))
		}
	}

	return strings.Join(panel("cappi "+m.cfg.Version, "", lines, width, m.theme.Border), "\n")
}

func (m *Model) displayFullPath(maxWidth int) string {
	path := m.cfg.Cwd
	if lipgloss.Width(path) <= maxWidth {
		return path
	}
	parts := strings.Split(path, "/")
	if len(parts) > 3 {
		path = strings.Join(parts[:2], "/") + "/…/" + strings.Join(parts[len(parts)-2:], "/")
	}
	return path
}

// displayHomePath 把用户主目录缩写为 ~，其余路径原样返回。
func (m *Model) displayHomePath(path string) string {
	userHome := m.cfg.UserHome
	if userHome == "" {
		userHome = m.cfg.Home
	}
	if userHome == "" {
		return path
	}
	if path == userHome {
		return "~"
	}
	if strings.HasPrefix(path, userHome+string(filepath.Separator)) {
		return "~" + strings.TrimPrefix(path, userHome)
	}
	return path
}

func (m *Model) displayPath(maxWidth int) string {
	path := m.cfg.Cwd
	userHome := m.cfg.UserHome
	if userHome == "" {
		userHome = m.cfg.Home
	}
	if userHome != "" && strings.HasPrefix(path, userHome) {
		path = "~" + strings.TrimPrefix(path, userHome)
	}
	if lipgloss.Width(path) <= maxWidth {
		return path
	}
	parts := strings.Split(path, "/")
	if len(parts) > 3 {
		path = strings.Join(parts[:2], "/") + "/…/" + strings.Join(parts[len(parts)-2:], "/")
	}
	return path
}

func toolSummary(call ai.ToolCall) string {
	var args struct {
		Path    string `json:"path"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return ""
	}
	if args.Path != "" {
		return args.Path
	}
	if args.Command != "" {
		return truncate(strings.Join(strings.Fields(args.Command), " "), 72)
	}
	return ""
}

// toolCallStats 从调用参数里提取行数统计，比如 edit 的 +N -M、write 的行数。
func toolCallStats(call ai.ToolCall) string {
	switch call.Name {
	case "edit":
		var args struct {
			Edits []struct {
				OldText string `json:"oldText"`
				NewText string `json:"newText"`
			} `json:"edits"`
		}
		if json.Unmarshal(call.Arguments, &args) == nil && len(args.Edits) > 0 {
			added, removed := 0, 0
			for _, edit := range args.Edits {
				added += countLines(edit.NewText)
				removed += countLines(edit.OldText)
			}
			return fmt.Sprintf("+%d -%d", added, removed)
		}
	case "write":
		var args struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(call.Arguments, &args) == nil {
			return pluralLines(countLines(args.Content))
		}
	}
	return ""
}

func countLines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(text, "\n"), "\n") + 1
}

func pluralLines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", n)
}

func toolDetailText(name string, details map[string]any) string {
	if details == nil {
		return ""
	}
	if image, ok := details["image"].(string); ok {
		return "[image " + image + "]"
	}
	if name == "bash" {
		if noOutput, ok := details["noOutput"].(bool); ok && noOutput {
			return "no output"
		}
	}
	if name == "edit" {
		added, _ := details["added"].(int)
		removed, _ := details["removed"].(int)
		if added > 0 || removed > 0 {
			return fmt.Sprintf("+%d -%d", added, removed)
		}
	}
	truncated, _ := details["truncated"].(string)
	lines, hasLines := details["lines"].(int)
	if hasLines {
		var summary string
		if total, ok := details["totalLines"].(int); ok && total > lines {
			summary = fmt.Sprintf("%d/%d lines", lines, total)
		} else {
			switch {
			case name == "read" && lines == 0:
				summary = "empty"
			case name == "bash" && lines == 0:
				summary = "no output"
			default:
				summary = pluralLines(lines)
			}
		}
		if truncated != "" {
			summary += " · truncated by " + truncated
		}
		return summary
	}
	if truncated != "" {
		return "truncated by " + truncated
	}
	if replacements, ok := details["replacements"].(int); ok {
		return fmt.Sprintf("%d replacements", replacements)
	}
	return ""
}

func resultText(result tools.Result) string {
	var b strings.Builder
	for _, part := range result.Content {
		if part.Type == ai.BlockText {
			b.WriteString(part.Text)
		}
	}
	return b.String()
}

// formatElapsed 把运行中的耗时取整到秒，供 Running 状态动态展示。
func formatElapsed(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func formatDuration(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}
