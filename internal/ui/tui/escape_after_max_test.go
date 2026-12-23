package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

// maxTurnProvider 第一次返回工具调用，让 agent 达到 maxTurns；
// 第二次调用一直阻塞到 ctx 被取消，用来验证 Esc 能中断续跑。
type maxTurnProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *maxTurnProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	p.mu.Lock()
	call := p.calls
	p.calls++
	p.mu.Unlock()
	if call == 0 {
		return ai.Message{
			Role: ai.RoleAssistant,
			Content: []ai.Block{{
				Type:     ai.BlockToolCall,
				ToolCall: &ai.ToolCall{ID: "call-1", Name: "read", Arguments: json.RawMessage("{\"path\":\"missing.txt\"}")},
			}},
			StopReason: ai.StopToolCalls,
		}, nil
	}
	<-ctx.Done()
	return ai.Message{}, ctx.Err()
}

func (p *maxTurnProvider) Calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func drainRun(t *testing.T, m *Model, deadline time.Duration) {
	t.Helper()
	timeout := time.After(deadline)
	for m.running {
		ch := m.events
		if ch == nil {
			return
		}
		select {
		case msg, ok := <-ch:
			if !ok {
				return
			}
			if msg != nil {
				m.Update(msg)
			}
		case <-timeout:
			t.Fatal("run did not finish in time")
		}
	}
}

func TestEscapeStopsRunAfterMaxTurns(t *testing.T) {
	dir := t.TempDir()
	provider := &maxTurnProvider{}
	ag := agent.New(provider, tools.NewRegistry(tools.NewRead(dir, false)), "sys", 100, 1)
	m := testModel(t, Config{Agent: ag, Cwd: dir, Model: "m", ContextWindow: 100000})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	m.submit("hi", "")
	drainRun(t, m, 3*time.Second)
	if m.running {
		t.Fatal("first run should finish with a max-turns error")
	}

	m.submit("继续", "")
	deadline := time.Now().Add(3 * time.Second)
	for provider.Calls() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if provider.Calls() < 2 {
		t.Fatal("second run did not start")
	}
	if !m.running {
		t.Fatal("second run should be marked running")
	}
	// 上一轮迟到的 turnDone 不能把当前运行的 running/cancel 清掉。
	m.Update(turnDoneMsg{err: errors.New("reached max turns (1)"), run: 1})
	if !m.running {
		t.Fatal("stale turnDone should not stop the current run")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	drainRun(t, m, 3*time.Second)
	if m.running {
		t.Fatal("esc should stop the run after max turns")
	}
}

// floodProvider 模拟高速思考输出：一次请求里连发大量 delta，不给 UI 消费的机会。
type floodProvider struct {
	calls atomic.Int32
	emits atomic.Int32
	total int
}

func (p *floodProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	if p.calls.Add(1) > 1 {
		<-ctx.Done()
		return ai.Message{}, ctx.Err()
	}
	for i := 0; i < p.total; i++ {
		onDelta(ai.Delta{Kind: ai.DeltaThinking, Text: "\n"})
		p.emits.Add(1)
	}
	return ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: "done"}},
		StopReason: ai.StopStop,
	}, nil
}

func TestInterruptStopsFloodedThinking(t *testing.T) {
	provider := &floodProvider{total: 3000}
	ag := agent.New(provider, tools.NewRegistry(), "", 100, 5)
	m := testModel(t, Config{Agent: ag, Cwd: t.TempDir(), Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	// 不订阅事件，模拟界面来不及消费、事件通道被压满的情况。
	m.submit("hi", "")

	deadline := time.Now().Add(2 * time.Second)
	for provider.emits.Load() < 1000 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if provider.emits.Load() < 1000 {
		t.Fatal("provider did not flood the event channel")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.running {
		t.Fatal("esc should stop the run immediately")
	}
	if m.events != nil {
		t.Fatal("stale event channel should be detached")
	}
	if !strings.Contains(stripANSI(m.historyBuf), interruptText) {
		t.Fatalf("transcript is missing the cancel notice:\n%s", m.historyBuf)
	}

	deadline = time.Now().Add(2 * time.Second)
	for provider.emits.Load() < int32(provider.total) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := provider.emits.Load(); got < int32(provider.total) {
		t.Fatalf("emit stayed blocked after cancel: %d/%d", got, provider.total)
	}
}

func TestWaitEventDrainsBacklog(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	ch := make(chan tea.Msg, 8)
	m.events = ch
	m.runSeq = 1
	m.running = true
	for i := 0; i < 5; i++ {
		ch <- agentEventMsg{
			event: agent.MessageUpdate{Delta: ai.Delta{Kind: ai.DeltaThinking, Text: "x"}},
			run:   1,
		}
	}

	msg := m.waitEvent()()
	batch, ok := msg.(agentEventsMsg)
	if !ok {
		t.Fatalf("expected a batch, got %T", msg)
	}
	if len(batch.msgs) != 5 || len(ch) != 0 {
		t.Fatalf("batch=%d, remaining=%d; want 5/0", len(batch.msgs), len(ch))
	}
	_, cmd := m.Update(msg)
	if cmd == nil {
		t.Fatal("live run should resubscribe to events")
	}
	_, stale := m.Update(agentEventsMsg{msgs: []tea.Msg{
		agentEventMsg{event: agent.Notice{Text: "stale"}, run: 99},
	}})
	if stale != nil {
		t.Fatal("stale batch should not open another subscription")
	}
}
