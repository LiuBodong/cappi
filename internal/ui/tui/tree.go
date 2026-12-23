package tui

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
)

// treeFilter 是会话树的视图过滤，与 pi 的 ctrl+d/t/u/l/a 对应。
type treeFilter int

const (
	treeFilterDefault treeFilter = iota
	treeFilterNoTools
	treeFilterUserOnly
	treeFilterLabeled
	treeFilterAll
)

// treeIndentWidth 是每一层分支占用的列数，连接符本身也画在里面。
const treeIndentWidth = 3

type treeGutter struct {
	position int
	show     bool
}

// treeNode 是会话树展开后的一行：缩进、连接符和竖线在布局阶段算好，
// 渲染时只负责拼字符。
type treeNode struct {
	entry         session.Entry
	indent        int
	showConnector bool
	isLast        bool
	folded        bool
	hasChildren   bool
	gutters       []treeGutter
}

// treeLabelEdit 是 shift+l 的内联输入状态。
type treeLabelEdit struct {
	targetID string
	value    string
}

// treePanel 是全屏会话树面板，形态参照 pi 的 Session Tree。
type treePanel struct {
	entries        []session.Entry
	byID           map[string]session.Entry
	children       map[string][]string
	roots          []string
	leafID         string
	labels         map[string]session.LabelInfo
	filter         treeFilter
	folded         map[string]bool
	showLabelTimes bool
	query          string
	nodes          []treeNode
	index          int
	selectedID     string
	pageSize       int
	labelEdit      *treeLabelEdit
}

func (m *Model) openTree() tea.Cmd {
	// 回退会移动 leaf，标签会写会话文件，都必须等当前回合结束。
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	allEntries, leaf := m.cfg.Agent.Tree()
	entries := make([]session.Entry, 0, len(allEntries))
	for _, entry := range allEntries {
		if entry.Type != session.EntryFileCheckpoint {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		m.addWarn("empty session")
		return nil
	}
	p := &treePanel{
		entries: entries,
		leafID:  leaf,
		labels:  session.CollectLabels(entries),
		filter:  treeFilterDefault,
		folded:  map[string]bool{},
	}
	p.rebuildIndex()
	p.rebuild()
	p.selectID(leaf)
	m.tree = p
	m.picker = nil
	m.prompt = nil
	m.search.active = false
	m.paletteIndex = 0
	m.layout()
	return nil
}

func (m *Model) closeTree() {
	m.tree = nil
	m.layout()
}

// rebuildIndex 建立 id → 条目和父子关系，子节点按时间排序。
func (p *treePanel) rebuildIndex() {
	p.byID = make(map[string]session.Entry, len(p.entries))
	p.children = map[string][]string{}
	for _, entry := range p.entries {
		p.byID[entry.ID] = entry
	}
	p.roots = nil
	for _, entry := range p.entries {
		if entry.ParentID == nil || *entry.ParentID == "" {
			p.roots = append(p.roots, entry.ID)
			continue
		}
		if _, ok := p.byID[*entry.ParentID]; !ok {
			p.roots = append(p.roots, entry.ID)
			continue
		}
		p.children[*entry.ParentID] = append(p.children[*entry.ParentID], entry.ID)
	}
	sortIDs := func(ids []string) {
		sort.SliceStable(ids, func(i, j int) bool {
			return treeTimeBefore(p.byID[ids[i]].Timestamp, p.byID[ids[j]].Timestamp)
		})
	}
	sortIDs(p.roots)
	for id := range p.children {
		sortIDs(p.children[id])
	}
}

func (p *treePanel) rebuild() {
	if p.byID == nil {
		p.rebuildIndex()
	}
	p.nodes = layoutTree(p.visibleForest())
	p.syncSelection()
}

// visibleForest 先按过滤条件剪枝，再把被隐藏节点的子节点提升到最近的可见祖先，
// 这样过滤后缩进和连接符仍然是对的。
func (p *treePanel) visibleForest() []*visibleNode {
	var lift func(ids []string) []*visibleNode
	lift = func(ids []string) []*visibleNode {
		var out []*visibleNode
		for _, id := range ids {
			entry := p.byID[id]
			kids := p.children[id]
			if !p.visible(entry) {
				out = append(out, lift(kids)...)
				continue
			}
			node := &visibleNode{entry: entry, hasChildren: len(kids) > 0, folded: p.folded[id]}
			if !p.folded[id] {
				node.children = lift(kids)
			}
			out = append(out, node)
		}
		return out
	}
	return lift(p.roots)
}

type visibleNode struct {
	entry       session.Entry
	hasChildren bool
	folded      bool
	children    []*visibleNode
}

func (p *treePanel) visible(entry session.Entry) bool {
	// 文件快照是旁路记录，不属于对话节点，任何过滤级别都不单独成行。
	if entry.Type == session.EntryFileCheckpoint {
		return false
	}
	if !p.matchFilter(entry) {
		return false
	}
	if p.query == "" {
		return true
	}
	label := entryLabel(entry)
	for _, token := range strings.Fields(strings.ToLower(p.query)) {
		if _, ok := fuzzyMatch(token, strings.ToLower(label)); ok {
			continue
		}
		if _, ok := fuzzyMatch(token, strings.ToLower(shortID(entry.ID))); ok {
			continue
		}
		return false
	}
	return true
}

func (p *treePanel) matchFilter(entry session.Entry) bool {
	bookkeeping := entry.Type == session.EntryModelChange ||
		entry.Type == session.EntrySessionInfo ||
		entry.Type == session.EntryLabel

	// 默认视图隐藏只有工具调用、没有文字的助手消息，避免每个工具占一行；
	// 当前叶子始终保留，方便看出自己站在哪。
	if entry.Type == session.EntryMessage && entry.Message != nil &&
		entry.Message.Role == ai.RoleAssistant && entry.ID != p.leafID {
		msg := entry.Message
		if strings.TrimSpace(msg.Text()) == "" && len(msg.Images()) == 0 &&
			(msg.StopReason == "" || msg.StopReason == ai.StopToolCalls) {
			return false
		}
	}

	switch p.filter {
	case treeFilterUserOnly:
		return entry.Type == session.EntryMessage && entry.Message != nil && entry.Message.Role == ai.RoleUser
	case treeFilterNoTools:
		return !bookkeeping && !(entry.Type == session.EntryMessage && entry.Message != nil && entry.Message.Role == ai.RoleTool)
	case treeFilterLabeled:
		_, ok := p.labels[entry.ID]
		return ok
	case treeFilterAll:
		return true
	default:
		return !bookkeeping
	}
}

// layoutTree 按 pi 的规则摊平：单链保持同一缩进，只有分叉才多一层；
// 连接符只在父节点有多个可见子节点时出现。
func layoutTree(roots []*visibleNode) []treeNode {
	if len(roots) == 0 {
		return nil
	}
	type item struct {
		node          *visibleNode
		indent        int
		justBranched  bool
		showConnector bool
		isLast        bool
		gutters       []treeGutter
		virtualRoot   bool
	}
	multiple := len(roots) > 1
	stack := make([]item, 0, len(roots))
	for i := len(roots) - 1; i >= 0; i-- {
		indent := 0
		if multiple {
			indent = 1
		}
		stack = append(stack, item{
			node:          roots[i],
			indent:        indent,
			justBranched:  multiple,
			showConnector: multiple,
			isLast:        i == len(roots)-1,
			virtualRoot:   multiple,
		})
	}

	var out []treeNode
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		displayIndent := it.indent
		if multiple {
			displayIndent = max(0, it.indent-1)
		}
		connector := it.showConnector && !it.virtualRoot
		out = append(out, treeNode{
			entry:         it.node.entry,
			indent:        displayIndent,
			showConnector: connector,
			isLast:        it.isLast,
			folded:        it.node.folded,
			hasChildren:   it.node.hasChildren,
			gutters:       it.gutters,
		})

		kids := it.node.children
		multipleChildren := len(kids) > 1
		childIndent := it.indent
		if multipleChildren {
			childIndent = it.indent + 1
		} else if it.justBranched && it.indent > 0 {
			childIndent = it.indent + 1
		}

		childGutters := it.gutters
		if connector {
			childGutters = append(append([]treeGutter(nil), it.gutters...), treeGutter{
				position: max(0, displayIndent-1),
				show:     !it.isLast,
			})
		}
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, item{
				node:          kids[i],
				indent:        childIndent,
				justBranched:  multipleChildren,
				showConnector: multipleChildren,
				isLast:        i == len(kids)-1,
				gutters:       childGutters,
			})
		}
	}
	return out
}

func (p *treePanel) syncSelection() {
	if len(p.nodes) == 0 {
		p.index = 0
		p.selectedID = ""
		return
	}
	if p.selectedID != "" {
		if i := p.indexOf(p.selectedID); i >= 0 {
			p.index = i
			return
		}
		// 选中的节点被过滤掉了，退到最近的可见祖先。
		cur := p.selectedID
		for cur != "" {
			if i := p.indexOf(cur); i >= 0 {
				p.index = i
				p.selectedID = cur
				return
			}
			entry, ok := p.byID[cur]
			if !ok || entry.ParentID == nil {
				break
			}
			cur = *entry.ParentID
		}
	}
	if p.index >= len(p.nodes) {
		p.index = len(p.nodes) - 1
	}
	if p.index < 0 {
		p.index = 0
	}
	p.selectedID = p.nodes[p.index].entry.ID
}

func (p *treePanel) indexOf(id string) int {
	for i, node := range p.nodes {
		if node.entry.ID == id {
			return i
		}
	}
	return -1
}

func (p *treePanel) selectID(id string) {
	if id != "" {
		if i := p.indexOf(id); i >= 0 {
			p.index = i
			p.selectedID = id
			return
		}
		cur := id
		for cur != "" {
			if i := p.indexOf(cur); i >= 0 {
				p.index = i
				p.selectedID = cur
				return
			}
			entry, ok := p.byID[cur]
			if !ok || entry.ParentID == nil {
				break
			}
			cur = *entry.ParentID
		}
	}
	if len(p.nodes) == 0 {
		p.index = 0
		p.selectedID = ""
		return
	}
	if p.index >= len(p.nodes) {
		p.index = len(p.nodes) - 1
	}
	if p.index < 0 {
		p.index = 0
	}
	p.selectedID = p.nodes[p.index].entry.ID
}

func (p *treePanel) setIndex(i int) {
	if len(p.nodes) == 0 {
		return
	}
	p.index = max(0, min(i, len(p.nodes)-1))
	p.selectedID = p.nodes[p.index].entry.ID
}

func (p *treePanel) move(delta int) {
	p.setIndex(p.index + delta)
}

func (p *treePanel) selected() (treeNode, bool) {
	if p.index < 0 || p.index >= len(p.nodes) {
		return treeNode{}, false
	}
	return p.nodes[p.index], true
}

func (p *treePanel) setFilter(filter treeFilter) {
	p.filter = filter
	p.rebuild()
}

func (p *treePanel) cycleFilter(delta int) {
	const count = 5
	idx := (int(p.filter) + delta%count + count) % count
	p.setFilter(treeFilter(idx))
}

// foldOrJump 在 ctrl+←/→ 上：先折叠/展开当前节点，没有可折的就跳到父/子节点。
func (p *treePanel) foldOrJump(direction int) {
	node, ok := p.selected()
	if !ok {
		return
	}
	switch direction {
	case -1:
		if node.hasChildren && !p.folded[node.entry.ID] {
			p.folded[node.entry.ID] = true
			p.rebuild()
			p.selectID(node.entry.ID)
			return
		}
		for i := p.index - 1; i >= 0; i-- {
			if p.nodes[i].indent < node.indent {
				p.setIndex(i)
				return
			}
		}
	case 1:
		if p.folded[node.entry.ID] {
			delete(p.folded, node.entry.ID)
			p.rebuild()
			p.selectID(node.entry.ID)
			return
		}
		for i := p.index + 1; i < len(p.nodes); i++ {
			if p.nodes[i].indent > node.indent {
				p.setIndex(i)
				return
			}
		}
	}
}

func (p *treePanel) handleKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if p.labelEdit != nil {
		return p.handleLabelKey(m, msg)
	}

	shift := msg.Key().Mod&tea.ModShift != 0
	text := msg.Key().Text

	switch msg.String() {
	case "esc", "ctrl+c":
		m.closeTree()
		return nil
	case "enter":
		if len(p.nodes) == 0 {
			return nil
		}
		entryID := p.nodes[p.index].entry.ID
		m.closeTree()
		return m.performTreeRewind(entryID)
	case "up", "ctrl+p":
		p.move(-1)
		return nil
	case "down", "ctrl+n":
		p.move(1)
		return nil
	case "left", "pgup":
		p.move(-max(1, p.pageSize))
		return nil
	case "right", "pgdown":
		p.move(max(1, p.pageSize))
		return nil
	case "ctrl+left":
		p.foldOrJump(-1)
		return nil
	case "ctrl+right":
		p.foldOrJump(1)
		return nil
	case "ctrl+x":
		node, ok := p.selected()
		if !ok {
			return nil
		}
		content := treeCopyText(node.entry)
		if strings.TrimSpace(content) == "" {
			m.addWarn("nothing to copy")
			return nil
		}
		m.addSuccess("已复制")
		return tea.SetClipboard(content)
	case "ctrl+d":
		p.setFilter(treeFilterDefault)
		return nil
	case "ctrl+t":
		p.setFilter(treeFilterNoTools)
		return nil
	case "ctrl+u":
		p.setFilter(treeFilterUserOnly)
		return nil
	case "ctrl+l":
		p.setFilter(treeFilterLabeled)
		return nil
	case "ctrl+a":
		p.setFilter(treeFilterAll)
		return nil
	case "ctrl+o":
		p.cycleFilter(1)
		return nil
	case "ctrl+shift+o":
		p.cycleFilter(-1)
		return nil
	case "backspace":
		if p.query != "" {
			runes := []rune(p.query)
			p.query = string(runes[:len(runes)-1])
			p.rebuild()
		}
		return nil
	}

	if shift && (msg.String() == "shift+l" || text == "L") {
		if node, ok := p.selected(); ok {
			p.labelEdit = &treeLabelEdit{targetID: node.entry.ID, value: p.labels[node.entry.ID].Text}
		}
		return nil
	}
	if shift && (msg.String() == "shift+t" || text == "T") {
		p.showLabelTimes = !p.showLabelTimes
		return nil
	}
	if text != "" {
		p.query += text
		p.rebuild()
	}
	return nil
}

func (p *treePanel) handleLabelKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	edit := p.labelEdit
	switch msg.String() {
	case "esc", "ctrl+c":
		p.labelEdit = nil
		return nil
	case "enter":
		p.labelEdit = nil
		value := strings.TrimSpace(edit.value)
		if err := m.cfg.Agent.AppendLabel(edit.targetID, value); err != nil {
			m.addError(err.Error())
			return nil
		}
		allEntries, leaf := m.cfg.Agent.Tree()
		entries := make([]session.Entry, 0, len(allEntries))
		for _, entry := range allEntries {
			if entry.Type != session.EntryFileCheckpoint {
				entries = append(entries, entry)
			}
		}
		p.entries = entries
		p.leafID = leaf
		p.labels = session.CollectLabels(entries)
		p.rebuildIndex()
		p.rebuild()
		p.selectID(edit.targetID)
		if value == "" {
			m.addSuccess("已清除标记")
		} else {
			m.addSuccess("已标记: " + value)
		}
		return nil
	case "backspace":
		if edit.value != "" {
			runes := []rune(edit.value)
			edit.value = string(runes[:len(runes)-1])
		}
		return nil
	}
	if text := msg.Key().Text; text != "" {
		edit.value += text
	}
	return nil
}

func (p *treePanel) filterLabel() string {
	switch p.filter {
	case treeFilterNoTools:
		return "no-tools"
	case treeFilterUserOnly:
		return "user-only"
	case treeFilterLabeled:
		return "labeled"
	case treeFilterAll:
		return "all"
	default:
		return "default"
	}
}

func treePrefix(node treeNode) string {
	var b strings.Builder
	total := node.indent * treeIndentWidth
	connectorPos := -1
	if node.showConnector {
		connectorPos = node.indent - 1
	}
	for i := 0; i < total; i++ {
		level := i / treeIndentWidth
		pos := i % treeIndentWidth
		if gutter, ok := gutterAt(node.gutters, level); ok {
			if pos == 0 && gutter.show {
				b.WriteString("│")
			} else {
				b.WriteString(" ")
			}
			continue
		}
		if node.showConnector && level == connectorPos {
			switch pos {
			case 0:
				if node.isLast {
					b.WriteString("└")
				} else {
					b.WriteString("├")
				}
			case 1:
				switch {
				case node.folded:
					b.WriteString("⊞")
				case node.hasChildren:
					b.WriteString("⊟")
				default:
					b.WriteString("─")
				}
			default:
				b.WriteString(" ")
			}
			continue
		}
		b.WriteString(" ")
	}
	return b.String()
}

func gutterAt(gutters []treeGutter, level int) (treeGutter, bool) {
	for _, gutter := range gutters {
		if gutter.position == level {
			return gutter, true
		}
	}
	return treeGutter{}, false
}

type treeRowParts struct {
	role      string
	roleStyle lipgloss.Style
	body      string
	lineStyle lipgloss.Style
}

func (m *Model) treeRowParts(entry session.Entry) treeRowParts {
	switch entry.Type {
	case session.EntryMessage:
		if entry.Message == nil {
			return treeRowParts{role: "message", roleStyle: m.theme.Dim, body: ""}
		}
		msg := entry.Message
		body := treeMessageText(*msg)
		switch msg.Role {
		case ai.RoleUser:
			return treeRowParts{role: "user: ", roleStyle: m.theme.Accent, body: body, lineStyle: m.theme.Text}
		case ai.RoleAssistant:
			return treeRowParts{role: "assistant: ", roleStyle: m.theme.Green, body: body, lineStyle: m.theme.Text}
		case ai.RoleTool:
			name := msg.ToolName
			if name == "" {
				name = "tool"
			}
			return treeRowParts{role: "[" + name + "]: ", roleStyle: m.theme.Dim, body: body, lineStyle: m.theme.Dim}
		default:
			return treeRowParts{role: string(msg.Role) + ": ", roleStyle: m.theme.Blue, body: body, lineStyle: m.theme.Dim}
		}
	case session.EntryCompaction:
		return treeRowParts{body: "[compaction: " + strconv.Itoa(entry.TokensBefore/1000) + "k tokens]", lineStyle: m.theme.Yellow}
	case session.EntryBranchSummary:
		return treeRowParts{body: "[branch summary]: " + truncate(firstLine(entry.Summary), 80), lineStyle: m.theme.Yellow}
	case session.EntryModelChange:
		return treeRowParts{body: "[model: " + entry.Provider + "/" + entry.Model + "]", lineStyle: m.theme.Dim}
	case session.EntrySessionInfo:
		name := entry.Name
		if name == "" {
			name = "empty"
		}
		return treeRowParts{body: "[title: " + name + "]", lineStyle: m.theme.Dim}
	case session.EntryLabel:
		label := entry.Label
		if label == "" {
			label = "cleared"
		}
		return treeRowParts{body: "[label: " + label + "]", lineStyle: m.theme.Dim}
	default:
		return treeRowParts{body: string(entry.Type), lineStyle: m.theme.Dim}
	}
}

func treeMessageText(msg ai.Message) string {
	if text := strings.TrimSpace(msg.Text()); text != "" {
		if strings.HasPrefix(text, interruptTag) {
			return "[" + interruptText + "]"
		}
		if strings.HasPrefix(text, workspaceTag) {
			return "[" + workspaceNoticeTx + "]"
		}
		return truncate(firstLine(text), 200)
	}
	if calls := msg.ToolCalls(); len(calls) > 0 {
		names := make([]string, 0, len(calls))
		for _, call := range calls {
			names = append(names, call.Name)
		}
		return "[tool calls: " + strings.Join(names, ", ") + "]"
	}
	if len(msg.Images()) > 0 {
		return "[image]"
	}
	return ""
}

func treeCopyText(entry session.Entry) string {
	switch entry.Type {
	case session.EntryMessage:
		if entry.Message == nil {
			return ""
		}
		if text := entry.Message.Text(); text != "" {
			if strings.HasPrefix(strings.TrimSpace(text), interruptTag) {
				return interruptText
			}
			if strings.HasPrefix(strings.TrimSpace(text), workspaceTag) {
				return workspaceNoticeTx
			}
			return text
		}
		return treeMessageText(*entry.Message)
	case session.EntryCompaction, session.EntryBranchSummary:
		return entry.Summary
	case session.EntryModelChange:
		return entry.Provider + "/" + entry.Model
	case session.EntrySessionInfo:
		return entry.Name
	case session.EntryLabel:
		return entry.Label
	}
	return ""
}

func (m *Model) treeRow(node treeNode, selected bool) string {
	width := max(1, m.width)
	gutter := "  "
	if selected {
		gutter = "> "
	}
	prefix := treePrefix(node)

	label := ""
	if info, ok := m.tree.labels[node.entry.ID]; ok {
		label = "[" + info.Text + "] "
		if m.tree.showLabelTimes && info.Timestamp != "" {
			label += treeLabelTime(info.Timestamp) + " "
		}
	}

	// 没有连接符的根节点（或单链节点）折叠时，用独立标记提示还有内容。
	fold := ""
	if node.folded && !node.showConnector {
		fold = "⊞ "
	}

	parts := m.treeRowParts(node.entry)
	// 标签是用户输入，过长时先压缩它，保证正文至少留出几个字符。
	base := lipgloss.Width(gutter + prefix + fold + "● " + parts.role)
	if label != "" {
		label = truncateDisplay(label, max(1, width-base-8))
	}
	used := lipgloss.Width(gutter + prefix + fold + "● " + label + parts.role)
	body := truncateDisplay(parts.body, max(1, width-used))

	if selected {
		plain := gutter + prefix + fold + "● " + label + parts.role + body
		plain = padDisplay(plain, width)
		return m.theme.SelectedBg.Inherit(m.theme.Text).Render(plain)
	}
	return gutter + m.theme.Dim.Render(prefix) + m.theme.Accent.Render(fold) + m.theme.Accent.Render("●") + " " +
		m.theme.Yellow.Render(label) + parts.roleStyle.Render(parts.role) +
		parts.lineStyle.Render(body)
}

func padDisplay(text string, width int) string {
	gap := width - lipgloss.Width(text)
	if gap <= 0 {
		return text
	}
	return text + strings.Repeat(" ", gap)
}

// treeTimeBefore 按真实时间比较条目；解析失败时退回字符串比较。
func treeTimeBefore(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	if errA == nil && errB == nil {
		return ta.Before(tb)
	}
	return a < b
}

func treeLabelTime(timestamp string) string {
	parsed, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return timestamp
	}
	return parsed.Local().Format("01-02 15:04")
}

func (m *Model) treeHints() string {
	return "↑↓ move · ←→ page · ctrl+←→ fold · ctrl+x copy · shift+l label · shift+t time · ctrl+d/t/u/l/a filter · ctrl+o cycle"
}

// treeView 返回整屏内容：标题区、树列表，以及紧跟列表的 (当前位置/总数)。
func (m *Model) treeView(height int) []string {
	p := m.tree
	if p == nil {
		return nil
	}
	width := m.width
	if width <= 0 {
		width = 80
	}
	rule := m.theme.Border.Render(strings.Repeat("─", max(8, width)))

	lines := []string{
		rule,
		" " + m.theme.Text.Render("Session Tree"),
		m.theme.Dim.Render(truncateDisplay(m.treeHints(), width)),
	}
	if p.labelEdit != nil {
		lines = append(lines, m.theme.Yellow.Render("Label: ")+p.labelEdit.value+m.theme.Accent.Render("▌")+
			m.theme.Dim.Render("  Enter 保存 · Esc 取消"))
	} else {
		lines = append(lines, m.theme.Muted.Render("Type to search: ")+p.query+m.theme.Accent.Render("▌"))
	}
	lines = append(lines, rule)

	listHeight := height - len(lines) - 1
	if listHeight < 1 {
		listHeight = 1
	}
	p.pageSize = listHeight

	if len(p.nodes) == 0 {
		lines = append(lines, m.theme.Dim.Render("  No entries found"))
		lines = append(lines, m.theme.Dim.Render("(0/0)"))
		return lines
	}

	start := max(0, min(p.index-listHeight/2, len(p.nodes)-listHeight))
	end := min(start+listHeight, len(p.nodes))
	for i := start; i < end; i++ {
		lines = append(lines, m.treeRow(p.nodes[i], i == p.index))
	}

	status := "(" + strconv.Itoa(p.index+1) + "/" + strconv.Itoa(len(p.nodes)) + ")"
	if p.filter != treeFilterDefault {
		status += "  [" + p.filterLabel() + "]"
	}
	lines = append(lines, m.theme.Dim.Render(status))
	return lines
}
