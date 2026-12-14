package tui

import (
	"bytes"
	"strings"

	"charm.land/glamour/v2"
	glamouransi "charm.land/glamour/v2/ansi"
	glamourstyles "charm.land/glamour/v2/styles"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/doug/termtex"
)

// codeCopy 记录代码块 [Copy] 标签在渲染文本里的位置。
type codeCopy struct {
	line  int
	col   int
	width int
	text  string
}

type markdownRender struct {
	text   string
	copies []codeCopy
}

const (
	copyLabel         = "[Copy]"
	minCodeFrameWidth = 8
	codePadX          = 2
	fenceBacktick     = 96
	fenceTilde        = 126
	// proseTilde 是正文波浪线的临时占位符。GFM 把成对的 ~（goldmark 连单个
	// ~ 也接受）当作删除线定界符，聊天正文里 "3~5"、"约 14.7~13.2" 这类写法
	// 会被整段划上线。渲染前把 ~ 换成私用区字符、渲染后换回来，既保留原字符
	// 又不会触发删除线；行内代码也走同一段文本，换回后仍是 ~。
	proseTilde = "\ue000"
)

// renderMarkdown 把助手回复渲染成终端文本，公式按默认设置排版。
func renderMarkdown(text string, width int, dark, withCopy bool) markdownRender {
	return renderMarkdownWith(text, width, dark, withCopy, true)
}

// renderMarkdownWith 是 renderMarkdown 的完整版本：围栏代码块用圆角框包住，
// 定稿时在上边框放一个可点击的 [Copy] 标签（withCopy=false 时不放）；
// latex=false 时公式保持源码，不做任何替换。
func renderMarkdownWith(text string, width int, dark, withCopy, latex bool) markdownRender {
	if strings.TrimSpace(text) == "" {
		return markdownRender{}
	}
	if width < 20 {
		width = 20
	}
	theme := themeFor(dark)
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(markdownStyles(dark)),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return markdownRender{text: text}
	}

	var out []string
	var copies []codeCopy
	appendSegment := func(lines []string) {
		// glamour 有时会在段落前留空行；统一由这里只放一个分隔空行。
		for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
			lines = lines[1:]
		}
		if len(lines) == 0 {
			return
		}
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, lines...)
	}
	for _, segment := range splitFencedCode(text) {
		if segment.code {
			lines, target := renderCodeBox(theme, dark, segment.text, segment.lang, width, withCopy)
			if len(lines) == 0 {
				continue
			}
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			start := len(out)
			out = append(out, lines...)
			if target != nil {
				target.line += start
				copies = append(copies, *target)
			}
			continue
		}
		parts := []mdSegment{{text: segment.text}}
		if latex {
			parts = splitDisplayMath(segment.text)
		}
		for _, part := range parts {
			if part.math {
				appendSegment(renderMathBlock(theme, part.text, width))
				continue
			}
			prose := part.text
			if latex {
				// 行内 $...$ 交给 termtex 压成单行 Unicode；过长的公式由
				// termtex 在关系符处折行，不会撑破正文宽度。
				prose = termtex.Expand(prose, termtex.Style{Width: max(20, width-4)})
			}
			rendered, err := renderer.Render(strings.ReplaceAll(prose, "~", proseTilde))
			if err != nil {
				rendered = part.text
			}
			rendered = strings.ReplaceAll(rendered, proseTilde, "~")
			rendered = strings.Trim(rendered, "\n")
			if strings.TrimSpace(rendered) == "" {
				continue
			}
			appendSegment(strings.Split(rendered, "\n"))
		}
	}
	return markdownRender{text: strings.Join(out, "\n"), copies: copies}
}

// renderMathBlock 把 $$...$$ 排成独立的公式块：用正文色、缩进两格，不套
// 代码框、不参与 Markdown 换行。解析失败时退回原始源码，保证内容不丢。
func renderMathBlock(theme Theme, expr string, width int) []string {
	out, err := termtex.Render(expr, termtex.Style{Width: max(20, width-4)})
	if err != nil {
		out = "$$" + expr + "$$"
	}
	lines := strings.Split(strings.Trim(out, "\n"), "\n")
	rendered := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, " ")
		if line == "" {
			rendered = append(rendered, "")
			continue
		}
		rendered = append(rendered, "  "+theme.Text.Render(line))
	}
	return rendered
}

// splitDisplayMath 把正文按 $$...$$ 切成普通段落和公式段；行内代码里的
// 美元符号和转义的 \$ 不算定界符。没有闭合的 $$ 按普通文字处理。
func splitDisplayMath(text string) []mdSegment {
	var segments []mdSegment
	var prose strings.Builder
	flush := func() {
		if prose.Len() == 0 {
			return
		}
		segments = append(segments, mdSegment{text: prose.String()})
		prose.Reset()
	}
	for i := 0; i < len(text); {
		if text[i] == '\x60' {
			if end := codeSpanEnd(text, i); end > i {
				prose.WriteString(text[i:end])
				i = end
				continue
			}
		}
		if text[i] == '$' && strings.HasPrefix(text[i:], "$$") && !escapedAt(text, i) {
			if end := strings.Index(text[i+2:], "$$"); end >= 0 {
				end += i + 2
				if expr := strings.TrimSpace(text[i+2 : end]); expr != "" {
					flush()
					segments = append(segments, mdSegment{text: expr, math: true})
					i = end + 2
					continue
				}
			}
		}
		prose.WriteByte(text[i])
		i++
	}
	flush()
	return segments
}

// codeSpanEnd 返回从 start 开始的行内代码结束后的下标，找不到闭合返回 0。
func codeSpanEnd(text string, start int) int {
	n := 0
	for start+n < len(text) && text[start+n] == '\x60' {
		n++
	}
	closer := strings.Repeat("\x60", n)
	if idx := strings.Index(text[start+n:], closer); idx >= 0 {
		return start + n + idx + len(closer)
	}
	return 0
}

// escapedAt 判断 text[i] 前面的反斜杠是不是奇数个。
func escapedAt(text string, i int) bool {
	n := 0
	for k := i - 1; k >= 0 && text[k] == '\\'; k-- {
		n++
	}
	return n%2 == 1
}

// markdownStyles 基于内置深浅样式，重写标题样式：内置样式会把 "## " /
// "### " 原样打出来，且 H2~H6 没有层级差异。这里去掉前缀，改用主题配色给
// 每一级不同的颜色，前三级加粗、后两级不加粗，层级一眼就能看出来。
func markdownStyles(dark bool) glamouransi.StyleConfig {
	cfg := glamourstyles.DarkStyleConfig
	colors := [5]string{"#c69ae8", "#7db8e8", "#7ed0a8", "#d6df7e", "#6f7482"}
	if !dark {
		cfg = glamourstyles.LightStyleConfig
		colors = [5]string{"#8a4dab", "#2b5fa8", "#1f7a54", "#8a7a12", "#8a8f9c"}
	}
	ptr := func(s string) *string { return &s }
	bold := func(v bool) *bool { return &v }
	headings := []*glamouransi.StyleBlock{&cfg.H2, &cfg.H3, &cfg.H4, &cfg.H5, &cfg.H6}
	for i, h := range headings {
		h.Prefix = ""
		h.Color = ptr(colors[i])
		h.Bold = bold(i < 3)
	}
	return cfg
}

type mdSegment struct {
	text string
	code bool
	math bool
	lang string
}

// splitFencedCode 把 Markdown 按围栏代码块切开；未闭合的围栏按代码处理，
// 这样流式输出时也能边写边套框。
func splitFencedCode(markdown string) []mdSegment {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	var segments []mdSegment
	var prose []string
	flush := func() {
		if len(prose) == 0 {
			return
		}
		text := strings.Join(prose, "\n")
		if strings.TrimSpace(text) != "" {
			segments = append(segments, mdSegment{text: text})
		}
		prose = nil
	}
	for i := 0; i < len(lines); i++ {
		fence, lang, ok := parseFence(lines[i])
		if !ok {
			prose = append(prose, lines[i])
			continue
		}
		flush()
		end := i + 1
		for end < len(lines) && !closesFence(lines[end], fence) {
			end++
		}
		segments = append(segments, mdSegment{
			text: strings.Join(lines[i+1:end], "\n"),
			code: true,
			lang: lang,
		})
		i = end
	}
	flush()
	return segments
}

func parseFence(line string) (string, string, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return "", "", false
	}
	if len(trimmed) < 3 {
		return "", "", false
	}
	ch := trimmed[0]
	if ch != fenceBacktick && ch != fenceTilde {
		return "", "", false
	}
	count := 0
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	if count < 3 {
		return "", "", false
	}
	info := strings.TrimSpace(trimmed[count:])
	lang := info
	if index := strings.IndexAny(lang, " \t"); index >= 0 {
		lang = lang[:index]
	}
	return strings.Repeat(string(ch), count), lang, true
}

func closesFence(line, fence string) bool {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || !strings.HasPrefix(trimmed, fence) {
		return false
	}
	return strings.TrimSpace(trimmed[len(fence):]) == ""
}

// renderCodeBox 画一个 pi-open-tui 风格的代码框：
// ╭─ go ────────── [Copy] ╮
// │ func main() {}       │
// ╰──────────────────────╯
func renderCodeBox(theme Theme, dark bool, code, lang string, width int, withCopy bool) ([]string, *codeCopy) {
	if width < minCodeFrameWidth {
		source := strings.Split(code, "\n")
		lines := make([]string, 0, len(source))
		for _, line := range source {
			lines = append(lines, "  "+line)
		}
		return lines, nil
	}
	// 制表符按 4 列展开后再排版，否则右边框会错位；复制时仍保留原文。
	display := strings.ReplaceAll(code, "\t", "    ")
	rows := wrapCodeLines(display, lang, dark, width-2-2*codePadX)

	showLabel := withCopy && width >= minCodeFrameWidth+len(copyLabel)+2
	suffix := ""
	if showLabel {
		suffix = " " + copyLabel + " "
	}
	name := strings.TrimSpace(lang)
	if name == "" {
		name = "code"
	}
	name = truncateDisplay(name, max(1, width-5-len(suffix)))
	prefix := "╭─ " + name + " "
	prefixWidth := ansi.StringWidth(prefix)
	suffixWidth := ansi.StringWidth(suffix)

	// 和 pi-open-tui 一样让框贴合内容：取最宽代码行，但不小于标题所需的最小宽度。
	widest := 0
	for _, row := range rows {
		if w := ansi.StringWidth(row); w > widest {
			widest = w
		}
	}
	frameWidth := widest + 2 + 2*codePadX
	if minimum := prefixWidth + 3 + suffixWidth + 1; frameWidth < minimum {
		frameWidth = minimum
	}
	if frameWidth > width {
		frameWidth = width
	}
	fill := frameWidth - prefixWidth - suffixWidth - 1
	if fill < 1 {
		showLabel = false
		suffix = ""
		suffixWidth = 0
		fill = frameWidth - prefixWidth - 1
	}
	if fill < 1 {
		source := strings.Split(code, "\n")
		lines := make([]string, 0, len(source))
		for _, line := range source {
			lines = append(lines, "  "+line)
		}
		return lines, nil
	}
	inner := frameWidth - 2 - 2*codePadX
	padLeft := strings.Repeat(" ", codePadX)
	padRight := strings.Repeat(" ", codePadX)

	top := theme.Border.Render("╭─ ") + theme.Dim.Render(name) + theme.Border.Render(" ") +
		theme.Border.Render(strings.Repeat("─", fill))
	if showLabel {
		top += " " + theme.Muted.Render(copyLabel) + " "
	}
	top += theme.Border.Render("╮")

	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, top)
	for _, row := range rows {
		pad := inner - ansi.StringWidth(row)
		if pad < 0 {
			pad = 0
		}
		lines = append(lines, theme.Border.Render("│")+padLeft+row+strings.Repeat(" ", pad)+padRight+theme.Border.Render("│"))
	}
	lines = append(lines, theme.Border.Render("╰"+strings.Repeat("─", frameWidth-2)+"╯"))

	if !showLabel {
		return lines, nil
	}
	col := ansi.StringWidth(prefix) + fill + 1
	return lines, &codeCopy{line: 0, col: col, width: len(copyLabel), text: code}
}

func wrapCodeLines(code, lang string, dark bool, width int) []string {
	if width < 1 {
		width = 1
	}
	var rows []string
	for _, line := range highlightCodeBlock(code, lang, dark) {
		if line == "" {
			rows = append(rows, "")
			continue
		}
		wrapped := ansi.Hardwrap(line, width, true)
		if wrapped == "" {
			rows = append(rows, "")
			continue
		}
		rows = append(rows, strings.Split(wrapped, "\n")...)
	}
	if len(rows) == 0 {
		rows = []string{""}
	}
	return rows
}

func highlightCodeBlock(code, lang string, dark bool) []string {
	lexer := lexers.Get(lang)
	if lexer == nil {
		lexer = lexers.Analyse(code)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	lexer = chroma.Coalesce(lexer)
	style := styles.Get("monokai")
	if !dark {
		style = styles.Get("github")
	}
	if style == nil {
		style = styles.Fallback
	}
	formatter := formatters.Get("terminal16m")
	if formatter == nil {
		formatter = formatters.Fallback
	}
	iterator, err := lexer.Tokenise(nil, code)
	if err != nil {
		return strings.Split(code, "\n")
	}
	var buf bytes.Buffer
	if err := formatter.Format(&buf, style, iterator); err != nil {
		return strings.Split(code, "\n")
	}
	lines := strings.Split(buf.String(), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
