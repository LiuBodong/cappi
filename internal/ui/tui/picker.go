package tui

import (
	"strings"

	"charm.land/bubbletea/v2"
)

type pickerItem struct {
	label    string
	desc     string
	keywords string
	current  bool
	value    any
}

type picker struct {
	title    string
	hint     string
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

// selectionPrefix 统一选择项的行首：选中时是箭头，未选中用等宽空格保持对齐。
func selectionPrefix(selected bool) string {
	if selected {
		return " -> "
	}
	return "    "
}

// pickerLine 渲染一行：选中项带箭头，当前生效项用对勾标记。
// styled 为 false 时返回纯文本，供选中行整体套背景色。
func (m *Model) pickerLine(item pickerItem, selected, styled bool) string {
	marker := ""
	if item.current {
		marker = m.glyphs.Done + " "
		if styled {
			marker = m.theme.Green.Render(m.glyphs.Done) + " "
		}
	}
	line := selectionPrefix(selected) + marker + item.label
	if item.desc != "" {
		if styled {
			line += "  " + m.theme.Dim.Render(item.desc)
		} else {
			line += "  " + item.desc
		}
	}
	return line
}

// selectCurrent 把光标放在当前生效项上，打开面板时不用先找自己。
func (p *picker) selectCurrent() {
	for i, item := range p.filtered {
		if item.current {
			p.index = i
			return
		}
	}
}

func (p *picker) view(m *Model) string {
	var b strings.Builder
	b.WriteString(m.theme.Accent.Bold(true).Render(" " + p.title))
	if p.hint != "" && m.contentWidth() >= 32 {
		b.WriteString(m.theme.Dim.Render("  " + p.hint))
	}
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
		b.WriteString("\n")
		if start+i == p.index {
			line := m.pickerLine(item, true, false)
			b.WriteString(m.theme.SelectedBg.Inherit(m.theme.Text).Width(m.contentWidth()).Render(line))
		} else {
			b.WriteString(m.pickerLine(item, false, true))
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
