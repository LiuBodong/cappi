package tui

import (
	"context"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

type fixedUsageProvider struct{ input int }

func (p fixedUsageProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	return ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: "ok"}},
		Usage:      ai.Usage{Input: p.input, Total: p.input},
		StopReason: ai.StopStop,
	}, nil
}

// 验证底栏读的是估算后的上下文大小，并且颜色落在渐变区间里。
func TestContextSegmentFollowsEstimatedTokens(t *testing.T) {
	ag := agent.New(fixedUsageProvider{input: 200000}, tools.NewRegistry(), "sys", 100, 5)
	ag.AttachSession(session.NewMemory())
	if _, err := ag.Run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	m := testModel(t, Config{Agent: ag, Cwd: "/tmp", Model: "m", ContextWindow: 262144})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	out := m.contextSegment(false)
	plain := stripANSI(out)
	if !strings.Contains(plain, "76%") {
		t.Fatalf("context segment = %q, want 76%%", plain)
	}
	// 76% 位于 70% 黄和 90% 红之间，应该是插值色而不是两个端点色。
	if strings.Contains(out, "38;2;214;223;126m76%") || strings.Contains(out, "38;2;232;140;125m76%") {
		t.Fatal("percentage should use an interpolated color")
	}
	if !strings.Contains(out, "38;2;") {
		t.Fatalf("context segment has no color: %q", out)
	}
}
