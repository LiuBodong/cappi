package ui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

func TestJSONEvents(t *testing.T) {
	var out bytes.Buffer
	j := NewJSON(&out)
	if err := j.Session("id-1", "/tmp", "model-1"); err != nil {
		t.Fatal(err)
	}
	j.Emit(agent.AgentStart{})
	j.Emit(agent.TurnStart{})
	j.Emit(agent.MessageUpdate{Delta: ai.Delta{Kind: ai.DeltaText, Text: "hi"}})
	j.Emit(agent.ToolStart{Call: ai.ToolCall{
		ID:        "c1",
		Name:      "read",
		Arguments: json.RawMessage(`{"path":"a.txt"}`),
	}})
	j.Emit(agent.ToolEnd{
		Call:     ai.ToolCall{ID: "c1", Name: "read"},
		Result:   tools.Result{},
		Duration: 12 * time.Millisecond,
	})
	j.Emit(agent.MessageEnd{Message: ai.Message{
		Role:    ai.RoleAssistant,
		Content: []ai.Block{{Type: ai.BlockText, Text: "hi"}},
	}})
	j.Emit(agent.TurnEnd{Message: ai.Message{Role: ai.RoleAssistant}})
	j.Emit(agent.AgentEnd{Messages: []ai.Message{{Role: ai.RoleUser}}})

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("lines = %d\n%s", len(lines), out.String())
	}

	want := []string{
		"session", "agent_start", "turn_start", "message_update",
		"tool_execution_start", "tool_execution_end",
		"message_end", "turn_end", "agent_end",
	}
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if m["type"] != want[i] {
			t.Fatalf("line %d type = %v, want %s", i, m["type"], want[i])
		}
		switch m["type"] {
		case "session":
			if m["id"] != "id-1" || m["cwd"] != "/tmp" || m["model"] != "model-1" {
				t.Fatalf("session = %v", m)
			}
		case "message_update":
			delta, _ := m["delta"].(map[string]any)
			if delta["kind"] != "text" || delta["text"] != "hi" {
				t.Fatalf("delta = %v", m["delta"])
			}
		case "tool_execution_start":
			args, _ := m["args"].(map[string]any)
			if args["path"] != "a.txt" {
				t.Fatalf("args = %v", m["args"])
			}
		case "tool_execution_end":
			if m["durationMs"] != float64(12) {
				t.Fatalf("durationMs = %v", m["durationMs"])
			}
		}
	}
}
