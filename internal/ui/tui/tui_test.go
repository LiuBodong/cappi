package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

type fakeProvider struct {
	replies []ai.Message
}

func (f *fakeProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	if len(f.replies) == 0 {
		return ai.Message{}, errors.New("no replies left")
	}
	reply := f.replies[0]
	f.replies = f.replies[1:]
	for _, blk := range reply.Content {
		if blk.Type == ai.BlockText {
			onDelta(ai.Delta{Kind: ai.DeltaText, Text: blk.Text})
		}
	}
	return reply, nil
}

func TestSubmitRunsAgent(t *testing.T) {
	provider := &fakeProvider{replies: []ai.Message{{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: "hello from model"}},
		StopReason: ai.StopStop,
	}}}
	ag := agent.New(provider, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(session.NewMemory())

	m := testModel(t, Config{Agent: ag, Cwd: "/tmp", Model: "fake"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.editor.SetValue("hi")

	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.running {
		t.Fatal("expected running after submit")
	}

	drainCmds(t, m, cmd)

	if m.running {
		t.Fatal("still running after turn")
	}
	if m.lastAssistant != "hello from model" {
		t.Fatalf("lastAssistant = %q", m.lastAssistant)
	}
	if !strings.Contains(m.historyBuf, "hello") {
		t.Fatalf("transcript missing assistant text:\n%s", m.historyBuf)
	}
}

func TestPaletteEnterExecutesCommand(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	if m.cfg.Agent == nil {
		t.Fatal("missing agent")
	}

	m.editor.SetValue("/help")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		if msg := cmd(); msg != nil {
			_, _ = m.Update(msg)
		}
	}

	if !strings.Contains(m.historyBuf, "命令") {
		t.Fatalf("help output missing:\n%s", m.historyBuf)
	}
	if m.editor.Value() != "" {
		t.Fatalf("editor should be cleared, got %q", m.editor.Value())
	}
}

func TestEnterSendsAbsolutePathAsMessage(t *testing.T) {
	for _, input := range []string{"/data/xxx", "/model/config.json 帮我看看这个文件"} {
		t.Run(input, func(t *testing.T) {
			ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
			ag.AttachSession(session.NewMemory())
			m := testModel(t, Config{Agent: ag})
			m.editor.SetValue(input)

			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if !m.running || len(m.history) != 1 || m.history[0] != input {
				t.Fatalf("Enter should send %q as a user message, history = %v", input, m.history)
			}
			drainCmds(t, m, cmd)
		})
	}
}

func TestSeedsHistoryOnStartup(t *testing.T) {
	mem := session.NewMemory()
	if err := mem.AppendMessage(ai.UserMessage("earlier question")); err != nil {
		t.Fatal(err)
	}
	if err := mem.AppendMessage(ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: "earlier answer"}},
		StopReason: ai.StopStop,
	}); err != nil {
		t.Fatal(err)
	}

	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(mem)
	m := testModel(t, Config{Agent: ag, Cwd: "/tmp"})

	if !strings.Contains(m.historyBuf, "earlier question") {
		t.Fatalf("seeded transcript missing user message:\n%s", m.historyBuf)
	}
}

// drainCmds 执行 cmd 产生的消息（含 Batch），直到队列为空。
func drainCmds(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for i := 0; i < 10000 && len(queue) > 0; i++ {
		next := queue[0]
		queue = queue[1:]
		if next == nil {
			continue
		}
		msg := next()
		switch batch := msg.(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, batch...)
		default:
			_, follow := m.Update(msg)
			if follow != nil {
				queue = append(queue, follow)
			}
		}
	}
}
