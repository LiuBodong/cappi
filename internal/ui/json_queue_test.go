package ui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
)

func TestJSONQueueAndProgressEvents(t *testing.T) {
	var out bytes.Buffer
	j := NewJSON(&out)
	j.Emit(agent.QueueUpdate{State: agent.QueueState{Steering: 1, FollowUp: 1}, Kind: agent.QueueSteering, Text: "go"})
	j.Emit(agent.UserPrompt{Message: ai.UserMessage("queued"), Queued: true})
	j.Emit(agent.ToolProgress{CallID: "c1", Text: "line"})

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{"queue_update", "user_message", "tool_execution_update"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %d: %s", len(lines), out.String())
	}
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		if m["type"] != want[i] {
			t.Fatalf("type = %v, want %s", m["type"], want[i])
		}
	}
}
