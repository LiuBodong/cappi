package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

type queueProbeTool struct {
	ag   *Agent
	text string
	kind QueueKind
}

func (q *queueProbeTool) Name() string            { return "queue" }
func (q *queueProbeTool) Description() string     { return "queue" }
func (q *queueProbeTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (q *queueProbeTool) Snippet() string         { return "queue" }
func (q *queueProbeTool) Guidelines() []string    { return nil }
func (q *queueProbeTool) Sequential() bool        { return true }
func (q *queueProbeTool) Run(ctx context.Context, call ai.ToolCall, out func(tools.Partial)) (tools.Result, error) {
	if q.kind == QueueSteering {
		_ = q.ag.EnqueueSteering(q.text)
	} else {
		_ = q.ag.EnqueueFollowUp(q.text)
	}
	return tools.Result{Content: []ai.Block{{Type: ai.BlockText, Text: "ok"}}}, nil
}

func TestSteeringInjectedAfterTools(t *testing.T) {
	ag := New(nil, nil, "sys", 100, 10)
	tool := &queueProbeTool{ag: ag, text: "change direction", kind: QueueSteering}
	registry := tools.NewRegistry(tool)
	provider := &scriptedProvider{replies: []ai.Message{
		toolCallMessage("call_1", "queue", `{}`),
		assistantText("done"),
	}}
	ag.provider = provider
	ag.registry = registry

	final, err := ag.Run(context.Background(), "start")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "done" {
		t.Fatalf("final = %q", final.Text())
	}
	second := provider.requests[1]
	if second.Messages[len(second.Messages)-1].Text() != "change direction" {
		t.Fatalf("steering not injected: %+v", second.Messages)
	}
	if second.Messages[len(second.Messages)-2].Role != ai.RoleTool {
		t.Fatalf("steering must come after tool result: %+v", second.Messages)
	}
}

type cancelAfterFollowUp struct {
	ag     *Agent
	cancel context.CancelFunc
}

func (c *cancelAfterFollowUp) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	_ = c.ag.EnqueueSteering("retry please")
	c.cancel()
	return ai.Message{}, context.Canceled
}

func TestFollowUpRunsNextTurn(t *testing.T) {
	provider := &scriptedProvider{replies: []ai.Message{assistantText("first"), assistantText("second")}}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 10)
	if err := ag.EnqueueFollowUp("and then"); err != nil {
		t.Fatal(err)
	}

	final, err := ag.Run(context.Background(), "start")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "second" {
		t.Fatalf("final = %q", final.Text())
	}
	if len(provider.requests) != 2 {
		t.Fatalf("requests = %d", len(provider.requests))
	}
	last := provider.requests[1].Messages[len(provider.requests[1].Messages)-1]
	if last.Text() != "and then" {
		t.Fatalf("follow-up not injected: %+v", provider.requests[1].Messages)
	}
	if state := ag.QueueState(); state.FollowUp != 0 {
		t.Fatalf("queue = %+v", state)
	}
}

func TestFollowUpOneAtATime(t *testing.T) {
	provider := &scriptedProvider{replies: []ai.Message{assistantText("one"), assistantText("two"), assistantText("three")}}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 10)
	ag.ConfigureQueue("all", string(QueueModeOneAtATime))
	_ = ag.EnqueueFollowUp("f1")
	_ = ag.EnqueueFollowUp("f2")

	final, err := ag.Run(context.Background(), "start")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "three" {
		t.Fatalf("final = %q", final.Text())
	}
	if len(provider.requests) != 3 {
		t.Fatalf("requests = %d", len(provider.requests))
	}
	if state := ag.QueueState(); state.FollowUp != 0 {
		t.Fatalf("queue = %+v", state)
	}
}

func TestDequeueLastKeepsOrder(t *testing.T) {
	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 10)
	_ = ag.EnqueueSteering("s1")
	_ = ag.EnqueueFollowUp("f1")
	_ = ag.EnqueueSteering("s2")

	text, kind, ok := ag.DequeueLast()
	if !ok || text != "s2" || kind != QueueSteering {
		t.Fatalf("dequeue = %q %q %v", text, kind, ok)
	}
	state := ag.QueueState()
	if state.Steering != 1 || state.FollowUp != 1 {
		t.Fatalf("state = %+v", state)
	}
}

func TestInterruptClearsFollowUpButKeepsSteering(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ag := New(nil, tools.NewRegistry(), "sys", 100, 10)
	provider := &cancelAfterFollowUp{ag: ag, cancel: cancel}
	ag.provider = provider
	_ = ag.EnqueueFollowUp("auto continue")

	_, err := ag.Run(ctx, "start")
	if err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Fatalf("err = %v", err)
	}
	state := ag.QueueState()
	if state.Steering != 1 || state.FollowUp != 0 {
		t.Fatalf("state = %+v", state)
	}
}
