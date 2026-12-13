package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cappi/internal/ai"
	"cappi/internal/session"
	"cappi/internal/tools"
)

type scriptedProvider struct {
	replies  []ai.Message
	requests []ai.Request
}

func (s *scriptedProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	s.requests = append(s.requests, req)
	msg := s.replies[0]
	s.replies = s.replies[1:]
	if onDelta != nil {
		for _, block := range msg.Content {
			if block.Type == ai.BlockText {
				onDelta(ai.Delta{Kind: ai.DeltaText, Text: block.Text})
			}
		}
	}
	return msg, nil
}

func assistantText(text string) ai.Message {
	return ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: text}},
		StopReason: ai.StopStop,
	}
}

func toolCallMessage(id, name, args string) ai.Message {
	return ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}}},
		StopReason: ai.StopToolCalls,
	}
}

func TestAgentNoTools(t *testing.T) {
	provider := &scriptedProvider{replies: []ai.Message{assistantText("done")}}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)

	final, err := ag.Run(context.Background(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "done" {
		t.Fatalf("final = %q", final.Text())
	}
	if len(provider.requests) != 1 {
		t.Fatalf("requests = %d", len(provider.requests))
	}
	if len(provider.requests[0].Tools) != 0 {
		t.Fatalf("tools = %d", len(provider.requests[0].Tools))
	}
}

func TestAgentToolLoop(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry(tools.NewRead(dir, false))
	provider := &scriptedProvider{replies: []ai.Message{
		toolCallMessage("call_1", "read", `{"path":"a.txt"}`),
		assistantText("read it"),
	}}
	ag := New(provider, registry, "sys", 100, 5)

	final, err := ag.Run(context.Background(), "read a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "read it" {
		t.Fatalf("final = %q", final.Text())
	}
	if len(provider.requests) != 2 {
		t.Fatalf("requests = %d", len(provider.requests))
	}
	second := provider.requests[1]
	if len(second.Tools) != 1 || second.Tools[0].Name != "read" {
		t.Fatalf("tools = %+v", second.Tools)
	}
	if len(second.Messages) != 3 {
		t.Fatalf("messages = %d", len(second.Messages))
	}
	if second.Messages[1].Role != ai.RoleAssistant || len(second.Messages[1].ToolCalls()) != 1 {
		t.Fatalf("assistant message = %+v", second.Messages[1])
	}
	toolResult := second.Messages[2]
	if toolResult.Role != ai.RoleTool || toolResult.ToolCallID != "call_1" || toolResult.Text() != "hello" {
		t.Fatalf("tool result = %+v", toolResult)
	}
}

type countingTool struct {
	calls int
}

func (c *countingTool) Name() string            { return "count" }
func (c *countingTool) Description() string     { return "count" }
func (c *countingTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (c *countingTool) Snippet() string         { return "count" }
func (c *countingTool) Guidelines() []string    { return nil }
func (c *countingTool) Sequential() bool        { return false }
func (c *countingTool) Run(ctx context.Context, call ai.ToolCall, out func(tools.Partial)) (tools.Result, error) {
	c.calls++
	return tools.Result{Content: []ai.Block{{Type: ai.BlockText, Text: "ran"}}}, nil
}

func TestAgentRejectsToolCallsWhenTruncated(t *testing.T) {
	tool := &countingTool{}
	registry := tools.NewRegistry(tool)
	reply := toolCallMessage("call_1", "count", `{}`)
	reply.StopReason = ai.StopLength
	provider := &scriptedProvider{replies: []ai.Message{reply, assistantText("ok")}}
	ag := New(provider, registry, "sys", 100, 5)

	_, err := ag.Run(context.Background(), "count")
	if err != nil {
		t.Fatal(err)
	}
	if tool.calls != 0 {
		t.Fatalf("tool ran %d times", tool.calls)
	}
	second := provider.requests[1]
	toolResult := second.Messages[len(second.Messages)-1]
	if toolResult.Role != ai.RoleTool || !strings.Contains(toolResult.Text(), "not executed") {
		t.Fatalf("tool result = %+v", toolResult)
	}
}

func TestAgentMaxTurns(t *testing.T) {
	tool := &countingTool{}
	registry := tools.NewRegistry(tool)
	provider := &scriptedProvider{replies: []ai.Message{
		toolCallMessage("call_1", "count", `{}`),
		toolCallMessage("call_2", "count", `{}`),
	}}
	ag := New(provider, registry, "sys", 100, 1)

	_, err := ag.Run(context.Background(), "count")
	if err == nil || !strings.Contains(err.Error(), "max turns") {
		t.Fatalf("error = %v", err)
	}
}

func strptr(s string) *string { return &s }

func TestAgentThinkingEffort(t *testing.T) {
	provider := &scriptedProvider{replies: []ai.Message{assistantText("a"), assistantText("b")}}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureThinking("low", map[string]*string{
		"off":  strptr("none"),
		"low":  strptr("low"),
		"high": strptr("high"),
	})

	if ag.ThinkingLevel() != "low" {
		t.Fatalf("level = %q", ag.ThinkingLevel())
	}
	if _, err := ag.Run(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	if got := provider.requests[0].ReasoningEffort; got != "low" {
		t.Fatalf("effort = %q", got)
	}

	if err := ag.SetThinkingLevel("high"); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(context.Background(), "two"); err != nil {
		t.Fatal(err)
	}
	if got := provider.requests[1].ReasoningEffort; got != "high" {
		t.Fatalf("effort = %q", got)
	}

	if err := ag.SetThinkingLevel("medium"); err == nil {
		t.Fatal("medium should be unavailable")
	}
	if err := ag.SetThinkingLevel("off"); err != nil {
		t.Fatal(err)
	}
	if got := ag.reasoningEffort(); got != "none" {
		t.Fatalf("off effort = %q", got)
	}
}

func TestAgentThinkingDefaultOnWithoutMap(t *testing.T) {
	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureThinking("", nil)
	if ag.ThinkingLevel() != "on" {
		t.Fatalf("level = %q", ag.ThinkingLevel())
	}
	if got := ag.reasoningEffort(); got != "" {
		t.Fatalf("effort = %q", got)
	}
}

func TestAgentCompactsBeforeRequest(t *testing.T) {
	provider := &scriptedProvider{replies: []ai.Message{assistantText("SUMMARY"), assistantText("done")}}
	mem := session.NewMemory()
	long := strings.Repeat("x ", 200)
	for i := 0; i < 6; i++ {
		role := ai.RoleUser
		if i%2 == 1 {
			role = ai.RoleAssistant
		}
		if err := mem.AppendMessage(ai.Message{Role: role, Content: []ai.Block{{Type: ai.BlockText, Text: long}}}); err != nil {
			t.Fatal(err)
		}
	}

	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureCompaction(Compaction{
		Enabled:          true,
		ContextWindow:    10,
		ReserveTokens:    1,
		KeepRecentTokens: 2,
	})
	ag.AttachSession(mem)

	final, err := ag.Run(context.Background(), "new question")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "done" {
		t.Fatalf("final = %q", final.Text())
	}
	if len(provider.requests) != 2 {
		t.Fatalf("requests = %d", len(provider.requests))
	}
	if !strings.Contains(provider.requests[0].System, "summarize a coding session") {
		t.Fatalf("summary system = %q", provider.requests[0].System)
	}
	main := provider.requests[1]
	if len(main.Messages) < 2 {
		t.Fatalf("main messages = %d", len(main.Messages))
	}
	if !strings.Contains(main.Messages[0].Text(), "SUMMARY") {
		t.Fatalf("first message = %q", main.Messages[0].Text())
	}
	if main.Messages[len(main.Messages)-1].Text() != "new question" {
		t.Fatalf("last message = %q", main.Messages[len(main.Messages)-1].Text())
	}

	compactions := 0
	for _, entry := range mem.Entries() {
		if entry.Type == session.EntryCompaction {
			compactions++
		}
	}
	if compactions != 1 {
		t.Fatalf("compactions = %d", compactions)
	}
}

func TestAgentUsage(t *testing.T) {
	mem := session.NewMemory()
	if err := mem.AppendMessage(ai.Message{Role: ai.RoleUser}); err != nil {
		t.Fatal(err)
	}
	if err := mem.AppendMessage(ai.Message{Role: ai.RoleAssistant, Usage: ai.Usage{Input: 10, Output: 5, CacheRead: 2, Total: 15}}); err != nil {
		t.Fatal(err)
	}
	if err := mem.AppendMessage(ai.Message{Role: ai.RoleAssistant, Usage: ai.Usage{Input: 20, Output: 7, CacheRead: 3, Total: 27}}); err != nil {
		t.Fatal(err)
	}
	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(mem)

	usage := ag.Usage()
	if usage.Input != 30 || usage.Output != 12 || usage.CacheRead != 5 || usage.Total != 42 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAttachSessionRestoresUsageHint(t *testing.T) {
	mem := session.NewMemory()
	_ = mem.AppendMessage(ai.Message{Role: ai.RoleUser})
	_ = mem.AppendMessage(ai.Message{Role: ai.RoleAssistant, Usage: ai.Usage{Input: 100}})
	_ = mem.AppendMessage(ai.Message{Role: ai.RoleUser})

	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(mem)
	if ag.lastInput != 100 {
		t.Fatalf("lastInput = %d", ag.lastInput)
	}
	if ag.lastRequestLen != 1 {
		t.Fatalf("lastRequestLen = %d", ag.lastRequestLen)
	}
}

func TestAgentUsageTracksRuns(t *testing.T) {
	mem := session.NewMemory()
	provider := &scriptedProvider{replies: []ai.Message{{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: "done"}},
		StopReason: ai.StopStop,
		Usage:      ai.Usage{Input: 7, Output: 3, CacheRead: 1, Total: 10},
	}}}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(mem)
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	usage := ag.Usage()
	if usage.Input != 7 || usage.Output != 3 || usage.CacheRead != 1 || usage.Total != 10 {
		t.Fatalf("usage = %+v", usage)
	}
	if err := ag.Reset(); err != nil {
		t.Fatal(err)
	}
	if got := ag.Usage(); got != (ai.Usage{}) {
		t.Fatalf("usage after reset = %+v", got)
	}
}

type flakyProvider struct {
	calls int
	fail  error
	reply ai.Message
}

func (f *flakyProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	f.calls++
	if f.calls == 1 {
		return ai.Message{}, f.fail
	}
	if onDelta != nil {
		onDelta(ai.Delta{Kind: ai.DeltaText, Text: f.reply.Text()})
	}
	return f.reply, nil
}

func TestAgentRetriesRetryableError(t *testing.T) {
	provider := &flakyProvider{
		fail:  &ai.ProviderError{StatusCode: 500, Message: "boom", Retryable: true},
		reply: assistantText("ok"),
	}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureRetry(Retry{Attempts: 2, Base: time.Millisecond, Max: time.Millisecond})

	final, err := ag.Run(context.Background(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "ok" || provider.calls != 2 {
		t.Fatalf("final=%q calls=%d", final.Text(), provider.calls)
	}
}

func TestAgentDoesNotRetryAuthError(t *testing.T) {
	provider := &flakyProvider{
		fail:  &ai.ProviderError{StatusCode: 401, Message: "bad key"},
		reply: assistantText("ok"),
	}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureRetry(Retry{Attempts: 2, Base: time.Millisecond, Max: time.Millisecond})

	if _, err := ag.Run(context.Background(), "hi"); err == nil {
		t.Fatal("expected error")
	}
	if provider.calls != 1 {
		t.Fatalf("calls = %d", provider.calls)
	}
}

type deltaThenFail struct {
	calls int
}

func (p *deltaThenFail) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	p.calls++
	if onDelta != nil {
		onDelta(ai.Delta{Kind: ai.DeltaText, Text: "partial"})
	}
	return ai.Message{}, &ai.ProviderError{StatusCode: 500, Message: "boom", Retryable: true}
}

func TestAgentDoesNotRetryAfterDelta(t *testing.T) {
	provider := &deltaThenFail{}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureRetry(Retry{Attempts: 2, Base: time.Millisecond, Max: time.Millisecond})

	if _, err := ag.Run(context.Background(), "hi"); err == nil {
		t.Fatal("expected error")
	}
	if provider.calls != 1 {
		t.Fatalf("calls = %d", provider.calls)
	}
}

func TestAgentFork(t *testing.T) {
	mem := session.NewMemory()
	_ = mem.AppendMessage(ai.UserMessage("u1"))
	_ = mem.AppendMessage(ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "a1"}}})
	_ = mem.AppendMessage(ai.UserMessage("u2"))

	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(mem)
	entries, _ := ag.Tree()
	if err := ag.Fork(entries[1].ID); err != nil {
		t.Fatal(err)
	}
	msgs := ag.Messages()
	if len(msgs) != 2 || msgs[0].Text() != "u1" || msgs[1].Text() != "a1" {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestAgentSetModel(t *testing.T) {
	oldProvider := &scriptedProvider{}
	newProvider := &scriptedProvider{replies: []ai.Message{assistantText("new")}}
	mem := session.NewMemory()

	ag := New(oldProvider, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(mem)
	low := "low"
	if err := ag.SetModel(newProvider, ModelConfig{
		Provider:         "p",
		ID:               "m2",
		MaxTokens:        200,
		ContextWindow:    1000,
		ThinkingLevelMap: map[string]*string{"low": &low},
	}, "low"); err != nil {
		t.Fatal(err)
	}
	if ag.ThinkingLevel() != "low" {
		t.Fatalf("thinking = %q", ag.ThinkingLevel())
	}

	final, err := ag.Run(context.Background(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	if final.Text() != "new" || len(newProvider.requests) != 1 {
		t.Fatalf("final=%q requests=%d", final.Text(), len(newProvider.requests))
	}
	if len(oldProvider.requests) != 0 {
		t.Fatalf("old provider used %d times", len(oldProvider.requests))
	}
	entries := mem.Entries()
	if len(entries) == 0 || entries[0].Type != session.EntryModelChange {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Provider != "p" || entries[0].Model != "m2" {
		t.Fatalf("model change = %+v", entries[0])
	}
}
