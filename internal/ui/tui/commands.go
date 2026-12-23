package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/prompt"
	"github.com/LiuBodong/cappi/internal/session"
)

type compactDoneMsg struct {
	result agent.CompactResult
	err    error
}

// rejectBusy 拒绝在回合运行或后台任务进行期间修改 Agent / session 的命令。
func (m *Model) rejectBusy() bool {
	if m.running {
		m.addWarn("当前回合还在运行，按 Esc 中断")
		return true
	}
	switch m.status {
	case "summarizing branch", "compacting":
		m.addWarn("后台任务还在运行，请稍候")
		return true
	}
	return false
}

func (m *Model) rejectRunningShell() bool {
	if m.hasRunningShell() {
		m.addWarn("shell 命令还在运行，请稍候")
		return true
	}
	return false
}

func (m *Model) commands() []command {
	cmds := []command{
		{name: "help", usage: "/help", desc: "查看命令", run: (*Model).cmdHelp},
		{name: "new", usage: "/new", desc: "开新会话", run: (*Model).cmdNew},
		{name: "clear", usage: "/clear", desc: "/new 的别名", run: (*Model).cmdNew},
		{name: "model", usage: "/model [selector]", desc: "查看或切换模型", run: (*Model).cmdModel},
		{name: "think", usage: "/think [level]", desc: "查看或切换思考等级", run: (*Model).cmdThink},
		{name: "session", usage: "/session", desc: "当前会话信息", run: (*Model).cmdSession},
		{name: "sessions", usage: "/sessions", desc: "列出当前目录的会话", run: (*Model).cmdSessions},
		{name: "resume", usage: "/resume", desc: "恢复一个会话", run: (*Model).cmdResume},
		{name: "tree", usage: "/tree", desc: "显示会话树", run: (*Model).cmdTree},
		{name: "fork", usage: "/fork <id>", desc: "从指定条目开新分支", run: (*Model).cmdFork},
		{name: "compact", usage: "/compact [说明]", desc: "压缩当前上下文", run: (*Model).cmdCompact},
		{name: "mcp", usage: "/mcp [list | enable/disable <服务>]", desc: "查看、启用或停用 MCP 服务", run: (*Model).cmdMCP},
		{name: "skills", usage: "/skills", desc: "列出已加载技能", run: (*Model).cmdSkills},
		{name: "reload", usage: "/reload", desc: "重载配置、提示词、技能与 MCP", run: (*Model).cmdReload},
		{name: "name", usage: "/name [name]", desc: "查看或设置会话名", run: (*Model).cmdName},
		{name: "copy", usage: "/copy", desc: "复制最后一条回复", run: (*Model).cmdCopy},
		{name: "settings", usage: "/settings", desc: "打开设置面板", run: (*Model).cmdSettings},
		{name: "export", usage: "/export [path]", desc: "导出 HTML 或 JSONL", run: (*Model).cmdExport},
		{name: "import", usage: "/import <path>", desc: "导入会话文件", run: (*Model).cmdImport},
		{name: "clone", usage: "/clone", desc: "复制当前会话为新会话", run: (*Model).cmdClone},
		{name: "hotkeys", usage: "/hotkeys", desc: "键盘快捷键", run: (*Model).cmdHotkeys},
		{name: "quit", usage: "/quit", desc: "退出", run: (*Model).cmdQuit},
		{name: "exit", usage: "/exit", desc: "/quit 的别名", run: (*Model).cmdQuit},
	}
	for _, skill := range m.cfg.Skills {
		skill := skill
		cmds = append(cmds, command{
			name:  "skill:" + skill.Name,
			usage: "/skill:" + skill.Name + " [说明]",
			desc:  skill.Description,
			run:   func(m *Model, args string) tea.Cmd { return m.runSkill(skill, args) },
		})
	}
	return cmds
}

func (m *Model) cmdHelp(string) tea.Cmd {
	var b strings.Builder
	b.WriteString(m.theme.Accent.Bold(true).Render("命令"))
	b.WriteString("\n")
	for _, cmd := range m.commands() {
		b.WriteString(fmt.Sprintf("%-24s ", cmd.usage))
		b.WriteString(m.theme.Dim.Render(cmd.desc))
		b.WriteString("\n")
	}
	m.addInfo(b.String())
	return nil
}

func (m *Model) cmdNew(string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	if err := m.cfg.Agent.Reset(); err != nil {
		m.addError(err.Error())
		return nil
	}
	m.blocks = nil
	m.queue = m.cfg.Agent.QueueState()
	m.current = nil
	m.historyBuf = ""
	m.lastAssistant = ""
	m.pendingImages = nil
	m.shell.pending = nil
	m.viewport.SetContent("")
	m.rebuildHistory()
	m.addNotice("new conversation")
	return nil
}

func (m *Model) cmdModel(args string) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	if args != "" {
		return m.switchModel(args)
	}
	if len(m.cfg.Models) == 0 {
		m.addWarn("no models")
		return nil
	}
	current := m.cfg.Model
	if m.cfg.Provider != "" {
		current = m.cfg.Provider + "/" + m.cfg.Model
	}
	items := make([]pickerItem, 0, len(m.cfg.Models))
	for _, choice := range m.cfg.Models {
		items = append(items, pickerItem{
			label:   choice.Selector,
			desc:    choice.Name,
			current: choice.Selector == current,
			value:   choice.Selector,
		})
	}
	p := newPicker("选择模型", items, func(m *Model, item pickerItem) tea.Cmd {
		return m.switchModel(item.value.(string))
	})
	p.hint = "ctrl+s 设为默认"
	p.selectCurrent()
	p.onKey = func(m *Model, key string) (bool, tea.Cmd) {
		if key != "ctrl+s" {
			return false, nil
		}
		if len(p.filtered) == 0 {
			return true, nil
		}
		selector := p.filtered[p.index].value.(string)
		m.picker = nil
		if m.rejectBusy() {
			return true, nil
		}
		if _, err := m.applyModel(selector); err != nil {
			m.addError(err.Error())
			return true, nil
		}
		if m.cfg.SetDefaultModel == nil {
			m.addWarn("默认模型不可用")
			return true, nil
		}
		if err := m.cfg.SetDefaultModel(selector); err != nil {
			m.addError("保存默认模型失败: " + err.Error())
			return true, nil
		}
		m.addSuccess("默认模型 " + selector)
		return true, nil
	}
	m.picker = p
	return nil
}

func (m *Model) switchModel(selector string) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	info, err := m.applyModel(selector)
	if err != nil {
		m.addError(err.Error())
		return nil
	}
	m.addSuccess("model " + info.Label)
	return nil
}

func (m *Model) applyModel(selector string) (ModelInfo, error) {
	if m.cfg.SwitchModel == nil {
		return ModelInfo{}, errors.New("model switching unavailable")
	}
	info, err := m.cfg.SwitchModel(selector)
	if err != nil {
		return ModelInfo{}, err
	}
	m.cfg.Model = info.Label
	m.cfg.Provider = info.Provider
	m.cfg.Cost = info.Cost
	m.cfg.SupportsImages = info.SupportsImages
	if info.ContextWindow > 0 {
		m.cfg.ContextWindow = info.ContextWindow
	}
	return info, nil
}

func (m *Model) cmdThink(args string) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	if args != "" {
		if err := m.cfg.Agent.SetThinkingLevel(args); err != nil {
			m.addError(err.Error())
			return nil
		}
		m.addSuccess("thinking " + args)
		return nil
	}
	current := m.cfg.Agent.ThinkingLevel()
	items := make([]pickerItem, 0)
	for _, level := range m.cfg.Agent.AvailableThinkingLevels() {
		items = append(items, pickerItem{label: level, current: level == current, value: level})
	}
	p := newPicker("思考等级", items, func(m *Model, item pickerItem) tea.Cmd {
		if m.rejectBusy() {
			return nil
		}
		level := item.value.(string)
		if err := m.cfg.Agent.SetThinkingLevel(level); err != nil {
			m.addError(err.Error())
			return nil
		}
		m.addSuccess("thinking " + level)
		return nil
	})
	p.hint = "ctrl+s 设为默认"
	p.selectCurrent()
	p.onKey = func(m *Model, key string) (bool, tea.Cmd) {
		if key != "ctrl+s" {
			return false, nil
		}
		if len(p.filtered) == 0 {
			return true, nil
		}
		level := p.filtered[p.index].value.(string)
		m.picker = nil
		if m.rejectBusy() {
			return true, nil
		}
		if err := m.cfg.Agent.SetThinkingLevel(level); err != nil {
			m.addError(err.Error())
			return true, nil
		}
		if m.cfg.SetDefaultThinking == nil {
			m.addSuccess("thinking " + level)
			return true, nil
		}
		if err := m.cfg.SetDefaultThinking(level); err != nil {
			m.addError("保存默认思考等级失败: " + err.Error())
			return true, nil
		}
		m.addSuccess("默认思考等级 " + level)
		return true, nil
	}
	m.picker = p
	return nil
}

func (m *Model) cmdSession(string) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	label, path, messages := m.cfg.Agent.SessionInfo()
	usage := m.cfg.Agent.Usage()
	if path == "" {
		path = "(none)"
	}
	var b strings.Builder
	b.WriteString(m.theme.Accent.Bold(true).Render("会话"))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("%-6s %s\n", "label", label))
	b.WriteString(fmt.Sprintf("%-6s %s\n", "path", path))
	b.WriteString(fmt.Sprintf("%-6s %d\n", "msgs", messages))
	if usage.Total > 0 {
		b.WriteString(fmt.Sprintf("%-6s input %d  output %d  cache %d  total %d\n",
			"tokens", usage.Input, usage.Output, usage.CacheRead, usage.Total))
	} else {
		b.WriteString(fmt.Sprintf("%-6s unavailable\n", "tokens"))
	}
	m.addInfo(strings.TrimRight(b.String(), "\n"))
	return nil
}

func (m *Model) cmdSessions(string) tea.Cmd {
	infos, err := session.List(m.cfg.Home, m.cfg.Cwd)
	if err != nil {
		m.addError(err.Error())
		return nil
	}
	if len(infos) == 0 {
		m.addWarn("no sessions")
		return nil
	}
	current := m.cfg.Agent.SessionID()
	var b strings.Builder
	b.WriteString(m.theme.Accent.Bold(true).Render("会话"))
	b.WriteString("\n")
	for _, info := range infos {
		marker := " "
		if info.ID == current {
			marker = "*"
		}
		b.WriteString(fmt.Sprintf("%s %s  %d messages  %s\n",
			marker, info.ID, info.Messages, info.Modified.Local().Format("2006-01-02 15:04")))
	}
	m.addInfo(strings.TrimRight(b.String(), "\n"))
	return nil
}

func (m *Model) cmdResume(string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	infos, err := session.List(m.cfg.Home, m.cfg.Cwd)
	if err != nil {
		m.addError(err.Error())
		return nil
	}
	if m.sessionNamedOnly {
		kept := infos[:0]
		for _, info := range infos {
			if info.Name != "" {
				kept = append(kept, info)
			}
		}
		infos = kept
	}
	if m.sessionSort == "name" {
		sort.SliceStable(infos, func(i, j int) bool {
			left, right := infos[i].Name, infos[j].Name
			if left == "" {
				left = infos[i].Label
			}
			if right == "" {
				right = infos[j].Label
			}
			return left < right
		})
	}
	if len(infos) == 0 {
		if m.sessionNamedOnly {
			m.addWarn("no named sessions")
		} else {
			m.addWarn("no sessions")
		}
		return nil
	}
	items := make([]pickerItem, 0, len(infos))
	for _, info := range infos {
		label := info.Name
		if label == "" {
			label = info.ID
		}
		desc := fmt.Sprintf("%d messages · %s · %s", info.Messages, info.Modified.Local().Format("01-02 15:04"), truncate(info.Path, 56))
		if info.Name != "" {
			desc = info.ID + " · " + desc
		}
		items = append(items, pickerItem{
			label:    label,
			desc:     desc,
			keywords: info.ID + " " + info.Name + " " + info.Path,
			value:    info,
		})
	}
	p := newPicker("恢复会话", items, func(m *Model, item pickerItem) tea.Cmd {
		info := item.value.(session.Info)
		if info.ID == m.cfg.Agent.SessionID() {
			m.addNotice("already on this session")
			return nil
		}
		sess, err := session.Open(info.Path, m.cfg.Cwd)
		if err != nil {
			m.addError(err.Error())
			return nil
		}
		m.cfg.Agent.AttachSession(sess)
		m.blocks = nil
		m.queue = m.cfg.Agent.QueueState()
		m.current = nil
		m.historyBuf = ""
		m.lastAssistant = ""
		m.reseed()
		m.addSuccess("resumed " + info.ID)
		return nil
	})
	p.onKey = func(m *Model, key string) (bool, tea.Cmd) {
		switch key {
		case "ctrl+s":
			if m.sessionSort == "modified" {
				m.sessionSort = "name"
			} else {
				m.sessionSort = "modified"
			}
			m.picker = nil
			return true, m.cmdResume("")
		case "ctrl+f":
			m.sessionNamedOnly = !m.sessionNamedOnly
			m.picker = nil
			return true, m.cmdResume("")
		case "ctrl+r":
			if len(p.filtered) == 0 {
				return true, nil
			}
			info := p.filtered[p.index].value.(session.Info)
			m.picker = nil
			m.openPrompt("重命名会话", info.Name, func(name string) tea.Cmd {
				if name == "" {
					return m.cmdResume("")
				}
				var err error
				if info.ID == m.cfg.Agent.SessionID() {
					err = m.cfg.Agent.SetSessionName(name)
				} else {
					err = session.SetName(info.Path, name)
				}
				if err != nil {
					m.addError("rename: " + err.Error())
					return nil
				}
				m.addSuccess("renamed " + info.ID + " → " + name)
				return m.cmdResume("")
			})
			return true, nil
		}
		return false, nil
	}
	p.onDelete = func(m *Model, item pickerItem) tea.Cmd {
		return m.confirmDeleteSession(item.value.(session.Info))
	}
	m.picker = p
	return nil
}

func (m *Model) confirmDeleteSession(info session.Info) tea.Cmd {
	label := info.Name
	if label == "" {
		label = info.ID
	}
	if info.ID == m.cfg.Agent.SessionID() {
		m.addWarn("cannot delete the current session")
		return nil
	}
	items := []pickerItem{
		{label: "Cancel", desc: "保留这个会话", value: false},
		{label: "Delete", desc: info.Path, value: true},
	}
	m.picker = newPicker("删除会话 "+label+"?", items, func(m *Model, item pickerItem) tea.Cmd {
		if !item.value.(bool) {
			m.picker = nil
			return m.cmdResume("")
		}
		var err error
		if trash, lookErr := exec.LookPath("trash"); lookErr == nil {
			err = exec.Command(trash, info.Path).Run()
		} else {
			err = os.Remove(info.Path)
		}
		if err != nil {
			m.addError("delete: " + err.Error())
			return nil
		}
		m.addSuccess("deleted " + label)
		m.picker = nil
		return m.cmdResume("")
	})
	return nil
}

func shortID(id string) string {
	runes := []rune(id)
	if len(runes) > 8 {
		return string(runes[:8])
	}
	return id
}

func (m *Model) cmdTree(string) tea.Cmd {
	return m.openTree()
}

// performTreeRewind 从对话树回退。若目标是一条用户消息，leaf 移到它之前，
// 并把原文放回输入框，方便直接编辑后重新发送（与 pi 的 /tree 行为一致）。
func (m *Model) performTreeRewind(entryID string) tea.Cmd {
	entries, _ := m.cfg.Agent.Tree()
	var target *session.Entry
	for i := range entries {
		if entries[i].ID == entryID {
			target = &entries[i]
			break
		}
	}
	before := target != nil && target.Type == session.EntryMessage &&
		target.Message != nil && target.Message.Role == ai.RoleUser &&
		strings.TrimSpace(target.Message.Text()) != ""
	editor := ""
	if before {
		editor = target.Message.Text()
	}
	if m.cfg.BranchSummary.Enabled && !m.cfg.BranchSummary.SkipPrompt {
		return m.confirmTreeRewind(entryID, before, editor)
	}
	return m.applyTreeRewind(entryID, before, editor)
}

// confirmTreeRewind 询问是否把离开的分支压缩成摘要；默认不调用模型。
func (m *Model) confirmTreeRewind(entry string, before bool, editor string) tea.Cmd {
	items := []pickerItem{
		{label: "No", desc: "直接切换分支", value: false},
		{label: "Yes", desc: "先把离开的分支压缩成摘要", value: true},
	}
	m.picker = newPicker("总结离开的分支?", items, func(m *Model, item pickerItem) tea.Cmd {
		if !item.value.(bool) {
			return m.applyTreeRewind(entry, before, editor)
		}
		m.status = "summarizing branch"
		m.finishCurrent()
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			var summary string
			var err error
			if before {
				summary, err = m.cfg.Agent.ForkBeforeSummary(ctx, entry, "")
			} else {
				summary, err = m.cfg.Agent.ForkSummary(ctx, entry, "")
			}
			return forkSummaryDoneMsg{entry: entry, summary: summary, err: err, editor: editor, before: before}
		}
	})
	return nil
}

// applyTreeRewind 移动 leaf 并重建转写区；before 为真时把原文放回输入框。
func (m *Model) applyTreeRewind(entryID string, before bool, editor string) tea.Cmd {
	var err error
	if before {
		err = m.cfg.Agent.ForkBefore(entryID)
	} else {
		err = m.cfg.Agent.Fork(entryID)
	}
	if err != nil {
		m.addError(err.Error())
		return nil
	}
	m.blocks = nil
	m.queue = m.cfg.Agent.QueueState()
	m.current = nil
	m.historyBuf = ""
	m.lastAssistant = ""
	m.reseed()
	if before {
		m.editor.SetValue(editor)
		m.addSuccess("已回退到该消息之前，可直接编辑并重新发送")
	} else {
		m.addSuccess("已切换分支")
	}
	m.paletteIndex = 0
	m.layout()
	return nil
}

type forkSummaryDoneMsg struct {
	entry   string
	summary string
	err     error
	editor  string
	before  bool
}

func (m *Model) cmdFork(args string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		m.addWarn("usage: /fork <entry-id> [说明]")
		return nil
	}
	entry := fields[0]
	note := strings.TrimSpace(strings.TrimPrefix(args, entry))
	if m.cfg.BranchSummary.Enabled && !m.cfg.BranchSummary.SkipPrompt {
		return m.confirmForkWithSummary(entry, note)
	}
	return m.performFork(entry)
}

// confirmForkWithSummary 在回退前询问是否总结离开的分支，默认不调用 LLM。
func (m *Model) confirmForkWithSummary(entry, note string) tea.Cmd {
	items := []pickerItem{
		{label: "No", desc: "直接切换分支", value: false},
		{label: "Yes", desc: "先把离开的分支压缩成摘要", value: true},
	}
	m.picker = newPicker("总结离开的分支?", items, func(m *Model, item pickerItem) tea.Cmd {
		if !item.value.(bool) {
			return m.performFork(entry)
		}
		return m.startForkSummary(entry, note)
	})
	return nil
}

func (m *Model) performFork(entry string) tea.Cmd {
	if err := m.cfg.Agent.Fork(entry); err != nil {
		m.addError(err.Error())
		return nil
	}
	m.blocks = nil
	m.queue = m.cfg.Agent.QueueState()
	m.current = nil
	m.historyBuf = ""
	m.lastAssistant = ""
	m.reseed()
	m.addSuccess(fmt.Sprintf("forked at %s (%d messages)", entry, len(m.cfg.Agent.Messages())))
	return nil
}

func (m *Model) startForkSummary(entry, note string) tea.Cmd {
	m.status = "summarizing branch"
	m.finishCurrent()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		summary, err := m.cfg.Agent.ForkSummary(ctx, entry, note)
		return forkSummaryDoneMsg{entry: entry, summary: summary, err: err}
	}
}

func (m *Model) cmdCompact(note string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	m.status = "compacting"
	return compactCmd(m.cfg.Agent, note)
}

func (m *Model) cmdMCP(args string) tea.Cmd {
	fields := strings.Fields(args)
	if len(fields) == 2 && (fields[0] == "enable" || fields[0] == "disable") {
		return m.setMCPEnabled(fields[1], fields[0] == "enable")
	}
	if len(fields) == 1 && fields[0] == "list" {
		m.addInfo(m.cfg.MCP.Status())
		return nil
	}
	if len(fields) != 0 {
		m.addWarn("用法：/mcp [list | enable <服务> | disable <服务>]")
		return nil
	}
	if m.rejectBusy() {
		return nil
	}
	servers := m.cfg.MCP.Servers()
	if len(servers) == 0 {
		m.addInfo(m.cfg.MCP.Status())
		return nil
	}
	var items []pickerItem
	for _, s := range servers {
		items = append(items, pickerItem{label: s.Name, desc: s.State + "  " + s.Source, value: s.Enabled})
	}
	p := newPicker("MCP 服务", items, func(m *Model, item pickerItem) tea.Cmd {
		return m.setMCPEnabled(item.label, !item.value.(bool))
	})
	p.hint = "Enter 启用/停用 · Esc 返回"
	m.picker = p
	return nil
}

func (m *Model) setMCPEnabled(name string, enabled bool) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	if m.cfg.SetMCPEnabled == nil {
		m.addWarn("MCP 未启用")
	} else if err := m.cfg.SetMCPEnabled(name, enabled); err != nil {
		m.addError(err.Error())
	} else if enabled {
		m.addSuccess("已启用 MCP 服务 " + name)
	} else {
		m.addSuccess("已停用 MCP 服务 " + name)
	}
	return nil
}

func (m *Model) cmdSkills(string) tea.Cmd {
	if len(m.cfg.Skills) == 0 {
		m.addWarn("no skills (~/.agents/skills 或项目 .agents/skills)")
		return nil
	}
	var b strings.Builder
	b.WriteString(m.theme.Accent.Bold(true).Render("技能"))
	b.WriteString("\n")
	for _, skill := range m.cfg.Skills {
		b.WriteString("/skill:" + skill.Name + "\n")
		b.WriteString(m.theme.Dim.Render("  "+skill.Description) + "\n")
		b.WriteString(m.theme.Dim.Render("  "+skill.Path) + "\n")
	}
	m.addInfo(strings.TrimRight(b.String(), "\n"))
	return nil
}

func (m *Model) cmdReload(string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	if m.cfg.Reload == nil {
		m.addWarn("reload unavailable")
		return nil
	}
	m.applyReload(m.cfg.Reload())
	return nil
}

func (m *Model) applyReload(result ReloadResult) {
	m.cfg.Skills = result.Skills
	m.cfg.Agents = result.Agents
	m.cfg.Models = result.Models
	m.cfg.BranchSummary = result.BranchSummary
	m.cfg.MCP = result.MCP
	if result.Keymap != nil {
		m.keymap = result.Keymap
	}
	if result.Model != nil {
		m.cfg.Model = result.Model.Label
		m.cfg.Provider = result.Model.Provider
		m.cfg.Cost = result.Model.Cost
		m.cfg.SupportsImages = result.Model.SupportsImages
		if result.Model.ContextWindow > 0 {
			m.cfg.ContextWindow = result.Model.ContextWindow
		}
	}
	m.cfg.UI = result.UI
	m.ui = result.UI
	m.hideThinking = result.UI.HideThinking
	m.glyphs = resolveGlyphs(result.UI.Icons.Mode)
	m.invalidateThinkingRenders()
	m.applyEditorTheme()
	m.layout()
	m.rebuildHistory()
	m.paletteIndex = 0

	summary := []string{"config", "models", "tui", "keybindings"}
	summary = append(summary,
		fmt.Sprintf("%d context files", len(result.Agents)),
		fmt.Sprintf("%d skills", len(result.Skills)))
	if result.MCP != nil {
		summary = append(summary, fmt.Sprintf("%d MCP servers", len(result.MCP.Servers())))
	}
	m.addSuccess("reloaded: " + strings.Join(summary, ", "))
	for _, warning := range result.Warnings {
		m.addWarn(warning)
	}
}

func (m *Model) cmdName(args string) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	if args == "" {
		name := m.cfg.Agent.SessionName()
		if name == "" {
			m.addWarn("session has no name")
		} else {
			m.addSuccess("session name: " + name)
		}
		return nil
	}
	if err := m.cfg.Agent.SetSessionName(args); err != nil {
		m.addError(err.Error())
		return nil
	}
	m.addSuccess("session name: " + args)
	return nil
}

func (m *Model) cmdCopy(string) tea.Cmd {
	if m.lastAssistant == "" {
		m.addWarn("nothing to copy")
		return nil
	}
	m.addSuccess(fmt.Sprintf("copied %d characters", len([]rune(m.lastAssistant))))
	return tea.SetClipboard(m.lastAssistant)
}

func (m *Model) cmdSettings(string) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	m.openSettings()
	return nil
}

func (m *Model) cmdHotkeys(string) tea.Cmd {
	lines := []string{m.theme.Accent.Bold(true).Render("快捷键")}
	for _, row := range m.keymap.Lines() {
		lines = append(lines, fmt.Sprintf("%-22s %s", row[0], m.theme.Dim.Render(row[1])))
	}
	lines = append(lines, m.theme.Dim.Render("自定义：~/.cappi/keybindings.json（action → 键或键数组，空数组禁用）"))
	m.addInfo(strings.Join(lines, "\n"))
	return nil
}

func (m *Model) cmdExport(args string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	// SessionInfo 会等待运行中的回合完全收尾，避免和中断消息的落盘交叉。
	_, src, _ := m.cfg.Agent.SessionInfo()
	if src == "" {
		m.addWarn("no session to export")
		return nil
	}
	header, entries, err := session.ReadEntries(src)
	if err != nil {
		m.addError("export: " + err.Error())
		return nil
	}
	args = strings.TrimSpace(args)
	jsonl := false
	if strings.HasPrefix(args, "--jsonl") {
		jsonl = true
		args = strings.TrimSpace(strings.TrimPrefix(args, "--jsonl"))
	}
	path := args
	if path == "" {
		name := "cappi-" + shortExportID(header.ID)
		if jsonl {
			name += ".jsonl"
		} else {
			name += ".html"
		}
		path = filepath.Join(m.cfg.Cwd, name)
	}
	if strings.HasSuffix(strings.ToLower(path), ".jsonl") {
		jsonl = true
	}
	if jsonl {
		err = session.ExportJSONL(path, header, entries)
	} else {
		err = session.ExportHTML(path, header, entries)
	}
	if err != nil {
		m.addError("export: " + err.Error())
		return nil
	}
	m.addSuccess("exported " + path)
	return nil
}

func shortExportID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (m *Model) cmdImport(args string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	path := strings.TrimSpace(args)
	if path == "" {
		m.addWarn("usage: /import <path>")
		return nil
	}
	header, _, err := session.ReadEntries(path)
	if err != nil {
		m.addError("import: " + err.Error())
		return nil
	}
	if header.Cwd != m.cfg.Cwd {
		if _, err := os.Stat(header.Cwd); err != nil {
			items := []pickerItem{
				{label: "Continue", desc: "保留会话 ID，使用当前目录继续", value: session.ImportContinue},
				{label: "Fork", desc: "复制为新会话 ID，使用当前目录", value: session.ImportFork},
				{label: "Cancel", desc: "不导入", value: nil},
			}
			m.picker = newPicker("原目录不可用（"+header.Cwd+"）", items, func(m *Model, item pickerItem) tea.Cmd {
				mode, _ := item.value.(session.ImportMode)
				if item.value == nil {
					m.addNotice("import cancelled")
					return nil
				}
				return m.finishImport(path, mode)
			})
			return nil
		}
	}
	return m.finishImport(path, session.ImportContinue)
}

func (m *Model) finishImport(path string, mode session.ImportMode) tea.Cmd {
	sess, err := session.Import(m.cfg.Home, m.cfg.Cwd, path, mode)
	if err != nil {
		m.addError("import: " + err.Error())
		return nil
	}
	m.cfg.Agent.AttachSession(sess)
	m.blocks = nil
	m.queue = m.cfg.Agent.QueueState()
	m.current = nil
	m.historyBuf = ""
	m.lastAssistant = ""
	m.reseed()
	m.addSuccess("imported " + sess.ID())
	return nil
}

func (m *Model) cmdClone(string) tea.Cmd {
	if m.rejectBusy() || m.rejectRunningShell() {
		return nil
	}
	entries := m.cfg.Agent.PathEntries()
	if m.cfg.Agent.SessionPath() == "" && len(entries) == 0 {
		m.addWarn("no session to clone")
		return nil
	}
	sess, err := session.CloneEntries(m.cfg.Home, m.cfg.Cwd, entries)
	if err != nil {
		m.addError("clone: " + err.Error())
		return nil
	}
	m.cfg.Agent.AttachSession(sess)
	m.blocks = nil
	m.queue = m.cfg.Agent.QueueState()
	m.current = nil
	m.historyBuf = ""
	m.lastAssistant = ""
	m.reseed()
	m.addSuccess("cloned to " + sess.ID())
	return nil
}

func (m *Model) cmdQuit(string) tea.Cmd {
	if m.cancel != nil {
		m.cancel()
	}
	return tea.Quit
}

func (m *Model) runSkill(skill prompt.Skill, args string) tea.Cmd {
	data, err := os.ReadFile(skill.Path)
	if err != nil {
		m.addError("skill: " + err.Error())
		return nil
	}
	promptText := fmt.Sprintf(
		"The user explicitly invoked the skill %q. Follow its instructions for this request.\n\n<skill name=%q location=%q>\n%s\n</skill>",
		skill.Name, skill.Name, skill.Path, strings.TrimSpace(string(data)))
	if args != "" {
		promptText += "\n\nUser request:\n" + args
	}
	display := args
	if display == "" {
		display = "(技能已加载)"
	}
	return m.submitDisplay(promptText, display, "skill:"+skill.Name)
}

func compactCmd(ag *agent.Agent, note string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		result, err := ag.Compact(ctx, note)
		return compactDoneMsg{result: result, err: err}
	}
}

func entryLabel(entry session.Entry) string {
	switch entry.Type {
	case session.EntryMessage:
		if entry.Message == nil {
			return "message"
		}
		role := string(entry.Message.Role)
		if text := entry.Message.Text(); text != "" {
			return role + ": " + truncate(firstLine(text), 60)
		}
		if calls := entry.Message.ToolCalls(); len(calls) > 0 {
			return role + ": [tool calls]"
		}
		if len(entry.Message.Images()) > 0 {
			return role + ": [image]"
		}
		return role
	case session.EntryCompaction:
		return "[compaction] " + truncate(firstLine(entry.Summary), 60)
	case session.EntryBranchSummary:
		return "[branch summary] " + truncate(firstLine(entry.Summary), 60)
	case session.EntryModelChange:
		return "[model] " + entry.Provider + "/" + entry.Model
	case session.EntrySessionInfo:
		return "[session] " + entry.Name
	default:
		return string(entry.Type)
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
