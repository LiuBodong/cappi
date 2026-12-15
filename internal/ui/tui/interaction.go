package tui

import (
	"strings"

	"charm.land/bubbletea/v2"
)

type blockRange struct {
	start, end int
	kind       blockKind
	block      *block
}

// queueInput 在运行中把输入排进 steering 或 follow-up 队列。
func (m *Model) queueInput(kind string) tea.Cmd {
	if len(m.pendingImages) > 0 {
		m.addWarn("图片不能排队，等本回合结束再发送")
		return nil
	}
	text := strings.TrimSpace(m.editor.Value())
	if text == "" {
		return nil
	}
	var err error
	if kind == "follow-up" {
		err = m.cfg.Agent.EnqueueFollowUp(text)
	} else {
		err = m.cfg.Agent.EnqueueSteering(text)
	}
	if err != nil {
		m.addError(err.Error())
		return nil
	}
	m.queue = m.cfg.Agent.QueueState()
	m.editor.Reset()
	m.paletteIndex = 0
	m.layout()
	return nil
}

func (m *Model) dequeue() {
	text, _, ok := m.cfg.Agent.DequeueLast()
	if !ok {
		m.addWarn("queue is empty")
		return
	}
	m.queue = m.cfg.Agent.QueueState()
	if strings.TrimSpace(m.editor.Value()) != "" {
		m.editor.InsertString("\n" + text)
	} else {
		m.editor.SetValue(text)
	}
	m.editor.MoveToEnd()
	m.layout()
}

func (m *Model) cycleModel(delta int) tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	if len(m.cfg.Models) == 0 {
		m.addWarn("no models")
		return nil
	}
	current := -1
	selector := m.cfg.Model
	if m.cfg.Provider != "" {
		selector = m.cfg.Provider + "/" + m.cfg.Model
	}
	for i, choice := range m.cfg.Models {
		if choice.Selector == selector || (m.cfg.Provider == "" && choice.ID == m.cfg.Model) {
			current = i
			break
		}
	}
	next := 0
	if current >= 0 {
		next = (current + delta + len(m.cfg.Models)) % len(m.cfg.Models)
	} else if delta < 0 {
		next = len(m.cfg.Models) - 1
	}
	return m.switchModel(m.cfg.Models[next].Selector)
}

func (m *Model) cycleThinking() tea.Cmd {
	if m.rejectBusy() {
		return nil
	}
	levels := m.cfg.Agent.AvailableThinkingLevels()
	if len(levels) == 0 {
		return nil
	}
	current := m.cfg.Agent.ThinkingLevel()
	next := levels[0]
	for i, level := range levels {
		if level == current {
			next = levels[(i+1)%len(levels)]
			break
		}
	}
	if err := m.cfg.Agent.SetThinkingLevel(next); err != nil {
		m.addError(err.Error())
		return nil
	}
	m.addNotice("thinking " + next)
	return nil
}

// jumpUser 在用户消息之间滚动；delta 为 -1 / +1。
func (m *Model) jumpUser(delta int) {
	current := m.viewport.YOffset()
	target := -1
	for _, r := range m.ranges {
		if r.kind != blockUser {
			continue
		}
		if delta < 0 && r.start < current {
			target = r.start
		}
		if delta > 0 && r.start > current {
			target = r.start
			break
		}
	}
	if target < 0 {
		if delta > 0 {
			m.viewport.GotoBottom()
		} else {
			m.viewport.GotoTop()
		}
		return
	}
	m.viewport.SetYOffset(target)
}
