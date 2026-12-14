package tui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type shellCompletionItem struct {
	raw   string
	isDir bool
}

type shellCompletion struct {
	active bool
	items  []shellCompletionItem
	index  int
	start  int
	end    int
	quote  byte
}

var shellBuiltins = []string{
	"alias", "bg", "bind", "break", "builtin", "caller", "cd", "command", "compgen",
	"complete", "continue", "declare", "dirs", "disown", "echo", "enable", "eval",
	"exec", "exit", "export", "false", "fc", "fg", "getopts", "hash", "help",
	"history", "jobs", "kill", "let", "local", "logout", "mapfile", "popd", "printf",
	"pushd", "pwd", "read", "readarray", "return", "set", "shift", "shopt", "source",
	"suspend", "test", "time", "times", "trap", "true", "type", "typeset", "ulimit",
	"umask", "unalias", "unset", "wait",
}

var shellWrappers = map[string]bool{
	"sudo": true, "doas": true, "env": true, "command": true, "builtin": true,
	"exec": true, "nohup": true, "time": true, "nice": true, "ionice": true,
	"stdbuf": true, "xargs": true, "watch": true,
}

func isShellSeparator(b byte) bool {
	switch b {
	case '|', '&', ';', '(', ')', '{', '}':
		return true
	}
	return false
}

func isEnvAssignment(token string) bool {
	eq := strings.IndexByte(token, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := token[i]
		switch {
		case c == '_', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// scanShellLine 扫描光标前的命令文本，返回当前词起点、去引号后的内容和未闭合引号，
// 以及当前简单命令已完成的词和是否正处于重定向目标位置。
func scanShellLine(body string) (wordStart int, word string, quote byte, tokens []string, redirect bool) {
	var cur strings.Builder
	started := false
	endWord := func() {
		if !started {
			return
		}
		started = false
		if redirect {
			redirect = false
		} else {
			tokens = append(tokens, cur.String())
		}
		cur.Reset()
	}
	for i := 0; i < len(body); {
		c := body[i]
		switch quote {
		case '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			i++
		case '"':
			if c == '"' {
				quote = 0
				i++
			} else if c == '\\' && i+1 < len(body) && strings.IndexByte("\\\"$`", body[i+1]) >= 0 {
				cur.WriteByte(body[i+1])
				i += 2
			} else {
				cur.WriteByte(c)
				i++
			}
		default:
			switch {
			case c == '\\':
				if !started {
					wordStart = i
					started = true
				}
				if i+1 < len(body) {
					cur.WriteByte(body[i+1])
					i += 2
				} else {
					i++
				}
			case c == '\'' || c == '"':
				if !started {
					wordStart = i + 1
					started = true
				}
				quote = c
				i++
			case c == ' ' || c == '\t' || c == '\n':
				endWord()
				i++
			case isShellSeparator(c):
				endWord()
				tokens = nil
				redirect = false
				i++
			case c == '>' || c == '<':
				endWord()
				redirect = true
				i++
			default:
				if !started {
					wordStart = i
					started = true
				}
				cur.WriteByte(c)
				i++
			}
		}
	}
	if !started {
		wordStart = len(body)
	}
	return wordStart, cur.String(), quote, tokens, redirect
}

func shellCommandContext(tokens []string, redirect bool) (commandPosition bool, commandName string) {
	i := 0
	for i < len(tokens) && (isEnvAssignment(tokens[i]) || tokens[i] == "!") {
		i++
	}
	rest := tokens[i:]
	if len(rest) > 0 {
		commandName = rest[0]
	}
	if redirect {
		return false, commandName
	}
	if len(rest) == 0 {
		return true, ""
	}
	j := 0
	for j < len(rest) && (shellWrappers[rest[j]] || isEnvAssignment(rest[j])) {
		j++
	}
	return j > 0 && j == len(rest), commandName
}

func completeCommands(prefix string) []shellCompletionItem {
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if seen[name] || !strings.HasPrefix(name, prefix) {
			return
		}
		seen[name] = true
		names = append(names, name)
	}
	for _, name := range shellBuiltins {
		add(name)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			dir = "."
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if seen[name] || !strings.HasPrefix(name, prefix) {
				continue
			}
			if strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".") {
				continue
			}
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	items := make([]shellCompletionItem, len(names))
	for i, name := range names {
		items[i] = shellCompletionItem{raw: name}
	}
	return items
}

func (m *Model) shellHome() string {
	if m.cfg.UserHome != "" {
		return m.cfg.UserHome
	}
	home, _ := os.UserHomeDir()
	return home
}

func (m *Model) completePaths(prefix string, dirsOnly bool) []shellCompletionItem {
	if prefix == "~" {
		if m.shellHome() != "" {
			return []shellCompletionItem{{raw: "~/", isDir: true}}
		}
		return nil
	}
	dirPart, base := "", prefix
	if i := strings.LastIndexByte(prefix, '/'); i >= 0 {
		dirPart, base = prefix[:i+1], prefix[i+1:]
	}
	lookup := dirPart
	if lookup == "" {
		lookup = "."
	}
	if strings.HasPrefix(lookup, "~/") {
		home := m.shellHome()
		if home == "" {
			return nil
		}
		lookup = filepath.Join(home, lookup[2:])
	}
	if !filepath.IsAbs(lookup) {
		cwd := m.cfg.Cwd
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		lookup = filepath.Join(cwd, lookup)
	}
	entries, err := os.ReadDir(lookup)
	if err != nil {
		return nil
	}
	showHidden := strings.HasPrefix(base, ".")
	var items []shellCompletionItem
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, base) {
			continue
		}
		if strings.HasPrefix(name, ".") && !showHidden {
			continue
		}
		isDir := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(lookup, name)); err == nil {
				isDir = info.IsDir()
			}
		}
		if dirsOnly && !isDir {
			continue
		}
		raw := dirPart + name
		if isDir {
			raw += "/"
		}
		items = append(items, shellCompletionItem{raw: raw, isDir: isDir})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].raw < items[j].raw })
	return items
}

func quoteShellToken(token string, quote byte) string {
	switch quote {
	case '\'':
		return strings.ReplaceAll(token, "'", `'\''`)
	case '"':
		var b strings.Builder
		for i := 0; i < len(token); i++ {
			c := token[i]
			if c == '\\' || c == '"' || c == '$' || c == '`' {
				b.WriteByte('\\')
			}
			b.WriteByte(c)
		}
		return b.String()
	default:
		var b strings.Builder
		for i := 0; i < len(token); i++ {
			c := token[i]
			if isShellSafeByte(c) {
				b.WriteByte(c)
			} else {
				b.WriteByte('\\')
				b.WriteByte(c)
			}
		}
		return b.String()
	}
}

func isShellSafeByte(c byte) bool {
	if c >= 0x80 {
		return true
	}
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
		return true
	}
	return strings.IndexByte("_./-+:@%=,~", c) >= 0
}

func commonShellPrefix(items []shellCompletionItem) string {
	prefix := items[0].raw
	for _, item := range items[1:] {
		n := 0
		for n < len(prefix) && n < len(item.raw) && prefix[n] == item.raw[n] {
			n++
		}
		prefix = prefix[:n]
		if prefix == "" {
			break
		}
	}
	return prefix
}

func (m *Model) editorCursorOffset() int {
	value := m.editor.Value()
	lines := strings.Split(value, "\n")
	row := m.editor.Line()
	if row < 0 {
		return 0
	}
	if row >= len(lines) {
		return len(value)
	}
	offset := 0
	for i := 0; i < row; i++ {
		offset += len(lines[i]) + 1
	}
	runes := []rune(lines[row])
	col := m.editor.Column()
	if col > len(runes) {
		col = len(runes)
	}
	if col < 0 {
		col = 0
	}
	return offset + len(string(runes[:col]))
}

func (m *Model) setEditorValueAt(value string, offset int) {
	if offset > len(value) {
		offset = len(value)
	}
	if offset < 0 {
		offset = 0
	}
	m.editor.SetValue(value)
	prefix := value[:offset]
	row := strings.Count(prefix, "\n")
	if i := strings.LastIndexByte(prefix, '\n'); i >= 0 {
		prefix = prefix[i+1:]
	}
	col := utf8.RuneCountInString(prefix)
	m.editor.MoveToBegin()
	for i := 0; i < row; i++ {
		m.editor.CursorDown()
	}
	m.editor.SetCursorColumn(col)
}

func (m *Model) shellInsertFor(item shellCompletionItem, quote byte) string {
	insert := quoteShellToken(item.raw, quote)
	if quote != 0 {
		if !item.isDir {
			insert += string(quote) + " "
		}
		return insert
	}
	if !item.isDir {
		insert += " "
	}
	return insert
}

func (m *Model) applyShellItem(value string, start, end int, quote byte, item shellCompletionItem) {
	if start < 0 {
		start = 0
	}
	if start > len(value) {
		start = len(value)
	}
	if end > len(value) {
		end = len(value)
	}
	if end < start {
		end = start
	}
	insert := m.shellInsertFor(item, quote)
	newValue := value[:start] + insert + value[end:]
	m.shell.completion = shellCompletion{}
	m.setEditorValueAt(newValue, start+len(insert))
	m.layout()
}

func (m *Model) completeShell() {
	value := m.editor.Value()
	bodyStart, _, ok := shellInputPrefix(value)
	if !ok {
		return
	}
	cursor := m.editorCursorOffset()
	if cursor < bodyStart {
		return
	}
	body := value[bodyStart:cursor]
	wordStart, word, quote, tokens, redirect := scanShellLine(body)
	cmdPos, cmdName := shellCommandContext(tokens, redirect)
	var items []shellCompletionItem
	if cmdPos && !strings.Contains(word, "/") {
		items = completeCommands(word)
	} else {
		dirsOnly := cmdName == "cd" || cmdName == "pushd"
		items = m.completePaths(word, dirsOnly)
	}
	if len(items) == 0 {
		return
	}
	absStart := bodyStart + wordStart
	absEnd := cursor
	if len(items) == 1 {
		m.applyShellItem(value, absStart, absEnd, quote, items[0])
		return
	}
	lcp := commonShellPrefix(items)
	if len(lcp) > len(word) && strings.HasPrefix(lcp, word) {
		insert := quoteShellToken(lcp, quote)
		newValue := value[:absStart] + insert + value[absEnd:]
		newEnd := absStart + len(insert)
		m.shell.completion = shellCompletion{active: true, items: items, start: absStart, end: newEnd, quote: quote}
		m.setEditorValueAt(newValue, newEnd)
		m.layout()
		return
	}
	m.shell.completion = shellCompletion{active: true, items: items, start: absStart, end: absEnd, quote: quote}
	m.layout()
}

func (m *Model) applyShellCompletion() {
	c := m.shell.completion
	if !c.active || len(c.items) == 0 {
		m.shell.completion = shellCompletion{}
		return
	}
	item := c.items[clampInt(c.index, 0, len(c.items)-1)]
	m.applyShellItem(m.editor.Value(), c.start, c.end, c.quote, item)
}

func (m *Model) moveShellCompletion(delta int) {
	c := &m.shell.completion
	if !c.active || len(c.items) == 0 {
		return
	}
	c.index = clampInt(c.index+delta, 0, len(c.items)-1)
	m.layout()
}

func (m *Model) closeShellCompletion() {
	if !m.shell.completion.active {
		return
	}
	m.shell.completion = shellCompletion{}
	m.layout()
}

func (m *Model) shellCompletionView() string {
	c := m.shell.completion
	if !c.active || len(c.items) == 0 {
		return ""
	}
	if c.index >= len(c.items) {
		c.index = len(c.items) - 1
	}
	count := len(c.items)
	if count > paletteMax {
		count = paletteMax
	}
	start := 0
	if c.index >= count {
		start = c.index - count + 1
	}
	lines := make([]string, 0, count)
	for i := 0; i < count; i++ {
		item := c.items[start+i]
		selected := start+i == c.index
		line := selectionPrefix(selected) + item.raw
		if selected {
			line = m.theme.SelectedBg.Inherit(m.theme.Text).Width(m.contentWidth()).Render(line)
		} else {
			line = m.theme.Text.Render(line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
