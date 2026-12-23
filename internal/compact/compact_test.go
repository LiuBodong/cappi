package compact

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
)

type fakeProvider struct {
	summary  string
	requests []ai.Request
}

func (f *fakeProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	f.requests = append(f.requests, req)
	return ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: f.summary}},
		StopReason: ai.StopStop,
	}, nil
}

func userMessage(text string) ai.Message {
	return ai.Message{Role: ai.RoleUser, Content: []ai.Block{{Type: ai.BlockText, Text: text}}}
}

func assistantMessage(text string) ai.Message {
	return ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: text}}}
}

func longText(s string) string {
	return strings.Repeat(s+" ", 50)
}

func testSession(t *testing.T, texts ...string) *session.Memory {
	t.Helper()
	m := session.NewMemory()
	for i, text := range texts {
		role := ai.RoleUser
		if i%2 == 1 {
			role = ai.RoleAssistant
		}
		if err := m.AppendMessage(ai.Message{Role: role, Content: []ai.Block{{Type: ai.BlockText, Text: text}}}); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func TestCompactReducesContext(t *testing.T) {
	provider := &fakeProvider{summary: "SUMMARY"}
	sess := testSession(t, longText("u1"), longText("a1"), longText("u2"), longText("a2"), "u3", "a3")

	result, err := Compact(context.Background(), provider, sess, Options{
		ContextWindow:    1000,
		ReserveTokens:    10,
		KeepRecentTokens: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Compacted {
		t.Fatalf("result = %+v", result)
	}
	if result.TokensBefore <= result.TokensAfter {
		t.Fatalf("tokens = %d -> %d", result.TokensBefore, result.TokensAfter)
	}

	ctx := sess.Context()
	if len(ctx) != 3 {
		t.Fatalf("context = %d", len(ctx))
	}
	if !strings.Contains(ctx[0].Text(), "SUMMARY") {
		t.Fatalf("summary = %q", ctx[0].Text())
	}
	if ctx[1].Text() != "u3" || ctx[2].Text() != "a3" {
		t.Fatalf("context = %+v", ctx)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("summary requests = %d", len(provider.requests))
	}
	if len(provider.requests[0].Tools) != 0 {
		t.Fatal("summary request should not have tools")
	}
	if !strings.Contains(provider.requests[0].System, "summarize a coding session") {
		t.Fatalf("system = %q", provider.requests[0].System)
	}
}

func TestMaybeSkipsBelowThreshold(t *testing.T) {
	provider := &fakeProvider{summary: "SUMMARY"}
	sess := testSession(t, "u1", "a1")
	result, err := Maybe(context.Background(), provider, sess, Options{
		ContextWindow:    1000,
		ReserveTokens:    10,
		KeepRecentTokens: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Compacted || len(provider.requests) != 0 {
		t.Fatalf("result = %+v requests = %d", result, len(provider.requests))
	}
}

func TestMaybeCompactsAboveThreshold(t *testing.T) {
	provider := &fakeProvider{summary: "SUMMARY"}
	sess := testSession(t, longText("u1"), longText("a1"), longText("u2"), longText("a2"), "u3", "a3")
	result, err := Maybe(context.Background(), provider, sess, Options{
		ContextWindow:    5,
		ReserveTokens:    1,
		KeepRecentTokens: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Compacted {
		t.Fatalf("result = %+v", result)
	}
}

func TestFindCutSkipsToolResults(t *testing.T) {
	entries := []session.Entry{
		{Type: session.EntryMessage, ID: "1", Message: &[]ai.Message{userMessage("u")}[0]},
		{Type: session.EntryMessage, ID: "2", Message: &ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{
			Type:     ai.BlockToolCall,
			ToolCall: &ai.ToolCall{ID: "c1", Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)},
		}}}},
		{Type: session.EntryMessage, ID: "3", Message: &ai.Message{Role: ai.RoleTool, Content: []ai.Block{{Type: ai.BlockText, Text: "data"}}}},
	}
	if cut := findCut(entries, 0); cut != 1 {
		t.Fatalf("cut = %d", cut)
	}
}

func TestNoGainDoesNotWrite(t *testing.T) {
	provider := &fakeProvider{summary: strings.Repeat("x", 2000)}
	sess := testSession(t, longText("u1"), longText("a1"), longText("u2"), longText("a2"), "u3", "a3")
	result, err := Compact(context.Background(), provider, sess, Options{
		ContextWindow:    1000,
		ReserveTokens:    10,
		KeepRecentTokens: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.NoGain || result.Compacted {
		t.Fatalf("result = %+v", result)
	}
	for _, entry := range sess.Entries() {
		if entry.Type == session.EntryCompaction {
			t.Fatal("no compaction entry should be written")
		}
	}
}

func TestEmptySummaryFails(t *testing.T) {
	provider := &fakeProvider{summary: ""}
	sess := testSession(t, "u1", "a1", "u2", "a2")
	_, err := Compact(context.Background(), provider, sess, Options{
		ContextWindow:    1000,
		ReserveTokens:    10,
		KeepRecentTokens: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("error = %v", err)
	}
}

func TestCollectFiles(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleAssistant, Content: []ai.Block{
			{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{Name: "read", Arguments: json.RawMessage(`{"path":"b.txt"}`)}},
			{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{Name: "read", Arguments: json.RawMessage(`{"path":"a.txt"}`)}},
			{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{Name: "edit", Arguments: json.RawMessage(`{"path":"c.txt"}`)}},
			{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{Name: "write", Arguments: json.RawMessage(`{"path":"d.txt"}`)}},
		}},
	}
	read, modified := collectFiles(msgs)
	if strings.Join(read, ",") != "a.txt,b.txt" {
		t.Fatalf("read = %v", read)
	}
	if strings.Join(modified, ",") != "c.txt,d.txt" {
		t.Fatalf("modified = %v", modified)
	}
}

func TestEstimateText(t *testing.T) {
	if got := estimateText(""); got != 0 {
		t.Fatalf("empty = %d", got)
	}
	if got := estimateText("abcd"); got != 1 {
		t.Fatalf("ascii = %d", got)
	}
	if got := estimateText("中文"); got != 2 {
		t.Fatalf("cjk = %d", got)
	}
}

func TestEstimateContextUsesUsage(t *testing.T) {
	msgs := []ai.Message{userMessage("aaaa"), userMessage("bbbb"), userMessage("cccc")}
	got := estimateContext(msgs, 100, 2)
	if got != 101 {
		t.Fatalf("estimate = %d", got)
	}
}
