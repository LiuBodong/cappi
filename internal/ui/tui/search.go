package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type searchState struct {
	active  bool
	query   string
	matches []int
	index   int
}

func (m *Model) openSearch() {
	m.search = searchState{active: true, index: -1}
	m.recomputeSearch()
	m.layout()
	m.refreshViewport()
}

func (m *Model) closeSearch() {
	m.search = searchState{}
	m.layout()
	m.refreshViewport()
}

// contentLines 返回转写区文本行。已定稿内容缓存在 historyLines，
// 流式期间只重建当前块，避免每个 delta 重新切分整段转写。
func (m *Model) contentLines() []string {
	var lines []string
	if m.historyBuf != "" {
		lines = m.historyLines
		// historyBuf 以换行结尾，最后一个空元素是块分隔符而不是内容行。
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	if m.current != nil {
		if rendered := m.renderBlock(m.current); rendered != "" {
			merged := make([]string, 0, len(lines)+1)
			merged = append(merged, lines...)
			merged = append(merged, strings.Split(rendered, "\n")...)
			lines = merged
		}
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// currentLineStart 返回流式块在转写行里的起始下标。
func (m *Model) currentLineStart() int {
	if m.historyBuf == "" {
		return 0
	}
	n := len(m.historyLines)
	if n > 0 && m.historyLines[n-1] == "" {
		n--
	}
	return n
}

func (m *Model) recomputeSearch() {
	if !m.search.active || m.search.query == "" {
		m.search.matches = nil
		m.search.index = -1
		return
	}
	query := strings.ToLower(m.search.query)
	var matches []int
	for i, line := range m.contentLines() {
		if strings.Contains(strings.ToLower(ansi.Strip(line)), query) {
			matches = append(matches, i)
		}
	}
	m.search.matches = matches
	if len(matches) == 0 {
		m.search.index = -1
		return
	}
	if m.search.index < 0 || m.search.index >= len(matches) {
		m.search.index = 0
	}
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+shift+f":
		m.closeSearch()
		return nil
	case "enter":
		m.searchStep(1)
		return nil
	case "shift+enter":
		m.searchStep(-1)
		return nil
	case "backspace":
		if runes := []rune(m.search.query); len(runes) > 0 {
			m.search.query = string(runes[:len(runes)-1])
		}
		m.recomputeSearch()
		m.gotoSearchMatch()
		m.layout()
		m.refreshViewport()
		return nil
	case "ctrl+u":
		m.search.query = ""
		m.recomputeSearch()
		m.layout()
		m.refreshViewport()
		return nil
	}
	if text := msg.Key().Text; text != "" {
		m.search.query += text
		m.recomputeSearch()
		m.gotoSearchMatch()
		m.layout()
		m.refreshViewport()
	}
	return nil
}

func (m *Model) searchStep(delta int) {
	if len(m.search.matches) == 0 {
		return
	}
	m.search.index = (m.search.index + delta + len(m.search.matches)) % len(m.search.matches)
	m.gotoSearchMatch()
}

func (m *Model) gotoSearchMatch() {
	if m.search.index < 0 || m.search.index >= len(m.search.matches) {
		return
	}
	line := m.search.matches[m.search.index]
	offset := m.visualOffsetForLine(line) - m.viewport.Height()/2
	if offset < 0 {
		offset = 0
	}
	m.viewport.SetYOffset(offset)
}

func (m *Model) searchView() string {
	if !m.search.active {
		return ""
	}
	if m.search.query == "" {
		return m.theme.Accent.Render("搜索") + m.theme.Dim.Render("  输入关键词 · Enter 下一个 · Esc 关闭")
	}
	if len(m.search.matches) == 0 {
		return m.theme.Accent.Render("搜索 ") + m.theme.Text.Render(m.search.query) + m.theme.Red.Render("  无匹配")
	}
	return m.theme.Accent.Render("搜索 ") + m.theme.Text.Render(m.search.query) +
		m.theme.Dim.Render(fmt.Sprintf("  %d/%d · Enter 下一个 · Shift+Enter 上一个", m.search.index+1, len(m.search.matches)))
}

func (m *Model) decorateSearch(lines []string) []string {
	if len(m.search.matches) == 0 || m.search.query == "" {
		return lines
	}
	out := make([]string, len(lines))
	copy(out, lines)
	for _, match := range m.search.matches {
		if match < 0 || match >= len(out) {
			continue
		}
		out[match] = highlightMatch(out[match], m.search.query)
	}
	return out
}

const (
	reverseOn  = "\x1b[7m"
	reverseOff = "\x1b[27m"
)

// highlightMatch 用反显标出命中片段，同时保留原有的语法高亮。
func highlightMatch(line, query string) string {
	if query == "" || line == "" {
		return line
	}
	plain := ansi.Strip(line)
	lower := strings.ToLower(plain)
	needle := strings.ToLower(query)
	var ranges [][2]int
	offset := 0
	for {
		index := strings.Index(lower[offset:], needle)
		if index < 0 {
			break
		}
		startByte := offset + index
		endByte := startByte + len(needle)
		startRune := utf8.RuneCountInString(plain[:startByte])
		endRune := startRune + utf8.RuneCountInString(plain[startByte:endByte])
		ranges = append(ranges, [2]int{startRune, endRune})
		offset = endByte
		if offset >= len(lower) {
			break
		}
	}
	return reverseRunes(line, ranges)
}

// reverseRunes 用反显标出指定 rune 区间，保留原有 ANSI 样式。
func reverseRunes(line string, ranges [][2]int) string {
	if len(ranges) == 0 {
		return line
	}
	var b strings.Builder
	visible := 0
	rangeIndex := 0
	inMatch := false
	for i := 0; i < len(line); {
		if line[i] == 0x1b && i+1 < len(line) && line[i+1] == '[' {
			j := i + 2
			for j < len(line) && !(line[j] >= '@' && line[j] <= '~') {
				j++
			}
			if j < len(line) {
				j++
			}
			b.WriteString(line[i:j])
			if inMatch && strings.HasSuffix(line[i:j], "m") {
				b.WriteString(reverseOn)
			}
			i = j
			continue
		}
		for rangeIndex < len(ranges) && visible >= ranges[rangeIndex][1] {
			if inMatch {
				b.WriteString(reverseOff)
				inMatch = false
			}
			rangeIndex++
		}
		if rangeIndex < len(ranges) && visible == ranges[rangeIndex][0] && !inMatch {
			b.WriteString(reverseOn)
			inMatch = true
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		b.WriteRune(r)
		i += size
		visible++
	}
	if inMatch {
		b.WriteString(reverseOff)
	}
	return b.String()
}
