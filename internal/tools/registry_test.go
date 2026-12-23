package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
)

type sleepTool struct {
	delay time.Duration
}

func (s *sleepTool) Name() string            { return "sleep" }
func (s *sleepTool) Description() string     { return "sleep" }
func (s *sleepTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (s *sleepTool) Snippet() string         { return "sleep" }
func (s *sleepTool) Guidelines() []string    { return nil }
func (s *sleepTool) Sequential() bool        { return false }
func (s *sleepTool) Run(ctx context.Context, call ai.ToolCall, out func(Partial)) (Result, error) {
	var args struct {
		MS int `json:"ms"`
	}
	_ = json.Unmarshal(call.Arguments, &args)
	time.Sleep(time.Duration(args.MS) * time.Millisecond)
	return Result{Content: []ai.Block{{Type: ai.BlockText, Text: call.ID}}}, nil
}

func TestRunBatchKeepsCallOrder(t *testing.T) {
	registry := NewRegistry(&sleepTool{})
	results := registry.RunBatch(context.Background(), []ai.ToolCall{
		{ID: "1", Name: "sleep", Arguments: json.RawMessage(`{"ms":30}`)},
		{ID: "2", Name: "sleep", Arguments: json.RawMessage(`{"ms":1}`)},
	})
	if len(results) != 2 {
		t.Fatalf("results = %d", len(results))
	}
	if results[0].Message.ToolCallID != "1" || results[1].Message.ToolCallID != "2" {
		t.Fatalf("order = %q, %q", results[0].Message.ToolCallID, results[1].Message.ToolCallID)
	}
}

func TestRunBatchUnknownTool(t *testing.T) {
	registry := NewRegistry()
	results := registry.RunBatch(context.Background(), []ai.ToolCall{{ID: "1", Name: "nope"}})
	if len(results) != 1 || !results[0].Result.IsError {
		t.Fatalf("results = %+v", results)
	}
}
