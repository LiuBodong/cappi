package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

type scriptedProvider struct {
	replies  []string
	requests []ai.Request
}

func (s *scriptedProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	s.requests = append(s.requests, req)
	text := s.replies[0]
	s.replies = s.replies[1:]
	if onDelta != nil {
		onDelta(ai.Delta{Kind: ai.DeltaText, Text: text})
	}
	return ai.Message{
		Role:    ai.RoleAssistant,
		Content: []ai.Block{{Type: ai.BlockText, Text: text}},
	}, nil
}

func TestLineConversationAndNew(t *testing.T) {
	provider := &scriptedProvider{replies: []string{"first", "second"}}
	ag := agent.New(provider, tools.NewRegistry(), "sys", 100, 10)
	out := &bytes.Buffer{}
	line := &Line{
		cfg: Config{
			Version: "test",
			Model:   "test-model",
			Cwd:     "/tmp",
			Agent:   ag,
		},
		in:  strings.NewReader("/new\nagain\n/quit\n"),
		out: out,
	}

	if err := line.run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}

	text := out.String()
	for _, want := range []string{"cappi test", "model  test-model", "> hi", "first", "new conversation", "second"} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q:\n%s", want, text)
		}
	}

	if len(provider.requests) != 2 {
		t.Fatalf("requests = %d", len(provider.requests))
	}
	if len(provider.requests[0].Messages) != 1 {
		t.Fatalf("first request messages = %d", len(provider.requests[0].Messages))
	}
	if len(provider.requests[1].Messages) != 1 {
		t.Fatalf("second request messages = %d, /new should clear history", len(provider.requests[1].Messages))
	}
	if got := provider.requests[1].Messages[0].Text(); got != "again" {
		t.Fatalf("second request text = %q", got)
	}
}

type thinkingProvider struct{}

func (p *thinkingProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	if onDelta != nil {
		onDelta(ai.Delta{Kind: ai.DeltaThinking, Text: "plan"})
		onDelta(ai.Delta{Kind: ai.DeltaText, Text: "answer"})
	}
	return ai.Message{
		Role: ai.RoleAssistant,
		Content: []ai.Block{
			{Type: ai.BlockThinking, Text: "plan"},
			{Type: ai.BlockText, Text: "answer"},
		},
		StopReason: ai.StopStop,
	}, nil
}

func ptr(s string) *string { return &s }

func TestLineShowsThinkingAndToggle(t *testing.T) {
	ag := agent.New(&thinkingProvider{}, tools.NewRegistry(), "sys", 100, 10)
	ag.ConfigureThinking("low", map[string]json.RawMessage{
		"off": json.RawMessage("\"none\""),
		"low": json.RawMessage("\"low\""),
	})
	out := &bytes.Buffer{}
	line := &Line{
		cfg: Config{
			Version: "test",
			Model:   "test-model",
			Cwd:     "/tmp",
			Agent:   ag,
		},
		in:  strings.NewReader("/think off\n/quit\n"),
		out: out,
	}

	if err := line.run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"think  low", "… plan", "answer", "thinking: off"} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q:\n%s", want, text)
		}
	}
}

func TestLineSessionShowsUsage(t *testing.T) {
	mem := session.NewMemory()
	if err := mem.AppendMessage(ai.Message{Role: ai.RoleAssistant, Usage: ai.Usage{Input: 10, Output: 5, CacheRead: 2, Total: 15}}); err != nil {
		t.Fatal(err)
	}
	ag := agent.New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 10)
	ag.AttachSession(mem)
	out := &bytes.Buffer{}
	line := &Line{
		cfg: Config{Version: "test", Model: "test-model", Cwd: "/tmp", Agent: ag},
		in:  strings.NewReader("/session\n/quit\n"),
		out: out,
	}
	if err := line.run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tokens   input 10  output 5  cache 2  total 15") {
		t.Fatalf("output = %s", out.String())
	}
}

func TestLineResumePicker(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := session.NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(ai.UserMessage("hello")); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	ag := agent.New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 10)
	defer ag.Close()
	out := &bytes.Buffer{}
	line := &Line{
		cfg: Config{
			Version: "test",
			Model:   "test-model",
			Cwd:     cwd,
			Home:    home,
			Agent:   ag,
		},
		in:  strings.NewReader("/resume\n1\n/quit\n"),
		out: out,
	}
	if err := line.run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	text := out.String()
	for _, want := range []string{"select 1-N", "resumed", "1 messages"} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q:\n%s", want, text)
		}
	}
	msgs := ag.Messages()
	if len(msgs) != 1 || msgs[0].Text() != "hello" {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestLineTreeAndFork(t *testing.T) {
	mem := session.NewMemory()
	_ = mem.AppendMessage(ai.UserMessage("u1"))
	_ = mem.AppendMessage(ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "a1"}}})
	_ = mem.AppendMessage(ai.UserMessage("u2"))

	ag := agent.New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 10)
	ag.AttachSession(mem)
	entries, _ := ag.Tree()
	if len(entries) < 2 {
		t.Fatalf("entries = %d", len(entries))
	}

	out := &bytes.Buffer{}
	line := &Line{
		cfg: Config{Version: "test", Model: "test-model", Cwd: "/tmp", Agent: ag},
		in:  strings.NewReader("/tree\n/fork " + entries[1].ID + "\n/quit\n"),
		out: out,
	}
	if err := line.run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{entries[1].ID, "forked at", "2 messages"} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q:\n%s", want, text)
		}
	}
	if msgs := ag.Messages(); len(msgs) != 2 || msgs[1].Text() != "a1" {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestLineModelPicker(t *testing.T) {
	var selected string
	ag := agent.New(&scriptedProvider{}, tools.NewRegistry(), "sys", 100, 10)
	out := &bytes.Buffer{}
	line := &Line{
		cfg: Config{
			Version: "test",
			Model:   "m1",
			Cwd:     "/tmp",
			Agent:   ag,
			Models: []ModelChoice{
				{Selector: "p/m1", ID: "m1", Name: "one"},
				{Selector: "p/m2", ID: "m2", Name: "two"},
			},
			SwitchModel: func(selector string) (string, error) {
				selected = selector
				return "m2", nil
			},
		},
		in:  strings.NewReader("/model\n2\n/quit\n"),
		out: out,
	}
	if err := line.run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if selected != "p/m2" {
		t.Fatalf("selected = %q", selected)
	}
	if !strings.Contains(out.String(), "model m2") {
		t.Fatalf("output = %s", out.String())
	}
	if line.cfg.Model != "m2" {
		t.Fatalf("current model = %q", line.cfg.Model)
	}
}
