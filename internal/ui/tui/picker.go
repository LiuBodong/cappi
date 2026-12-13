package tui

import (
	"strings"

	"charm.land/bubbletea/v2"
)

type pickerItem struct {
	label    string
	desc     string
	keywords string
	value    any
}

type picker struct {
	title    string
	items    []pickerItem
	filtered []pickerItem
	index    int
	query    string
	onPick   func(m *Model, item pickerItem) tea.Cmd
	onDelete func(m *Model, item pickerItem) tea.Cmd
	onKey    func(m *Model, key string) (bool, tea.Cmd)
}

const pickerMax = 10

func newPicker(title string, items []pickerItem, onPick func(*Model, pickerItem) tea.Cmd) *picker {
	p := &picker{title: title, items: items, onPick: onPick}
	p.refilter()
	return p
}

func (p *picker) refilter() {
	if p.query == "" {
		p.filtered = p.items
	} else {
		var out []pickerItem
		for _, item := range p.items {
			if _, ok := fuzzyMatch(p.query, item.label); ok || (item.keywords != "" && func() bool {
				_, ok := fuzzyMatch(p.query, item.keywords)
				return ok
			}()) {
				out = append(out, item)
			}
		}
		p.filtered = out
	}
	if p.index >= len(p.filtered) {
		p.index = len(p.filtered) - 1
	}
	if p.index < 0 {
		p.index = 0
	}
}

func (p *picker) view(m *Model) string {
	var b strings.Builder
	b.WriteString(m.theme.Accent.Bold(true).Render(" " + p.title))
	if p.query != "" {
		b.WriteString(m.theme.Dim.Render("  过滤: " + p.query))
	}
	if len(p.filtered) == 0 {
		b.WriteString("\n")
		b.WriteString(m.theme.Dim.Render("  (无匹配)"))
		return b.String()
	}

	count := len(p.filtered)
	if count > pickerMax {
		count = pickerMax
	}
	start := 0
	if p.index >= count {
		start = p.index - count + 1
	}
	for i := 0; i < count; i++ {
		item := p.filtered[start+i]
		line := " " + item.label
		if item.desc != "" {
			line += "  " + item.desc
		}
		b.WriteString("\n")
		if start+i == p.index {
			b.WriteString(m.theme.SelectedBg.Inherit(m.theme.Text).Width(m.contentWidth()-2).Padding(0, 1).Render(line))
		} else {
			plain := " " + item.label
			if item.desc != "" {
				plain += "  " + m.theme.Dim.Render(item.desc)
			}
			b.WriteString(m.theme.Text.Render(plain))
		}
	}
	return b.String()
}

func (p *picker) handleKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if p.onKey != nil {
		if handled, cmd := p.onKey(m, msg.String()); handled {
			return cmd
		}
	}
	switch msg.String() {
	case "ctrl+d":
		if p.onDelete != nil && len(p.filtered) > 0 {
			return p.onDelete(m, p.filtered[p.index])
		}
		return nil
	case "up", "ctrl+p":
		if p.index > 0 {
			p.index--
		}
		return nil
	case "down", "ctrl+n":
		if p.index < len(p.filtered)-1 {
			p.index++
		}
		return nil
	case "enter":
		if len(p.filtered) == 0 {
			return nil
		}
		item := p.filtered[p.index]
		m.picker = nil
		if p.onPick != nil {
			return p.onPick(m, item)
		}
		return nil
	case "esc", "ctrl+c":
		m.picker = nil
		return nil
	case "backspace":
		if p.query != "" {
			runes := []rune(p.query)
			p.query = string(runes[:len(runes)-1])
			p.refilter()
		}
		return nil
	}
	if text := msg.Key().Text; text != "" {
		p.query += text
		p.refilter()
	}
	return nil
}
