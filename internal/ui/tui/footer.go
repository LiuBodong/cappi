package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/LiuBodong/cappi/internal/ai"
)

func (m *Model) footerView() (string, string) {
	width := m.width
	if width <= 0 {
		return "", ""
	}
	return m.footerRow1(width), m.footerRow2(width)
}

func (m *Model) footerRow1(width int) string {
	seg := m.ui.FooterSegments
	host := ""
	if seg.Hostname {
		host = m.hostnameSegment()
	}
	gitFull, gitShort := "", ""
	if seg.GitBranch || seg.GitStatus || seg.GitCommit {
		gitFull = gitLabel(m.theme, m.glyphs, m.gitSegment(false))
		gitShort = gitLabel(m.theme, m.glyphs, m.gitSegment(true))
	}
	contextFull, contextShort := "", ""
	if seg.Context {
		contextFull = m.contextSegment(false)
		contextShort = m.contextSegment(true)
	}

	attempts := []rowAttempt{
		{joinSegments(host, m.primarySegment(false), gitFull), contextFull},
		{joinSegments(host, m.primarySegment(true), gitFull), contextShort},
		{joinSegments(host, m.primarySegment(true), gitShort), contextFull},
		{joinSegments(m.primarySegment(true), gitShort), contextShort},
		{joinSegments(m.primarySegment(true)), contextShort},
		{joinSegments(m.primarySegment(true)), ""},
	}
	return fitRow(width, attempts)
}

func (m *Model) footerRow2(width int) string {
	seg := m.ui.FooterSegments
	tokensFull, tokensShort, tokensMini := m.tokenSegments()

	session := ""
	if seg.SessionName {
		if label := m.cfg.Agent.SessionLabel(); label != "" && label != "none" {
			session = m.theme.Accent.Render(m.glyphs.Session + " " + label)
		}
	}
	runtime := ""
	if seg.Runtime && m.project.Runtime != "" {
		runtime = m.theme.Dim.Render(m.runtimeLabel())
	}
	model := ""
	if m.cfg.Model != "" && m.cfg.Model != "none" {
		model = m.theme.Muted.Render(m.glyphs.Model + " " + m.modelLabel())
	}
	think := ""
	if level := m.cfg.Agent.ThinkingLevel(); level != "" {
		think = m.theme.Dim.Render(m.glyphs.Thinking + " " + level)
	}
	cost := ""
	costShort := ""
	if seg.Cost {
		cost, costShort = m.costSegments()
	}

	fullRight := joinSegments(tokensFull, cost)
	shortRight := joinSegments(tokensShort, cost)
	miniRight := joinSegments(tokensMini, costShort)
	if !seg.Tokens {
		fullRight, shortRight, miniRight = cost, cost, costShort
	}

	attempts := []rowAttempt{
		{joinSegments(session, runtime, model, think), fullRight},
		{joinSegments(runtime, model, think), fullRight},
		{joinSegments(model, think), fullRight},
		{joinSegments(model, think), shortRight},
		{joinSegments(model), shortRight},
		{joinSegments(model), miniRight},
		{joinSegments(model), ""},
	}
	return fitRow(width, attempts)
}

func (m *Model) modelLabel() string {
	if m.cfg.Provider == "" || m.cfg.Provider == "config" {
		return m.cfg.Model
	}
	provider := m.cfg.Provider
	if m.ui.FooterSegments.CapitalizeProviderName {
		if runes := []rune(provider); len(runes) > 0 {
			provider = strings.ToUpper(string(runes[0])) + string(runes[1:])
		}
	}
	return provider + "/" + m.cfg.Model
}

func (m *Model) hostnameSegment() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return ""
	}
	if index := strings.IndexByte(host, '.'); index >= 0 {
		host = host[:index]
	}
	return m.theme.Dim.Render(m.glyphs.Host + " " + host)
}

func (m *Model) runtimeLabel() string {
	name := m.project.RuntimeName
	if name == "" {
		return m.project.Runtime
	}
	symbol := runtimeSymbol(name, m.ui.Icons.Mode)
	if resolveIconMode(m.ui.Icons.Mode) == "nerd" {
		space := " "
		if m.ui.FooterSegments.NerdIconSpacing {
			space = "  "
		}
		return symbol + space + m.project.Runtime
	}
	return m.project.Runtime
}

func (m *Model) primarySegment(compact bool) string {
	if m.running {
		label := m.phase
		if label == "" {
			label = "working"
		}
		out := m.theme.Accent.Render(m.glyphs.Working) + " " + m.spinner.View() + " " + m.theme.Muted.Render(label)
		if elapsed := time.Since(m.runStart); elapsed >= time.Second {
			out += m.theme.Dim.Render(" " + formatDuration(elapsed))
		}
		if queue := m.queueSegment(); queue != "" {
			out += m.theme.Yellow.Render(" · " + queue)
		}
		if m.ui.FooterSegments.LiveTPS {
			if tps := m.liveTPS(); tps >= 1 {
				out += m.theme.Dim.Render(fmt.Sprintf(" · ~%.0f tok/s", tps))
			}
		}
		return out
	}
	if m.status == "done" && m.runDur > 0 {
		return m.theme.Green.Render(m.glyphs.Done+" done") + m.theme.Dim.Render(" "+formatDuration(m.runDur))
	}
	if m.status != "" {
		return m.spinner.View() + " " + m.theme.Muted.Render(m.status)
	}
	label := ""
	if m.ui.FooterSegments.Cwd {
		label = m.cwdLabel(compact)
	}
	if queue := m.queueSegment(); queue != "" {
		if label != "" {
			label += m.theme.Dim.Render(" · ")
		}
		label += m.theme.Yellow.Render(queue)
	}
	return label
}

func (m *Model) queueSegment() string {
	var parts []string
	if m.queue.Steering > 0 {
		parts = append(parts, fmt.Sprintf("steer %d", m.queue.Steering))
	}
	if m.queue.FollowUp > 0 {
		parts = append(parts, fmt.Sprintf("follow-up %d", m.queue.FollowUp))
	}
	return strings.Join(parts, " · ")
}

func (m *Model) cwdLabel(compact bool) string {
	path := m.cfg.Cwd
	switch m.ui.FooterCwdFormat {
	case "basename":
		if base := filepath.Base(path); base != "" && base != "." && base != string(filepath.Separator) {
			path = base
		}
	case "full":
		path = m.displayFullPath(max(16, m.width/2))
	default:
		if compact {
			userHome := m.cfg.UserHome
			if userHome == "" {
				userHome = m.cfg.Home
			}
			if userHome != "" && strings.HasPrefix(path, userHome) {
				path = "~" + strings.TrimPrefix(path, userHome)
			}
			if base := filepath.Base(path); base != "" && base != "." && base != string(filepath.Separator) {
				path = base
			}
		} else {
			path = m.displayPath(max(16, m.width/2))
		}
	}
	return m.theme.Muted.Render(m.glyphs.Cwd + " " + path)
}

func (m *Model) gitSegment(short bool) string {
	git := m.project.Git
	seg := m.ui.FooterSegments
	if git == nil {
		return ""
	}
	name := git.Branch
	if git.Detached || name == "" {
		name = "HEAD"
		if hash := shortHash(git.Head); hash != "" {
			name += " " + hash
		}
	}
	if short {
		if (seg.GitStatus && git.dirty()) || (seg.GitCommit && git.Tag != "") {
			name += "*"
		}
		return name
	}
	parts := []string{name}
	if seg.GitCommit && git.Tag != "" {
		parts = append(parts, git.Tag)
	}
	if seg.GitStatus {
		var counts []string
		if git.Staged > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Staged, git.Staged))
		}
		if git.Modified > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Modified, git.Modified))
		}
		if git.Deleted > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Deleted, git.Deleted))
		}
		if git.Renamed > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Renamed, git.Renamed))
		}
		if git.Untracked > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Untracked, git.Untracked))
		}
		if git.Conflicts > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Conflicted, git.Conflicts))
		}
		if git.Stash > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Stashed, git.Stash))
		}
		if len(counts) > 0 {
			parts = append(parts, strings.Join(counts, " "))
		}
		if git.Ahead > 0 || git.Behind > 0 {
			parts = append(parts, fmt.Sprintf("%s%d%s%d", m.glyphs.Ahead, git.Ahead, m.glyphs.Behind, git.Behind))
		}
	}
	return strings.Join(parts, " ")
}

func shortHash(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

func (m *Model) contextSegment(short bool) string {
	used := m.cfg.Agent.ContextTokens()
	window := m.cfg.ContextWindow
	if window <= 0 {
		if used <= 0 {
			return ""
		}
		return m.theme.Dim.Render(m.glyphs.Context + " " + formatTokens(used))
	}
	pct := float64(used) / float64(window)
	if pct > 1 {
		pct = 1
	}
	style := contextBarStyle(m.theme, pct)
	percent := contextPercentText(used, pct)
	if short {
		return style.Render(percent)
	}
	if !m.ui.FooterSegments.ContextBar {
		return m.theme.Dim.Render(m.glyphs.Context+" ") + style.Render(percent) +
			m.theme.Dim.Render(fmt.Sprintf(" · %s/%s", formatTokens(used), formatTokens(window)))
	}
	const barWidth = 8
	filled, empty := contextBar(int(pct*barWidth+0.5), barWidth)
	// 轨道用同色但更淡的样式，这样整条 bar 的色相都会随占用变化，
	// 未填满时也能看出当前处在 accent / 黄 / 红哪个区间。
	track := style.Faint(true)
	return style.Render(filled) + track.Render(empty) + " " +
		style.Render(percent) +
		m.theme.Dim.Render(fmt.Sprintf(" · %s/%s", formatTokens(used), formatTokens(window)))
}

// contextBar 把进度拆成实心填充和浅色轨道；▰/▱ 在不少字体里只有细轮廓，
// 换成 █/░ 后填充和剩余部分在视觉上才分得开。
func contextBar(filled, width int) (string, string) {
	filled = max(0, min(filled, width))
	return strings.Repeat("█", filled), strings.Repeat("░", width-filled)
}

// contextPercentText 避免把很小的占用四舍五入成 0%：
// 有 token 但不足 1% 时显示 <1%，10% 以下保留一位小数。
func contextPercentText(used int, pct float64) string {
	value := pct * 100
	switch {
	case used <= 0:
		return "0%"
	case value < 0.1:
		return "<0.1%"
	case value < 1:
		return fmt.Sprintf("%.1f%%", value)
	default:
		return fmt.Sprintf("%.0f%%", value)
	}
}

// contextBarStyle 按上下文占用做连续渐变：0% 绿 → 70% 黄 → 90% 红。
func contextBarStyle(theme Theme, pct float64) lipgloss.Style {
	switch {
	case pct <= 0:
		return theme.Green
	case pct < 0.7:
		return mixStyle(theme.Green, theme.Yellow, pct/0.7)
	case pct < 0.9:
		return mixStyle(theme.Yellow, theme.Red, (pct-0.7)/0.2)
	default:
		return theme.Red
	}
}

// mixStyle 在两个纯前景色样式之间按 t 线性插值。
func mixStyle(from, to lipgloss.Style, t float64) lipgloss.Style {
	fr, fg, fb := styleRGB(from)
	tr, tg, tb := styleRGB(to)
	mix := func(a, b float64) int {
		v := a + (b-a)*t
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return int(v + 0.5)
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", mix(fr, tr), mix(fg, tg), mix(fb, tb))))
}

func styleRGB(style lipgloss.Style) (float64, float64, float64) {
	c := style.GetForeground()
	if c == nil {
		return 255, 255, 255
	}
	r, g, b, _ := c.RGBA()
	return float64(r) / 257, float64(g) / 257, float64(b) / 257
}

func (m *Model) tokenSegments() (full, short, mini string) {
	usage := m.cfg.Agent.Usage()
	if usage.Input == 0 && usage.Output == 0 {
		return "", "", ""
	}
	in := formatTokens(usage.Input)
	out := formatTokens(usage.Output)
	short = m.theme.Dim.Render(fmt.Sprintf("%s%s %s%s", m.glyphs.Input, in, m.glyphs.Output, out))
	full = short
	if usage.CacheRead > 0 && usage.Input > 0 {
		uncached := usage.Input - usage.CacheRead
		if uncached < 0 {
			uncached = 0
		}
		rate := float64(usage.CacheRead) / float64(usage.Input) * 100
		hitStyle := m.theme.Green
		switch {
		case rate < 30:
			hitStyle = m.theme.Red
		case rate < 70:
			hitStyle = m.theme.Yellow
		}
		full = m.theme.Dim.Render(fmt.Sprintf("%s%s (%s %.0f%% · U %s R %s) %s%s",
			m.glyphs.Input, in, hitStyle.Render(m.glyphs.CacheHit), rate,
			formatTokens(uncached), formatTokens(usage.CacheRead), m.glyphs.Output, out))
	}
	mini = m.theme.Dim.Render(m.glyphs.Input + in)
	return full, short, mini
}

func (m *Model) costSegments() (full, short string) {
	usage := m.cfg.Agent.Usage()
	cost := m.costValue(usage)
	if cost <= 0 {
		return "", ""
	}
	formatted := formatCost(cost)
	return m.theme.Dim.Render(m.glyphs.Cost + " " + formatted), m.theme.Dim.Render(formatted)
}

func (m *Model) costValue(usage ai.Usage) float64 {
	price := m.cfg.Cost
	if price.Input == 0 && price.Output == 0 && price.CacheRead == 0 {
		return 0
	}
	uncached := usage.Input - usage.CacheRead
	if uncached < 0 {
		uncached = 0
	}
	return float64(uncached)/1e6*price.Input +
		float64(usage.CacheRead)/1e6*price.CacheRead +
		float64(usage.Output)/1e6*price.Output
}

func formatCost(value float64) string {
	if value < 0.01 {
		return "<$0.01"
	}
	if value < 1 {
		return fmt.Sprintf("$%.2f", value)
	}
	return fmt.Sprintf("$%.2f", value)
}

func joinSegments(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "  ")
}

func gitLabel(theme Theme, glyphs IconGlyphs, git string) string {
	if git == "" {
		return ""
	}
	return theme.Dim.Render(glyphs.Git + " " + git)
}

func fitRow(width int, attempts []rowAttempt) string {
	for _, attempt := range attempts {
		leftWidth := lipgloss.Width(attempt.left)
		rightWidth := lipgloss.Width(attempt.right)
		if leftWidth == 0 && rightWidth == 0 {
			continue
		}
		if leftWidth+rightWidth+2 <= width {
			return joinRow(width, attempt.left, attempt.right)
		}
	}
	last := attempts[len(attempts)-1]
	left := last.left
	if lipgloss.Width(left) > width {
		left = lipgloss.NewStyle().MaxWidth(width).Render(left)
	}
	return joinRow(width, left, "")
}

func joinRow(width int, left, right string) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func formatTokens(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 10000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	case n < 1000000:
		return fmt.Sprintf("%.0fk", float64(n)/1000)
	case n < 10000000:
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	default:
		return fmt.Sprintf("%.0fM", float64(n)/1000000)
	}
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
