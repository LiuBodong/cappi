package agent

import (
	"errors"
	"strings"

	"github.com/LiuBodong/cappi/internal/ai"
)

// QueueMode 控制一次消费多少条排队消息。默认 all。
type QueueMode string

const (
	QueueModeAll        QueueMode = "all"
	QueueModeOneAtATime QueueMode = "one-at-a-time"
)

type QueueKind string

const (
	QueueSteering QueueKind = "steering"
	QueueFollowUp QueueKind = "follow-up"
)

// QueueState 是队列的只读快照，供 TUI 与 JSON 输出使用。
type QueueState struct {
	Steering int
	FollowUp int
}

type queueItem struct {
	seq  uint64
	kind QueueKind
	text string
}

// ConfigureQueue 设置 steering / follow-up 的消费模式；未知值退回 all。
func (a *Agent) ConfigureQueue(steering, followUp string) {
	a.queueMu.Lock()
	a.steeringMode = normalizeQueueMode(steering)
	a.followUpMode = normalizeQueueMode(followUp)
	a.queueMu.Unlock()
}

func normalizeQueueMode(mode string) QueueMode {
	switch QueueMode(mode) {
	case QueueModeOneAtATime:
		return QueueModeOneAtATime
	default:
		return QueueModeAll
	}
}

func (a *Agent) EnqueueSteering(text string) error {
	return a.enqueue(text, QueueSteering)
}

func (a *Agent) EnqueueFollowUp(text string) error {
	return a.enqueue(text, QueueFollowUp)
}

func (a *Agent) enqueue(text string, kind QueueKind) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("queued message is empty")
	}
	a.queueMu.Lock()
	a.queueSeq++
	a.queue = append(a.queue, queueItem{seq: a.queueSeq, kind: kind, text: text})
	state := a.queueStateLocked()
	a.queueMu.Unlock()
	a.emit(QueueUpdate{State: state, Kind: kind, Text: text})
	return nil
}

func (a *Agent) clearQueue() {
	a.queueMu.Lock()
	a.queue = nil
	a.queueMu.Unlock()
}

func (a *Agent) QueueState() QueueState {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	return a.queueStateLocked()
}

func (a *Agent) queueStateLocked() QueueState {
	var state QueueState
	for _, item := range a.queue {
		switch item.kind {
		case QueueSteering:
			state.Steering++
		case QueueFollowUp:
			state.FollowUp++
		}
	}
	return state
}

// DequeueLast 取回最后一条排队消息（不限类型），供 Alt+Up 使用。
func (a *Agent) DequeueLast() (string, QueueKind, bool) {
	a.queueMu.Lock()
	if len(a.queue) == 0 {
		a.queueMu.Unlock()
		return "", "", false
	}
	item := a.queue[len(a.queue)-1]
	a.queue = a.queue[:len(a.queue)-1]
	state := a.queueStateLocked()
	a.queueMu.Unlock()
	a.emit(QueueUpdate{State: state, Removed: string(item.kind)})
	return item.text, item.kind, true
}

func (a *Agent) takeSteering() []queueItem {
	a.queueMu.Lock()
	limit := len(a.queue)
	if a.steeringMode == QueueModeOneAtATime {
		limit = 1
	}
	taken := make([]queueItem, 0, limit)
	kept := a.queue[:0]
	for _, item := range a.queue {
		if item.kind == QueueSteering && len(taken) < limit {
			taken = append(taken, item)
			continue
		}
		kept = append(kept, item)
	}
	a.queue = kept
	state := a.queueStateLocked()
	a.queueMu.Unlock()
	if len(taken) > 0 {
		a.emit(QueueUpdate{State: state})
	}
	return taken
}

func (a *Agent) takeFollowUps() []queueItem {
	a.queueMu.Lock()
	limit := len(a.queue)
	if a.followUpMode == QueueModeOneAtATime {
		limit = 1
	}
	taken := make([]queueItem, 0, limit)
	kept := a.queue[:0]
	for _, item := range a.queue {
		if item.kind == QueueFollowUp && len(taken) < limit {
			taken = append(taken, item)
			continue
		}
		kept = append(kept, item)
	}
	a.queue = kept
	state := a.queueStateLocked()
	a.queueMu.Unlock()
	if len(taken) > 0 {
		a.emit(QueueUpdate{State: state})
	}
	return taken
}

func (a *Agent) hasFollowUps() bool {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	for _, item := range a.queue {
		if item.kind == QueueFollowUp {
			return true
		}
	}
	return false
}

// ClearFollowUps 按 D1 的约定在中断后丢弃 follow-up，保留 steering。
func (a *Agent) ClearFollowUps() {
	a.queueMu.Lock()
	kept := a.queue[:0]
	for _, item := range a.queue {
		if item.kind == QueueFollowUp {
			continue
		}
		kept = append(kept, item)
	}
	a.queue = kept
	state := a.queueStateLocked()
	a.queueMu.Unlock()
	a.emit(QueueUpdate{State: state})
}

// injectSteering 在每次模型调用前把 steering 消息写进历史与会话文件。
func (a *Agent) injectSteering() error {
	for _, item := range a.takeSteering() {
		msg := ai.UserMessage(item.text)
		a.history = append(a.history, msg)
		if err := a.persist(msg); err != nil {
			return err
		}
		a.emit(UserPrompt{Message: msg, Queued: true})
	}
	return nil
}

func (a *Agent) injectFollowUps() (bool, error) {
	items := a.takeFollowUps()
	if len(items) == 0 {
		return false, nil
	}
	for _, item := range items {
		msg := ai.UserMessage(item.text)
		a.history = append(a.history, msg)
		if err := a.persist(msg); err != nil {
			return false, err
		}
		a.emit(UserPrompt{Message: msg, Queued: true})
	}
	return true, nil
}
