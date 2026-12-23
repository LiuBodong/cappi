package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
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

func rawLevels(levels map[string]string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(levels))
	for name, value := range levels {
		raw, _ := json.Marshal(value)
		out[name] = raw
	}
	return out
}

func TestAgentThinkingEffort(t *testing.T) {
	provider := &scriptedProvider{replies: []ai.Message{assistantText("a"), assistantText("b")}}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureThinking("low", rawLevels(map[string]string{
		"off":  "none",
		"low":  "low",
		"high": "high",
	}))

	if ag.ThinkingLevel() != "low" {
		t.Fatalf("level = %q", ag.ThinkingLevel())
	}
	if _, err := ag.Run(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	if got := provider.requests[0].ThinkingLevel; got != "low" {
		t.Fatalf("effort = %q", got)
	}

	if err := ag.SetThinkingLevel("high"); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(context.Background(), "two"); err != nil {
		t.Fatal(err)
	}
	if got := provider.requests[1].ThinkingLevel; got != "high" {
		t.Fatalf("effort = %q", got)
	}

	if err := ag.SetThinkingLevel("medium"); err == nil {
		t.Fatal("medium should be unavailable")
	}
	if err := ag.SetThinkingLevel("off"); err != nil {
		t.Fatal(err)
	}
	if got := ag.thinkingLevelName(); got != "off" {
		t.Fatalf("off level = %q", got)
	}
}

func TestAgentThinkingDefaultOnWithoutMap(t *testing.T) {
	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 5)
	ag.ConfigureThinking("", nil)
	if ag.ThinkingLevel() != "on" {
		t.Fatalf("level = %q", ag.ThinkingLevel())
	}
	if got := ag.thinkingLevelName(); got != "" {
		t.Fatalf("effort = %q", got)
	}
	if levels := ag.AvailableThinkingLevels(); len(levels) != 1 || levels[0] != "on" {
		t.Fatalf("levels = %v, want [on]", levels)
	}
	if err := ag.SetThinkingLevel("off"); err == nil {
		t.Fatal("off should be unavailable without thinkingLevelMap")
	}
	if err := ag.SetThinkingLevel("on"); err != nil {
		t.Fatalf("on should stay available: %v", err)
	}
}

func TestAgentThinkingOnOffToggle(t *testing.T) {
	// MiMo 这类开关模型：只有 on/off 两态映射，没有低中高档位。
	levels := rawLevels(map[string]string{
		"off": "disabled",
		"on":  "enabled",
	})
	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 5)
	// 配置默认值 low 不在映射里，应回落到 on（模型默认开启思考）。
	ag.ConfigureThinking("low", levels)

	if ag.ThinkingLevel() != "on" {
		t.Fatalf("level = %q, want on", ag.ThinkingLevel())
	}
	if got := ag.AvailableThinkingLevels(); len(got) != 2 || got[0] != "off" || got[1] != "on" {
		t.Fatalf("levels = %v, want [off on]", got)
	}
	if err := ag.SetThinkingLevel("off"); err != nil {
		t.Fatalf("select off: %v", err)
	}
	if got := ag.thinkingLevelName(); got != "off" {
		t.Fatalf("off level = %q", got)
	}
	if err := ag.SetThinkingLevel("on"); err != nil {
		t.Fatalf("select on: %v", err)
	}
	if got := ag.thinkingLevelName(); got != "on" {
		t.Fatalf("on level = %q", got)
	}
}

func TestAgentThinkingOffRequiresMapping(t *testing.T) {
	ag := New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 5)
	levels := rawLevels(map[string]string{
		"low":  "low",
		"high": "high",
	})
	ag.ConfigureThinking("low", levels)
	for _, level := range ag.AvailableThinkingLevels() {
		if level == "off" {
			t.Fatalf("off should be hidden: %v", ag.AvailableThinkingLevels())
		}
	}
	if err := ag.SetThinkingLevel("off"); err == nil {
		t.Fatal("off should be unavailable when map has no off key")
	}
	if ag.ThinkingLevel() != "low" {
		t.Fatalf("level = %q, want low", ag.ThinkingLevel())
	}

	// 配置默认值是 off 时也不能静默留在 off，要回落到可用等级。
	ag.ConfigureThinking("off", levels)
	if ag.ThinkingLevel() != "low" || ag.thinkingLevelName() != "low" {
		t.Fatalf("fallback level=%q levelName=%q, want low", ag.ThinkingLevel(), ag.thinkingLevelName())
	}

	// 空字符串映射同样不能算支持 off。
	ag.ConfigureThinking("off", rawLevels(map[string]string{
		"off": "",
		"low": "low",
	}))
	if ag.ThinkingLevel() != "low" || ag.thinkingLevelName() != "low" {
		t.Fatalf("empty off mapping level=%q levelName=%q, want low", ag.ThinkingLevel(), ag.thinkingLevelName())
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
	if err := ag.SetModel(newProvider, ModelConfig{
		Provider:       "p",
		ID:             "m2",
		MaxTokens:      200,
		ContextWindow:  1000,
		ThinkingLevels: rawLevels(map[string]string{"low": "low"}),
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

func TestForkBeforeSummaryUsesAbandonedTail(t *testing.T) {
	sess := session.NewMemory()
	messages := []ai.Message{
		ai.UserMessage("u1"),
		assistantText("a1"),
		ai.UserMessage("u2"),
		assistantText("a2"),
	}
	for _, msg := range messages {
		if err := sess.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	entries := sess.Entries()
	a1 := entries[1].ID
	u2 := entries[2].ID

	provider := &scriptedProvider{replies: []ai.Message{assistantText("branch summary")}}
	ag := New(provider, nil, "", 0, 10)
	ag.AttachSession(sess)

	summary, err := ag.ForkBeforeSummary(context.Background(), u2, "")
	if err != nil {
		t.Fatal(err)
	}
	if summary != "branch summary" {
		t.Fatalf("summary = %q", summary)
	}
	all := sess.Entries()
	last := all[len(all)-1]
	if last.Type != session.EntryBranchSummary || last.Summary != "branch summary" {
		t.Fatalf("last entry = %+v", last)
	}
	if last.ParentID == nil || *last.ParentID != a1 {
		t.Fatalf("summary parent = %v, want %q", last.ParentID, a1)
	}
	if sess.LeafID() != last.ID {
		t.Fatalf("leaf = %q, want the summary entry %q", sess.LeafID(), last.ID)
	}
	payload := provider.requests[0].Messages[0].Text()
	if !strings.Contains(payload, "u2") || strings.Contains(payload, "u1") {
		t.Fatalf("summary should only cover the abandoned tail:\n%s", payload)
	}
	if ctx := sess.Context(); len(ctx) != 3 {
		t.Fatalf("context = %d messages, want u1 + a1 + summary", len(ctx))
	}
}

type usageThenBlockProvider struct {
	calls int
}

func (p *usageThenBlockProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	p.calls++
	if p.calls == 1 {
		return ai.Message{
			Role:       ai.RoleAssistant,
			Content:    []ai.Block{{Type: ai.BlockText, Text: "ok"}},
			Usage:      ai.Usage{Input: 1234, Total: 1234},
			StopReason: ai.StopStop,
		}, nil
	}
	<-ctx.Done()
	return ai.Message{}, ctx.Err()
}

func TestCancelPreservesLastInput(t *testing.T) {
	ag := New(&usageThenBlockProvider{}, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(session.NewMemory())
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if got := ag.LastInputTokens(); got != 1234 {
		t.Fatalf("last input = %d, want 1234", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if _, err := ag.Run(ctx, "again"); !errors.Is(err, context.Canceled) {
		t.Fatalf("run err = %v, want context.Canceled", err)
	}
	if got := ag.LastInputTokens(); got != 1234 {
		t.Fatalf("cancel cleared last input: %d", got)
	}
}

func TestContextTokensRecomputedAfterForkAndModelSwitch(t *testing.T) {
	sess := session.NewMemory()
	for _, msg := range []ai.Message{
		ai.UserMessage("u1"),
		assistantText("a1"),
		ai.UserMessage("u2"),
		assistantText("a2"),
	} {
		if err := sess.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	ag := New(nil, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(sess)
	before := ag.ContextTokens()
	if before == 0 {
		t.Fatal("attached session should have a context estimate")
	}

	entries := sess.Entries()
	if err := ag.Fork(entries[0].ID); err != nil {
		t.Fatal(err)
	}
	after := ag.ContextTokens()
	if after == 0 {
		t.Fatal("fork should recompute, not clear")
	}
	if after >= before {
		t.Fatalf("fork to the first entry should shrink the estimate: %d -> %d", before, after)
	}

	if err := ag.SetModel(nil, ModelConfig{Provider: "p", ID: "m", ContextWindow: 1000}, "off"); err != nil {
		t.Fatal(err)
	}
	if ag.ContextTokens() == 0 {
		t.Fatal("model switch should keep an estimate")
	}

	ag.ResetLeaf()
	if got := ag.ContextTokens(); got != 0 {
		t.Fatalf("reset should clear the estimate, got %d", got)
	}
}

// captureProvider 记录每次请求，可让某一次调用阻塞到 ctx 取消。
type captureProvider struct {
	block    bool
	requests []ai.Request
}

func (p *captureProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	p.requests = append(p.requests, req)
	if p.block {
		<-ctx.Done()
		return ai.Message{}, ctx.Err()
	}
	return assistantText("ok"), nil
}

func TestCancelRecordsInterruptMessage(t *testing.T) {
	sess := session.NewMemory()
	p := &captureProvider{block: true}
	ag := New(p, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(sess)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if _, err := ag.Run(ctx, "hi"); !errors.Is(err, context.Canceled) {
		t.Fatalf("run err = %v, want context.Canceled", err)
	}

	msgs := ag.Messages()
	last := msgs[len(msgs)-1]
	if last.Role != ai.RoleUser || last.Text() != interruptNotice {
		t.Fatalf("last history message = %q (%s), want the interrupt notice", last.Text(), last.Role)
	}
	entries := sess.Entries()
	lastEntry := entries[len(entries)-1]
	if lastEntry.Type != session.EntryMessage || lastEntry.Message == nil || lastEntry.Message.Text() != interruptNotice {
		t.Fatalf("session tail = %+v, want the interrupt message", lastEntry)
	}

	p.block = false
	if _, err := ag.Run(context.Background(), "continue"); err != nil {
		t.Fatal(err)
	}
	req := p.requests[len(p.requests)-1]
	found := false
	for _, msg := range req.Messages {
		if msg.Text() == interruptNotice {
			found = true
		}
	}
	if !found {
		t.Fatal("next request is missing the interrupt notice")
	}
}
