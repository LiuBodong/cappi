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
	text = strings.TrimSpace(text)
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
	if len(m.toasts) == 0 || m.width <= 0 {
		return content
	}
	lines := strings.Split(content, "\n")
	start := 0
	width := m.width
	boxWidth := width / 2
	if boxWidth > 46 {
		boxWidth = 46
	}
	if boxWidth < 18 {
		if width < 18 {
			return content
		}
		boxWidth = 18
	}
	leftWidth := width - boxWidth
	if leftWidth < 0 {
		return content
	}

	visible := m.toasts
	if len(visible) > 3 {
		visible = visible[len(visible)-3:]
	}
	for i := len(visible) - 1; i >= 0; i-- {
		row := start + (len(visible) - 1 - i)
		if row >= len(lines) {
			break
		}
		box := m.toastBox(visible[i], boxWidth)
		left := ansi.Cut(lines[row], 0, leftWidth)
		if pad := leftWidth - lipgloss.Width(left); pad > 0 {
			left += strings.Repeat(" ", pad)
		}
		lines[row] = left + box
	}
	return strings.Join(lines, "\n")
}

func (m *Model) toastBox(item toast, width int) string {
	style := m.theme.ToolPendingBg.Inherit(m.theme.Text)
	icon := m.glyphs.Info
	iconStyle := m.theme.Accent
	switch item.kind {
	case toastWarn:
		icon = m.glyphs.Stall
		iconStyle = m.theme.Yellow
	case toastSuccess:
		style = m.theme.ToolSuccessBg.Inherit(m.theme.Text)
		icon = m.glyphs.Done
		iconStyle = m.theme.Green
	case toastError:
		style = m.theme.ToolErrorBg.Inherit(m.theme.Text)
		icon = m.glyphs.Deleted
		iconStyle = m.theme.Red
	}
	text := truncateDisplay(item.text, max(4, width-6))
	line := iconStyle.Render(icon) + " " + text
	return style.Width(width).Padding(0, 1).Render(line)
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
