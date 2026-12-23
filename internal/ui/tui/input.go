package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

// trackEscape 记录一次 Esc。canDouble 表示当前没有需要取消的内容；
// 返回 true 表示在窗口内命中第二次 Esc。
func (m *Model) trackEscape(now time.Time, canDouble bool) bool {
	if !canDouble {
		m.lastEscape = time.Time{}
		return false
	}
	if !m.lastEscape.IsZero() && now.Sub(m.lastEscape) < doubleEscapeWindow {
		m.lastEscape = time.Time{}
		return true
	}
	m.lastEscape = now
	return false
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		if msg.IsRepeat {
			return m, nil
		}
		now := time.Now()
		if now.Before(m.quitConfirmUntil) {
			return m, tea.Quit
		}
		m.quitConfirmUntil = now.Add(quitConfirmWindow)
		m.lastEscape = time.Time{}
	} else {
		m.quitConfirmUntil = time.Time{}
	}

	if m.tree != nil {
		return m, m.tree.handleKey(m, msg)
	}
	items := m.paletteItems()
	paletteOpen := len(items) > 0

	doubleEsc := false
	if key == "esc" {
		action, bound := m.keymap.Action(key)
		canDouble := bound && action == ActionCancel &&
			m.settings == nil && !m.search.active && m.prompt == nil && m.picker == nil && m.tree == nil &&
			!paletteOpen && !m.running &&
			strings.TrimSpace(m.editor.Value()) == "" && len(m.pendingImages) == 0
		doubleEsc = m.trackEscape(time.Now(), canDouble)
	}

	if m.settings != nil {
		return m, m.handleSettingsKey(msg)
	}
	if m.search.active {
		return m, m.handleSearchKey(msg)
	}
	if m.prompt != nil {
		return m, m.handlePromptKey(msg)
	}
	if m.picker != nil {
		cmd := m.picker.handleKey(m, msg)
		m.layout()
		return m, cmd
	}
	if m.shell.completion.active {
		switch key {
		case "up":
			m.moveShellCompletion(-1)
			return m, nil
		case "down":
			m.moveShellCompletion(1)
			return m, nil
		case "esc":
			m.closeShellCompletion()
			return m, nil
		}
		if action, bound := m.keymap.Action(key); bound && (action == ActionCompletion || action == ActionSend) {
			m.applyShellCompletion()
			return m, nil
		}
		m.closeShellCompletion()
	}

	if doubleEsc {
		m.paletteIndex = 0
		return m, m.openTree()
	}

	if key == "ctrl+c" {
		if m.running {
			m.interrupt()
			return m, nil
		}
		if m.hasRunningShell() {
			m.cancelShell()
			return m, nil
		}
		if len(m.pendingImages) > 0 {
			m.pendingImages = nil
			m.layout()
			return m, nil
		}
		if m.editor.Value() != "" {
			m.editor.Reset()
			m.paletteIndex = 0
			m.layout()
		}
		return m, nil
	}

	// 命令面板打开时，上下键优先导航面板。
	if paletteOpen {
		switch key {
		case "up":
			if m.paletteIndex > 0 {
				m.paletteIndex--
			}
			return m, nil
		case "down":
			if m.paletteIndex < len(items)-1 {
				m.paletteIndex++
			}
			return m, nil
		}
	}

	action, bound := m.keymap.Action(key)
	if bound {
		switch action {
		case ActionSend:
			if paletteOpen {
				item := items[clampInt(m.paletteIndex, 0, len(items)-1)]
				if item.complete {
					m.editor.SetValue(item.value)
					m.editor.MoveToEnd()
					m.paletteIndex = 0
					m.layout()
					return m, nil
				}
				m.editor.Reset()
				m.paletteIndex = 0
				cmd := m.executeInput(item.value)
				m.layout()
				return m, cmd
			}
			if cmd, ok := m.trySubmitShell(); ok {
				return m, cmd
			}
			if m.running {
				return m, m.queueInput("")
			}
			value := strings.TrimSpace(m.editor.Value())
			if value == "" {
				if len(m.pendingImages) == 0 {
					return m, nil
				}
				m.editor.Reset()
				cmd := m.submitDisplay("", "", "")
				m.layout()
				return m, cmd
			}
			m.editor.Reset()
			cmd := m.executeInput(value)
			m.layout()
			return m, cmd
		case ActionNewline:
			if !paletteOpen {
				m.editor.InsertString("\n")
				m.layout()
				return m, nil
			}
		case ActionCompletion:
			if paletteOpen {
				item := items[clampInt(m.paletteIndex, 0, len(items)-1)]
				m.editor.SetValue(item.value)
				if !item.arg && !item.complete {
					m.editor.InsertString(" ")
				}
				m.paletteIndex = 0
				m.layout()
				return m, nil
			}
			m.completeShell()
			return m, nil
		case ActionCancel:
			if paletteOpen {
				m.editor.SetValue("")
				m.paletteIndex = 0
				m.layout()
				return m, nil
			}
			if m.running {
				m.interrupt()
				return m, nil
			}
			if m.hasRunningShell() {
				m.cancelShell()
				return m, nil
			}
			m.editor.Reset()
			m.pendingImages = nil
			m.layout()
			return m, nil
		case ActionHistoryPrev:
			// 多行输入时优先移动光标，到第一行再翻历史。
			if m.editor.LineCount() > 1 && m.editor.Line() > 0 {
				break
			}
			m.recallHistory(-1)
			return m, nil
		case ActionHistoryNext:
			if m.editor.LineCount() > 1 && m.editor.Line() < m.editor.LineCount()-1 {
				break
			}
			m.recallHistory(1)
			return m, nil
		case ActionPageUp, ActionPageDown:
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(msg)
			return m, cmd
		case ActionExpandTools:
			m.expanded = !m.expanded
			m.rebuildHistory()
			return m, nil
		case ActionModelPicker:
			return m, m.cmdModel("")
		case ActionModelNext:
			return m, m.cycleModel(1)
		case ActionModelPrev:
			return m, m.cycleModel(-1)
		case ActionThinkingCycle:
			return m, m.cycleThinking()
		case ActionThinkingToggle:
			m.hideThinking = !m.hideThinking
			// 与设置面板保持同步，下次保存任何设置时按当前状态写盘。
			m.ui.HideThinking = m.hideThinking
			m.rebuildHistory()
			return m, nil
		case ActionExternalEditor:
			return m, m.externalEditor()
		case ActionCopyLast:
			return m, m.cmdCopy("")
		case ActionPasteImage:
			return m, m.pasteImage()
		case ActionFollowUp:
			if cmd, ok := m.trySubmitShell(); ok {
				return m, cmd
			}
			if m.running {
				return m, m.queueInput("follow-up")
			}
			return m, nil
		case ActionDequeue:
			m.dequeue()
			return m, nil
		case ActionQuit:
			if strings.TrimSpace(m.editor.Value()) == "" && !m.running {
				return m, tea.Quit
			}
		case ActionSuspend:
			return m, func() tea.Msg { return tea.Suspend() }
		case ActionSearch:
			m.openSearch()
			return m, nil
		case ActionPrevUser:
			m.jumpUser(-1)
			return m, nil
		case ActionNextUser:
			m.jumpUser(1)
			return m, nil
		}
	}

	before := m.editor.Value()
	var cmd tea.Cmd
	m.editor, cmd = m.editor.Update(msg)
	if m.editor.Value() != before {
		m.paletteIndex = 0
		m.shell.completion = shellCompletion{}
		m.layout()
	}
	return m, cmd
}

func (m *Model) recallHistory(direction int) {
	if len(m.history) == 0 {
		return
	}
	if m.historyIndex == -1 {
		if direction < 0 {
			m.historyIndex = len(m.history) - 1
		} else {
			return
		}
	} else if direction < 0 && m.historyIndex == 0 {
		// 已到第一条，继续向上不再重新载入，避免光标被重置回末尾。
		return
	} else {
		m.historyIndex += direction
		if m.historyIndex >= len(m.history) {
			m.historyIndex = -1
			m.editor.Reset()
			m.layout()
			return
		}
	}
	m.editor.SetValue(m.history[m.historyIndex])
	m.editor.MoveToEnd()
	m.layout()
}

func (m *Model) executeInput(input string) tea.Cmd {
	if strings.HasPrefix(strings.TrimSpace(input), "/") {
		name, args := splitCommand(input)
		for _, cmd := range m.commands() {
			if cmd.name == name {
				return cmd.run(m, args)
			}
		}
	}
	return m.submit(input, "")
}

func splitCommand(input string) (name, args string) {
	body := strings.TrimPrefix(strings.TrimSpace(input), "/")
	if i := strings.IndexAny(body, " \t"); i >= 0 {
		return body[:i], strings.TrimSpace(body[i+1:])
	}
	return body, ""
}

func (m *Model) submit(text, skill string) tea.Cmd {
	return m.submitDisplay(text, text, skill)
}

func (m *Model) submitDisplay(text, display, skill string) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	m.selection = selectionState{}
	m.finishCurrent()
	display = m.userDisplay(display)
	m.addFinal(&block{kind: blockUser, text: display, skill: skill})
	m.history = append(m.history, display)
	if len(m.history) > 100 {
		m.history = m.history[len(m.history)-100:]
	}
	m.historyIndex = -1
	m.lastAssistant = ""
	m.running = true
	m.status = "working"
	m.phase = "waiting"
	m.runStart = time.Now()
	m.firstTurn = time.Time{}
	m.turnStart = time.Time{}
	m.genTotal = 0
	m.firstDelta = time.Time{}
	m.lastDelta = time.Time{}
	m.stalls = 0
	m.stallDur = 0
	m.samples = nil
	m.usageStart = m.cfg.Agent.Usage()

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.runSeq++
	run := m.runSeq

	ch := make(chan tea.Msg, 1024)
	m.events = ch
	ag := m.cfg.Agent
	// 事件通道压满时 emit 不能被卡住，否则模型还在输出、ctx 取消也拦不住它。
	ag.SetEmit(func(event agent.Event) {
		select {
		case ch <- agentEventMsg{event: event, run: run}:
		case <-ctx.Done():
		}
	})
	message := m.outgoingMessage(text)
	go func() {
		_, err := ag.RunMessage(ctx, message)
		select {
		case ch <- turnDoneMsg{err: err, run: run}:
		case <-ctx.Done():
		}
		close(ch)
	}()
	return tea.Batch(m.waitEvent(), m.spinner.Tick, animTick(run))
}

// toolRunning 判断是否有正在执行的工具块（需要周期刷新计时和闪烁标记）。
func (m *Model) toolRunning() bool {
	for _, b := range m.blocks {
		if b.kind == blockTool && !b.toolDone {
			return true
		}
	}
	return false
}

func imageLabel(count int) string {
	if count == 1 {
		return "图片"
	}
	return fmt.Sprintf("%d 张图片", count)
}

// userDisplay 在气泡开头标出图片，格式是 <图片>文字。
func (m *Model) userDisplay(text string) string {
	if len(m.pendingImages) == 0 {
		return text
	}
	return "<" + imageLabel(len(m.pendingImages)) + ">" + text
}

// outgoingMessage 合并 @图片路径 与剪贴板图片，发送后清空待发送列表。
func (m *Model) outgoingMessage(text string) ai.Message {
	message := m.userMessage(text)
	if strings.TrimSpace(text) == "" {
		message.Content = nil
	}
	for _, image := range m.pendingImages {
		img := image
		message.Content = append(message.Content, ai.Block{Type: ai.BlockImage, Image: &img})
	}
	m.pendingImages = nil
	return message
}

// userMessage 把 @图片路径 解析成用户消息里的图片块；其他 @文件保持原样交给 read 工具。
func (m *Model) userMessage(text string) ai.Message {
	message := ai.UserMessage(text)
	if !m.cfg.SupportsImages {
		return message
	}
	seen := map[string]bool{}
	for _, field := range strings.Fields(text) {
		if !strings.HasPrefix(field, "@") || len(field) < 2 {
			continue
		}
		path := strings.Trim(field[1:], "\"'")
		if seen[path] {
			continue
		}
		image, err := tools.LoadImage(m.cfg.Cwd, path)
		if err != nil {
			continue
		}
		seen[path] = true
		message.Content = append(message.Content, ai.Block{Type: ai.BlockImage, Image: &image})
	}
	return message
}
