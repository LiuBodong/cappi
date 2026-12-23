package agent

import (
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

type Event interface{ event() }

type AgentStart struct{}

func (AgentStart) event() {}

type TurnStart struct{}

func (TurnStart) event() {}

type MessageStart struct{ Message ai.Message }

func (MessageStart) event() {}

type MessageUpdate struct{ Delta ai.Delta }

func (MessageUpdate) event() {}

type MessageEnd struct{ Message ai.Message }

func (MessageEnd) event() {}

type ToolStart struct{ Call ai.ToolCall }

func (ToolStart) event() {}

type ToolEnd struct {
	Call     ai.ToolCall
	Result   tools.Result
	Err      error
	Duration time.Duration
}

func (ToolEnd) event() {}

type TurnEnd struct {
	Message     ai.Message
	ToolResults []ai.Message
}

func (TurnEnd) event() {}

type AgentEnd struct {
	Messages []ai.Message
	Err      error
}

func (AgentEnd) event() {}

type Notice struct{ Text string }

func (Notice) event() {}

// ToolProgress 上报工具运行中的最后几行输出，TUI 节流重绘。
type ToolProgress struct {
	CallID string
	Text   string
}

func (ToolProgress) event() {}

// QueueUpdate 在排队、消费或清空队列时发出，TUI 用它更新状态行。
type QueueUpdate struct {
	State   QueueState
	Kind    QueueKind
	Text    string
	Removed string
}

func (QueueUpdate) event() {}

// UserPrompt 表示一条由队列注入历史的用户消息。初始 prompt 由调用方负责展示。
type UserPrompt struct {
	Message ai.Message
	Queued  bool
}

func (UserPrompt) event() {}
