package tui

import (
	"sort"
	"strings"

	"charm.land/bubbletea/v2"
)

type command struct {
	name  string
	usage string
	desc  string
	run   func(m *Model, args string) tea.Cmd
}

type paletteItem struct {
	value string
	label string
	desc  string
	arg   bool
}

const paletteMax = 8

// fuzzyMatch 是子序列匹配：pattern 的字符按顺序出现在 target 中即命中。
// 匹配越靠前、间隔越少，分数越高。
func fuzzyMatch(pattern, target string) (int, bool) {
	p := strings.ToLower(pattern)
	t := strings.ToLower(target)
	if p == "" {
		return 0, true
	}
	score := 0
	pos := 0
	last := -1
	for i := 0; i < len(p); i++ {
		idx := strings.IndexByte(t[pos:], p[i])
		if idx < 0 {
			return 0, false
		}
		at := pos + idx
		if last < 0 {
			score -= at * 2
		} else {
			score -= at - last - 1
		}
		last = at
		pos = at + 1
	}
	return score, true
}

func filterPalette(items []paletteItem, query string) []paletteItem {
	if query == "" {
		return items
	}
	type scored struct {
		item  paletteItem
		score int
	}
	var matched []scored
	for _, item := range items {
		if score, ok := fuzzyMatch(query, strings.TrimPrefix(item.label, "/")); ok {
			matched = append(matched, scored{item: item, score: score})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].score > matched[j].score })
	out := make([]paletteItem, len(matched))
	for i, match := range matched {
		out[i] = match.item
	}
	return out
}

func (m *Model) paletteItems() []paletteItem {
	value := m.editor.Value()
	if !strings.HasPrefix(value, "/") {
		return nil
	}
	body := value[1:]

	if i := strings.IndexAny(body, " \t"); i >= 0 {
		name := body[:i]
		prefix := strings.TrimSpace(body[i+1:])
		switch name {
		case "model":
			items := make([]paletteItem, 0, len(m.cfg.Models))
			for _, choice := range m.cfg.Models {
				items = append(items, paletteItem{
					value: "/model " + choice.Selector,
					label: choice.Selector,
					desc:  choice.Name,
					arg:   true,
				})
			}
			return filterPalette(items, prefix)
		case "think":
			items := make([]paletteItem, 0)
			for _, level := range m.cfg.Agent.AvailableThinkingLevels() {
				items = append(items, paletteItem{value: "/think " + level, label: level, arg: true})
			}
			return filterPalette(items, prefix)
		}
		return nil
	}

	items := make([]paletteItem, 0)
	for _, cmd := range m.commands() {
		items = append(items, paletteItem{value: "/" + cmd.name, label: "/" + cmd.name, desc: cmd.desc})
	}
	return filterPalette(items, body)
}

func (m *Model) paletteView() string {
	items := m.paletteItems()
	if len(items) == 0 {
		return ""
	}
	if m.paletteIndex >= len(items) {
		m.paletteIndex = len(items) - 1
	}
	if m.paletteIndex < 0 {
		m.paletteIndex = 0
	}

	count := len(items)
	if count > paletteMax {
		count = paletteMax
	}
	start := 0
	if m.paletteIndex >= count {
		start = m.paletteIndex - count + 1
	}

	lines := make([]string, 0, count)
	for i := 0; i < count; i++ {
		item := items[start+i]
		selected := start+i == m.paletteIndex
		line := selectionPrefix(selected) + item.label
		if item.desc != "" {
			if selected {
				line += "  " + item.desc
			} else {
				line += "  " + m.theme.Dim.Render(item.desc)
			}
		}
		if selected {
			line = m.theme.SelectedBg.Inherit(m.theme.Text).Width(m.contentWidth()).Render(line)
		} else {
			line = m.theme.Text.Render(line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
