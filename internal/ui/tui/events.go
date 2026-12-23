package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
)

// eventBatchLimit 限制单次消息里携带的事件数，避免一批过大又卡住界面。
const eventBatchLimit = 256

func (m *Model) waitEvent() tea.Cmd {
	ch := m.events
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		batch := []tea.Msg{msg}
		// 模型高速输出思考时，通道里会积压上千条 delta；一次取完，
		// 按键才有机会立刻插进消息循环。
		for len(batch) < eventBatchLimit {
			select {
			case next, ok := <-ch:
				if !ok {
					return agentEventsMsg{msgs: batch}
				}
				batch = append(batch, next)
			default:
				return agentEventsMsg{msgs: batch}
			}
		}
		return agentEventsMsg{msgs: batch}
	}
}

// applyRunMsgs 处理一批运行事件，只在当前回合仍活着时续订事件通道。
func (m *Model) applyRunMsgs(msgs []tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	consumed := false
	for _, item := range msgs {
		switch msg := item.(type) {
		case agentEventMsg:
			if msg.run != m.runSeq {
				continue
			}
			consumed = true
			if extra := m.handleAgentEvent(msg.event); extra != nil {
				cmds = append(cmds, extra)
			}
		case turnDoneMsg:
			if msg.run != m.runSeq {
				continue
			}
			m.applyTurnDone(msg)
			cmds = append(cmds, m.refreshProject(true))
		}
	}
	// 一批只对应一次订阅；残留的旧批次不续订，避免和新一轮的订阅抢事件。
	if consumed && m.running && m.events != nil {
		cmds = append(cmds, m.waitEvent())
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m *Model) applyTurnDone(msg turnDoneMsg) {
	m.finishCurrent()
	if msg.err != nil {
		reason := msg.err.Error()
		if errors.Is(msg.err, context.Canceled) {
			reason = canceledText
		}
		m.finishPendingTools(reason)
	}
	m.running = false
	m.cancel = nil
	m.status = ""
	m.phase = ""
	m.runDur = time.Since(m.runStart)
	m.status = "done"
	m.queue = m.cfg.Agent.QueueState()
	m.flushShellHistory()
	if msg.err != nil {
		m.status = ""
		if errors.Is(msg.err, context.Canceled) {
			m.addInterrupt()
		} else {
			m.addError(msg.err.Error())
		}
	} else if m.ui.Telemetry.Enabled {
		if line := m.telemetryLine(); line != "" {
			m.addFinal(&block{kind: blockTelemetry, text: line})
		}
	}
}

func (m *Model) interrupt() {
	if m.cancel != nil {
		m.cancel()
	}
	if !m.running {
		return
	}
	// 事件通道里可能还压着上千条 thinking delta，等 turnDone 排到队尾才收尾
	// 会让 Esc 看起来没生效。这里立刻结束本回合，并让所有在途事件过期。
	m.runSeq++
	m.events = nil
	m.finishCurrent()
	m.finishPendingTools(canceledText)
	m.running = false
	m.cancel = nil
	m.status = ""
	m.phase = ""
	m.runDur = time.Since(m.runStart)
	// D1：中断丢弃 follow-up；agent 的队列更新事件已随旧代次过期，这里直接同步显示。
	m.queue = m.cfg.Agent.QueueState()
	m.queue.FollowUp = 0
	m.flushShellHistory()
	m.addInterrupt()
}

func (m *Model) handleAgentEvent(event agent.Event) tea.Cmd {
	switch e := event.(type) {
	case agent.TurnStart:
		m.turnStart = time.Now()
		if m.firstTurn.IsZero() {
			m.firstTurn = m.turnStart
		}
	case agent.MessageUpdate:
		m.noteDelta(e.Delta)
		switch e.Delta.Kind {
		case ai.DeltaThinking:
			m.appendThinking(e.Delta.Text)
		case ai.DeltaText:
			m.appendAssistant(e.Delta.Text)
		}
	case agent.MessageEnd:
		if !m.turnStart.IsZero() {
			m.genTotal += time.Since(m.turnStart)
		}
		if text := e.Message.Text(); text != "" {
			m.lastAssistant = text
		}
		m.finishCurrent()
		m.phase = "waiting"
	case agent.ToolStart:
		m.finishCurrent()
		m.phase = "tool " + e.Call.Name
		m.addFinal(&block{
			kind:      blockTool,
			toolID:    e.Call.ID,
			toolName:  e.Call.Name,
			toolArgs:  toolSummary(e.Call),
			toolStats: toolCallStats(e.Call),
			toolRaw:   e.Call.Arguments,
			toolStart: time.Now(),
		})
	case agent.ToolEnd:
		m.finishCurrent()
		m.endTool(e)
		m.phase = "waiting"
		return m.refreshProject(false)
	case agent.Notice:
		m.addWarn(e.Text)
	case agent.QueueUpdate:
		m.queue = e.State
	case agent.UserPrompt:
		text := strings.TrimSpace(e.Message.Text())
		if text == "" && len(e.Message.Images()) > 0 {
			text = "<" + imageLabel(len(e.Message.Images())) + ">"
		}
		if text != "" {
			m.finishCurrent()
			m.addFinal(&block{kind: blockUser, text: text})
			m.history = append(m.history, text)
		}
	case agent.ToolProgress:
		if blk := m.toolBlock(e.CallID); blk != nil {
			blk.toolProgress = e.Text
			m.refreshViewport()
		}
	case agent.AgentEnd:
		m.finishCurrent()
	}
	return nil
}

func (m *Model) toolBlock(id string) *block {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		blk := m.blocks[i]
		if blk.kind == blockTool && blk.toolID == id && !blk.toolDone {
			return blk
		}
	}
	return nil
}

func (m *Model) noteDelta(delta ai.Delta) {
	now := time.Now()
	if m.firstDelta.IsZero() {
		m.firstDelta = now
	}
	if !m.lastDelta.IsZero() {
		if gap := now.Sub(m.lastDelta); gap >= time.Second {
			m.stalls++
			m.stallDur += gap
		}
	}
	m.lastDelta = now
	if tokens := estimateTokens(delta.Text); tokens > 0 {
		m.samples = append(m.samples, deltaSample{at: now, tokens: tokens})
	}
	cutoff := now.Add(-2 * time.Second)
	for len(m.samples) > 0 && m.samples[0].at.Before(cutoff) {
		m.samples = m.samples[1:]
	}
	switch delta.Kind {
	case ai.DeltaThinking:
		m.phase = "thinking"
	case ai.DeltaText:
		m.phase = "writing"
	}
}

// estimateTokens 粗略估算流式增量的 token 数：CJK 按字、其他按 4 字符。
func estimateTokens(text string) float64 {
	if text == "" {
		return 0
	}
	var cjk, other int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r),
			unicode.Is(unicode.Hiragana, r),
			unicode.Is(unicode.Katakana, r),
			unicode.Is(unicode.Hangul, r):
			cjk++
		default:
			other++
		}
	}
	return float64(cjk) + float64(other)/4
}

func (m *Model) liveTPS() float64 {
	if len(m.samples) == 0 {
		return 0
	}
	cutoff := time.Now().Add(-2 * time.Second)
	total := 0.0
	for _, sample := range m.samples {
		if sample.at.After(cutoff) {
			total += sample.tokens
		}
	}
	return total / 2
}

func (m *Model) telemetryLine() string {
	t := m.ui.Telemetry
	usageAfter := m.cfg.Agent.Usage()
	delta := ai.Usage{
		Input:     usageAfter.Input - m.usageStart.Input,
		Output:    usageAfter.Output - m.usageStart.Output,
		CacheRead: usageAfter.CacheRead - m.usageStart.CacheRead,
	}
	if delta.Input < 0 {
		delta.Input = 0
	}
	if delta.Output < 0 {
		delta.Output = 0
	}
	if delta.CacheRead < 0 {
		delta.CacheRead = 0
	}
	if delta.Input == 0 && delta.Output == 0 && m.genTotal == 0 {
		return ""
	}
	var parts []string
	if t.Duration {
		parts = append(parts, formatDuration(time.Since(m.runStart)))
	}
	if t.Tokens && (delta.Input > 0 || delta.Output > 0) {
		parts = append(parts, fmt.Sprintf("%s%s %s%s", m.glyphs.Input, formatTokens(delta.Input), m.glyphs.Output, formatTokens(delta.Output)))
	}
	if t.TPS && delta.Output > 0 && m.genTotal >= time.Second {
		parts = append(parts, m.glyphs.Speed+fmt.Sprintf(" %.0f tok/s", float64(delta.Output)/m.genTotal.Seconds()))
	}
	if t.TTFT && !m.firstTurn.IsZero() && !m.firstDelta.IsZero() {
		parts = append(parts, m.glyphs.Latency+" ttft "+formatDuration(m.firstDelta.Sub(m.firstTurn)))
	}
	if t.Stalls && m.stalls > 0 {
		parts = append(parts, fmt.Sprintf("%s stall %dx/%s", m.glyphs.Stall, m.stalls, formatDuration(m.stallDur)))
	}
	if t.Cost {
		if cost := m.costValue(delta); cost > 0 {
			parts = append(parts, m.glyphs.Cost+" "+formatCost(cost))
		}
	}
	return strings.Join(parts, " · ")
}

func (m *Model) refreshProject(force bool) tea.Cmd {
	if !force && time.Since(m.lastGitSync) < 500*time.Millisecond {
		return nil
	}
	m.lastGitSync = time.Now()
	cwd := m.cfg.Cwd
	return func() tea.Msg {
		return projectStateMsg{state: loadProjectState(cwd)}
	}
}

func (m *Model) appendAssistant(text string) {
	if text == "" {
		return
	}
	if m.current == nil || m.current.kind != blockAssistant {
		m.finishCurrent()
		m.current = &block{kind: blockAssistant}
		m.blocks = append(m.blocks, m.current)
	}
	m.current.text += text
	m.refreshStreamViewport()
}

func (m *Model) appendThinking(text string) {
	if text == "" {
		return
	}
	if m.current == nil || m.current.kind != blockThinking {
		m.finishCurrent()
		m.current = &block{kind: blockThinking}
		m.blocks = append(m.blocks, m.current)
	}
	m.current.text += text
	m.refreshStreamViewport()
}

// refreshStreamViewport 限制流式期间的整屏重排频率。100 轮之后转写区很大，
// 每个 token 都 SetContent 一次会让 UI 明显发卡，Esc 也只能排队等渲染。
func (m *Model) refreshStreamViewport() {
	const interval = 50 * time.Millisecond
	if time.Since(m.lastStreamAt) < interval {
		return
	}
	if m.current == nil {
		m.refreshViewport()
		return
	}
	m.renderBlock(m.current)
	if m.current.renderedAt.Equal(m.lastStreamRender) {
		return
	}
	m.lastStreamAt = time.Now()
	m.lastStreamRender = m.current.renderedAt
	m.refreshViewport()
}

// refreshCurrentIfChanged 在当前块的渲染结果实际更新后刷新视口；
// 缓存命中时跳过整屏重排。
func (m *Model) refreshCurrentIfChanged() {
	if m.current == nil {
		return
	}
	m.renderBlock(m.current)
	if m.current.renderedAt.Equal(m.lastStreamRender) {
		return
	}
	m.lastStreamRender = m.current.renderedAt
	m.refreshViewport()
}

func (m *Model) finishCurrent() {
	b := m.current
	if b == nil {
		return
	}
	m.current = nil
	m.lastStreamRender = time.Time{}
	b.final = true
	if b.kind == blockAssistant {
		width := m.contentWidth()
		rendered := renderMarkdownWith(b.text, width, m.theme.Dark, true, m.ui.RenderMath)
		b.rendered = rendered.text
		b.copies = rendered.copies
		b.renderedWidth = width
		b.renderedBytes = len(b.text)
		b.renderedDark = m.theme.Dark
		b.renderedLatex = m.ui.RenderMath
		b.renderedAt = time.Now()
	}
	if b.kind == blockThinking {
		// 标题里的 spinner 要换成 ✓，丢掉流式期间的缓存。
		b.rendered = ""
	}
	m.rebuildHistory()
}

// finishPendingTools 收尾还没收到 ToolEnd 的工具块。取消或回合异常结束时
// 这些块不会再有后续事件，不收尾就会一直按运行中闪烁并累计计时。
func (m *Model) finishPendingTools(reason string) {
	for _, blk := range m.blocks {
		if blk.kind != blockTool || blk.toolDone {
			continue
		}
		blk.toolDone = true
		blk.toolErr = true
		blk.toolProgress = ""
		if !blk.toolStart.IsZero() {
			blk.toolDur = time.Since(blk.toolStart)
		}
		if blk.toolOutput == "" {
			blk.toolOutput = reason
		}
	}
}

func (m *Model) endTool(e agent.ToolEnd) {
	var target *block
	for i := len(m.blocks) - 1; i >= 0; i-- {
		blk := m.blocks[i]
		if blk.kind == blockTool && blk.toolID == e.Call.ID && !blk.toolDone {
			target = blk
			break
		}
	}
	if target == nil {
		target = &block{
			kind:      blockTool,
			toolID:    e.Call.ID,
			toolName:  e.Call.Name,
			toolArgs:  toolSummary(e.Call),
			toolStats: toolCallStats(e.Call),
			toolRaw:   e.Call.Arguments,
			toolStart: time.Now().Add(-e.Duration),
		}
		m.blocks = append(m.blocks, target)
	}
	target.toolDone = true
	target.toolDur = e.Duration
	target.toolDetail = toolDetailText(e.Call.Name, e.Result.Details)
	target.toolErr = e.Err != nil || e.Result.IsError
	output := resultText(e.Result)
	if e.Err != nil {
		if output == "" {
			output = e.Err.Error()
		} else {
			output += "\n" + e.Err.Error()
		}
	}
	target.toolOutput = output
	m.rebuildHistory()
}

func (m *Model) addFinal(b *block) {
	b.final = true
	if b.kind == blockAssistant && b.rendered == "" {
		width := m.contentWidth()
		rendered := renderMarkdownWith(b.text, width, m.theme.Dark, true, m.ui.RenderMath)
		b.rendered = rendered.text
		b.copies = rendered.copies
		b.renderedWidth = width
		b.renderedBytes = len(b.text)
		b.renderedDark = m.theme.Dark
		b.renderedLatex = m.ui.RenderMath
		b.renderedAt = time.Now()
	}
	m.blocks = append(m.blocks, b)
	m.rebuildHistory()
}

func (m *Model) addInfo(text string) {
	m.addFinal(&block{kind: blockInfo, rendered: text})
}

func (m *Model) addNotice(text string) {
	m.addToast(text, toastInfo)
}

// addInterrupt 在转写区留下一条可见的取消记录，同时给一条即时浮层提示。
func (m *Model) addInterrupt() {
	m.addFinal(&block{kind: blockNotice, text: interruptText})
	m.addNotice(interruptText)
}

func (m *Model) addError(text string) {
	m.addFinal(&block{kind: blockError, text: text})
	m.addToast(text, toastError)
}
