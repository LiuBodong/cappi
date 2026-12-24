package tui

import (
	"fmt"
	"os"
	"strings"

	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/LiuBodong/cappi/internal/session"
)

const sessionPickerMaxVisible = 10

// PickSession 用上下键选择要恢复的会话；返回 nil 表示取消（新建会话）。
// 这是 --resume 启动完整 TUI 之前的前置选择界面，所以不依赖 Model。
func PickSession(infos []session.Info) (*session.Info, error) {
	if len(infos) == 0 {
		return nil, nil
	}
	m := &sessionPicker{infos: infos, theme: themeFor(true)}
	program := tea.NewProgram(m,
		tea.WithInput(os.Stdin),
		tea.WithOutput(os.Stdout),
	)
	final, err := program.Run()
	if err != nil {
		return nil, err
	}
	p, ok := final.(*sessionPicker)
	if !ok || p.canceled || len(p.infos) == 0 {
		return nil, nil
	}
	if p.index < 0 || p.index >= len(p.infos) {
		return nil, nil
	}
	info := p.infos[p.index]
	return &info, nil
}

// sessionPicker 是 --resume 的会话选择界面。
type sessionPicker struct {
	infos    []session.Info
	theme    Theme
	width    int
	height   int
	index    int
	canceled bool
}

func (m *sessionPicker) Init() tea.Cmd {
	return func() tea.Msg { return tea.RequestBackgroundColor() }
}

func (m *sessionPicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		m.theme = themeFor(msg.IsDark())
	case tea.KeyPressMsg:
		switch msg.String() {
		case "up", "ctrl+p", "k":
			if m.index > 0 {
				m.index--
			}
		case "down", "ctrl+n", "j":
			if m.index < len(m.infos)-1 {
				m.index++
			}
		case "home", "g":
			m.index = 0
		case "end", "G":
			if len(m.infos) > 0 {
				m.index = len(m.infos) - 1
			}
		case "pgup", "ctrl+b":
			m.index -= sessionPickerMaxVisible
			if m.index < 0 {
				m.index = 0
			}
		case "pgdown", "ctrl+f":
			m.index += sessionPickerMaxVisible
			if m.index >= len(m.infos) {
				m.index = len(m.infos) - 1
			}
			if m.index < 0 {
				m.index = 0
			}
		case "enter":
			return m, tea.Quit
		case "esc", "ctrl+c", "q":
			m.canceled = true
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *sessionPicker) View() tea.View {
	var view tea.View
	view.AltScreen = true
	view.WindowTitle = "cappi"

	width := m.width
	if width <= 0 {
		width = 80
	}
	visible := sessionPickerVisible(len(m.infos), m.height)
	start := 0
	if m.index >= visible {
		start = m.index - visible + 1
	}

	var b strings.Builder
	b.WriteString(m.theme.Accent.Bold(true).Render(" 恢复会话"))
	if width >= 40 {
		b.WriteString(m.theme.Dim.Render("  ↑↓ 选择 · Enter 恢复 · Esc 新建"))
	}
	b.WriteString("\n\n")
	for i := 0; i < visible && start+i < len(m.infos); i++ {
		if i > 0 {
			b.WriteString("\n")
		}
		item := m.infos[start+i]
		label := item.Name
		if label == "" {
			label = item.ID
		}
		desc := fmt.Sprintf("%d messages · %s", item.Messages, item.Modified.Local().Format("01-02 15:04"))
		if item.Name != "" {
			desc = item.ID + " · " + desc
		}
		selected := start+i == m.index
		line := selectionPrefix(selected) + label + "  " + desc
		if selected {
			line = ansi.Truncate(line, width-2, "…")
			b.WriteString(m.theme.SelectedBg.Inherit(m.theme.Text).Width(width).Render(line))
		} else {
			prefix := selectionPrefix(false) + label
			room := width - ansi.StringWidth(prefix) - 2
			if room < 0 {
				room = 0
			}
			b.WriteString(m.theme.Text.Render(prefix) + "  " + m.theme.Dim.Render(ansi.Truncate(desc, room, "…")))
		}
	}
	if len(m.infos) > visible {
		b.WriteString("\n")
		b.WriteString(m.theme.Dim.Render(fmt.Sprintf("  %d/%d", m.index+1, len(m.infos))))
	}
	view.SetContent(b.String())
	return view
}

func sessionPickerVisible(total, height int) int {
	visible := total
	if visible > sessionPickerMaxVisible {
		visible = sessionPickerMaxVisible
	}
	if height > 0 {
		if avail := height - 4; avail < visible {
			visible = avail
		}
	}
	if visible < 1 {
		visible = 1
	}
	return visible
}
