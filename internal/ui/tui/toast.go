package tui

import (
	"strings"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

type toastKind int

const (
	toastInfo toastKind = iota
	toastWarn
	toastSuccess
	toastError
)

type toast struct {
	text  string
	kind  toastKind
	until time.Time
}

type toastTickMsg struct{}

func toastTick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return toastTickMsg{} })
}

func (m *Model) addToast(text string, kind toastKind) {
	text = strings.Join(strings.Fields(ansi.Strip(text)), " ")
	if text == "" {
		return
	}
	ttl := 3 * time.Second
	switch kind {
	case toastWarn:
		ttl = 5 * time.Second
	case toastError:
		ttl = 6 * time.Second
	}
	until := time.Now().Add(ttl)
	if len(m.toasts) > 0 {
		last := &m.toasts[len(m.toasts)-1]
		if last.text == text {
			last.until = until
			last.kind = kind
			return
		}
	}
	m.toasts = append(m.toasts, toast{text: text, kind: kind, until: until})
	if len(m.toasts) > 4 {
		m.toasts = m.toasts[len(m.toasts)-4:]
	}
}

func (m *Model) addWarn(text string) { m.addToast(text, toastWarn) }

func (m *Model) addSuccess(text string) { m.addToast(text, toastSuccess) }

func (m *Model) pruneToasts() {
	if len(m.toasts) == 0 {
		return
	}
	now := time.Now()
	kept := m.toasts[:0]
	for _, item := range m.toasts {
		if item.until.After(now) {
			kept = append(kept, item)
		}
	}
	m.toasts = kept
}

// overlayToasts 在视口右上角叠加临时通知。
func (m *Model) overlayToasts(content string) string {
	visible := m.toasts
	if time.Now().Before(m.quitConfirmUntil) {
		visible = append(visible[:len(visible):len(visible)], toast{text: "再按 Ctrl+C 退出", kind: toastInfo})
	}
	if len(visible) == 0 || m.width < 18 {
		return content
	}
	lines := strings.Split(content, "\n")
	maxWidth := min(46, max(18, m.width/2))

	if len(visible) > 3 {
		visible = visible[len(visible)-3:]
	}
	for i := len(visible) - 1; i >= 0; i-- {
		row := len(visible) - 1 - i
		if row >= len(lines) {
			break
		}
		box := m.toastBox(visible[i], maxWidth)
		leftWidth := m.width - lipgloss.Width(box)
		left := ansi.Cut(lines[row], 0, leftWidth)
		if pad := leftWidth - lipgloss.Width(left); pad > 0 {
			left += strings.Repeat(" ", pad)
		}
		lines[row] = left + box
	}
	return strings.Join(lines, "\n")
}

func (m *Model) toastBox(item toast, maxWidth int) string {
	bg := m.theme.ToolPendingBg
	icon := m.glyphs.Info
	iconStyle := m.theme.Accent
	switch item.kind {
	case toastWarn:
		icon = m.glyphs.Stall
		iconStyle = m.theme.Yellow
	case toastSuccess:
		icon = m.glyphs.Done
		iconStyle = m.theme.Green
	case toastError:
		icon = m.glyphs.Deleted
		iconStyle = m.theme.Red
	}
	text := ansi.Truncate(item.text, maxWidth-lipgloss.Width(icon)-3, "…")
	// 两段分别带底色，图标末尾的 ANSI reset 不会切断正文背景。
	return iconStyle.Inherit(bg).Render(" "+icon) + m.theme.Text.Inherit(bg).Render(" "+text+" ")
}

// truncateDisplay 按终端显示宽度截断，避免 CJK 文本把通知撑出屏幕。
func truncateDisplay(text string, maxWidth int) string {
	if maxWidth <= 0 || ansi.StringWidth(text) <= maxWidth {
		return text
	}
	var b strings.Builder
	width := 0
	for _, r := range text {
		w := runewidth.RuneWidth(r)
		if width+w > maxWidth-1 {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		width += w
	}
	return b.String()
}
