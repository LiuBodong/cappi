package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
)

func thinkingClick(t *testing.T, m *Model, b *block) {
	t.Helper()
	y := -1
	for i := range m.ranges {
		if m.ranges[i].block == b {
			y = m.ranges[i].start - m.viewport.YOffset() + 1
			break
		}
	}
	if y < 0 {
		t.Fatal("thinking range not found")
	}
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: y, Button: tea.MouseLeft})
}

func TestThinkingClickToggles(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	b := &block{kind: blockThinking, text: "step one\nstep two\nstep three", final: true}
	m.addFinal(b)

	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "step one") {
		t.Fatalf("thinking should start expanded:\n%s", got)
	}
	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "● think") {
		t.Fatalf("missing thinking marker:\n%s", got)
	}

	thinkingClick(t, m, b)
	if b.thinking != thinkingClosed {
		t.Fatalf("state = %v, want closed", b.thinking)
	}
	// 折叠后只保留末行预览，首行不再出现。
	if got := stripANSI(m.renderBlock(b)); strings.Contains(got, "step one") || !strings.Contains(got, "think") {
		t.Fatalf("collapsed rendering:\n%s", got)
	}

	thinkingClick(t, m, b)
	if b.thinking != thinkingOpen {
		t.Fatalf("state = %v, want open", b.thinking)
	}
	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "step one") {
		t.Fatalf("expanded rendering:\n%s", got)
	}
}

// 全局隐藏思考时，单击可以单独展开某个思考块。
func TestThinkingClickOverridesHidden(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	m.hideThinking = true
	b := &block{kind: blockThinking, text: "secret first line\npeek line", final: true}
	m.addFinal(b)

	if got := stripANSI(m.renderBlock(b)); strings.Contains(got, "secret first line") {
		t.Fatalf("thinking should start hidden:\n%s", got)
	}
	thinkingClick(t, m, b)
	if b.thinking != thinkingOpen {
		t.Fatalf("state = %v, want open", b.thinking)
	}
	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "secret first line") {
		t.Fatalf("click should expand hidden thinking:\n%s", got)
	}
}

// 思考中行首是旋转指示，完成后才变成实心圆。
func TestThinkingMarkerStates(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.width = 60
	streaming := &block{kind: blockThinking, text: "hmm"}
	out := stripANSI(m.renderBlock(streaming))
	if strings.Contains(out, "●") {
		t.Fatalf("streaming thinking should not show solid circle:\n%s", out)
	}
	if !strings.Contains(out, "think") {
		t.Fatalf("missing think title:\n%s", out)
	}

	streaming.final = true
	out = stripANSI(m.renderThinking(streaming))
	if !strings.Contains(out, "● think") {
		t.Fatalf("finished thinking should show solid circle:\n%s", out)
	}
}
