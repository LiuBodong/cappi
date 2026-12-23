package ui

import (
	"encoding/json"
	"io"
	"sync"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
)

// JSON 输出 JSONL 事件。Emit 会被 agent 主循环和并行工具 goroutine
// 同时调用，因此编码必须在锁内完成，否则行会交错或损坏。
type JSON struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func NewJSON(out io.Writer) *JSON {
	return &JSON{enc: json.NewEncoder(out)}
}

func (j *JSON) Session(id, cwd, model string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.enc.Encode(map[string]any{
		"type":  "session",
		"id":    id,
		"cwd":   cwd,
		"model": model,
	})
}

func (j *JSON) Emit(event agent.Event) {
	j.mu.Lock()
	defer j.mu.Unlock()

	var payload map[string]any
	switch e := event.(type) {
	case agent.AgentStart:
		payload = map[string]any{"type": "agent_start"}
	case agent.TurnStart:
		payload = map[string]any{"type": "turn_start"}
	case agent.MessageUpdate:
		delta := map[string]any{
			"kind": string(e.Delta.Kind),
			"text": e.Delta.Text,
		}
		if e.Delta.Kind == ai.DeltaToolArgs {
			delta["index"] = e.Delta.Index
		}
		payload = map[string]any{"type": "message_update", "delta": delta}
	case agent.MessageEnd:
		payload = map[string]any{"type": "message_end", "message": e.Message}
	case agent.ToolStart:
		payload = map[string]any{
			"type":       "tool_execution_start",
			"toolCallId": e.Call.ID,
			"toolName":   e.Call.Name,
			"args":       rawArgs(e.Call.Arguments),
		}
	case agent.ToolEnd:
		payload = map[string]any{
			"type":       "tool_execution_end",
			"toolCallId": e.Call.ID,
			"toolName":   e.Call.Name,
			"isError":    e.Result.IsError || e.Err != nil,
			"durationMs": e.Duration.Milliseconds(),
		}
		if e.Err != nil {
			payload["error"] = e.Err.Error()
		}
	case agent.TurnEnd:
		payload = map[string]any{"type": "turn_end", "message": e.Message}
	case agent.AgentEnd:
		payload = map[string]any{"type": "agent_end", "messages": e.Messages}
		if e.Err != nil {
			payload["error"] = e.Err.Error()
		}
	case agent.Notice:
		payload = map[string]any{"type": "notice", "text": e.Text}
	case agent.QueueUpdate:
		payload = map[string]any{
			"type":     "queue_update",
			"steering": e.State.Steering,
			"followUp": e.State.FollowUp,
		}
		if e.Kind != "" {
			payload["kind"] = string(e.Kind)
			payload["text"] = e.Text
		}
		if e.Removed != "" {
			payload["removed"] = e.Removed
		}
	case agent.UserPrompt:
		payload = map[string]any{"type": "user_message", "message": e.Message, "queued": e.Queued}
	case agent.ToolProgress:
		payload = map[string]any{
			"type":       "tool_execution_update",
			"toolCallId": e.CallID,
			"text":       e.Text,
		}
	default:
		return
	}
	_ = j.enc.Encode(payload)
}

func rawArgs(args json.RawMessage) any {
	if len(args) == 0 {
		return map[string]any{}
	}
	var value any
	if err := json.Unmarshal(args, &value); err != nil {
		return string(args)
	}
	return value
}
