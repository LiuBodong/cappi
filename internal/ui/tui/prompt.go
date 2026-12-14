package tui

import (
	"strings"

	"charm.land/bubbletea/v2"
)

type promptState struct {
	title    string
	value    string
	onSubmit func(string) tea.Cmd
}

func (m *Model) openPrompt(title, value string, onSubmit func(string) tea.Cmd) {
	m.prompt = &promptState{title: title, value: value, onSubmit: onSubmit}
	m.layout()
}

func (m *Model) closePrompt() {
	m.prompt = nil
	m.layout()
}

func (m *Model) promptView() string {
	if m.prompt == nil {
		return ""
	}
	return m.theme.Accent.Render(m.prompt.title+" ") + m.theme.Text.Render(m.prompt.value) +
		m.theme.Dim.Render("  Enter 确认 · Esc 取消")
}

func (m *Model) handlePromptKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.closePrompt()
		return nil
	case "enter":
		value := strings.TrimSpace(m.prompt.value)
		onSubmit := m.prompt.onSubmit
		m.prompt = nil
		m.layout()
		if onSubmit != nil {
			return onSubmit(value)
		}
		return nil
	case "backspace":
		if runes := []rune(m.prompt.value); len(runes) > 0 {
			m.prompt.value = string(runes[:len(runes)-1])
		}
		return nil
	}
	if text := msg.Key().Text; text != "" {
		m.prompt.value += text
	}
	return nil
}
