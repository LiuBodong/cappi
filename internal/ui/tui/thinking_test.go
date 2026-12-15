package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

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
	// 折叠后只保留末行预览和展开提示，首行不再出现。
	if got := stripANSI(m.renderBlock(b)); strings.Contains(got, "step one") || !strings.Contains(got, "think") {
		t.Fatalf("collapsed rendering:\n%s", got)
	}
	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "已折叠") || !strings.Contains(got, "ctrl+t") {
		t.Fatalf("collapsed rendering should hint expansion:\n%s", got)
	}

	thinkingClick(t, m, b)
	if b.thinking != thinkingOpen {
		t.Fatalf("state = %v, want open", b.thinking)
	}
	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "step one") || strings.Contains(got, "已折叠") {
		t.Fatalf("expanded rendering:\n%s", got)
	}
}

// 全局隐藏思考时，单击可以单独展开某个思考块。
func TestThinkingClickOverridesHidden(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	m.hideThinking = true
	b := &block{kind: blockThinking, text: "secret first line\nmiddle line\npeek line", final: true}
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

// 设置面板切换“隐藏思考”立即生效；ctrl+t 临时切换并同步面板值。
func TestHideThinkingAppliesFromSettingsAndKey(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	b := &block{kind: blockThinking, text: "secret one\nmiddle\npeek", final: true}
	m.addFinal(b)

	m.ui.HideThinking = true
	m.saveSettings()
	if !m.hideThinking {
		t.Fatal("saveSettings should apply hideThinking")
	}
	if got := stripANSI(m.renderBlock(b)); strings.Contains(got, "secret one") {
		t.Fatalf("thinking should be hidden:\n%s", got)
	}

	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if m.hideThinking {
		t.Fatal("ctrl+t should unhide thinking")
	}
	if m.ui.HideThinking {
		t.Fatal("ctrl+t should sync the settings value")
	}
}

// 设置面板里的“思考预览行数”和“图标模式”要穿透思考块的渲染缓存立即生效。
func TestThinkingSettingsApplyToCachedBlocks(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	b := &block{kind: blockThinking, text: "one\ntwo\nthree", final: true, thinking: thinkingClosed}
	m.addFinal(b)

	// 建立折叠状态下的渲染缓存（默认预览 1 行）。
	if got := stripANSI(m.renderBlock(b)); strings.Contains(got, "two") || !strings.Contains(got, "three") {
		t.Fatalf("initial peek = 1 line:\n%s", got)
	}

	m.ui.ThinkingPeek.Lines = 2
	m.saveSettings()
	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "two") || !strings.Contains(got, "three") {
		t.Fatalf("peek lines setting should apply immediately:\n%s", got)
	}

	m.ui.Icons.Mode = "ascii"
	m.saveSettings()
	if got := stripANSI(m.renderBlock(b)); !strings.Contains(got, "* think") {
		t.Fatalf("icon mode should apply immediately:\n%s", got)
	}
}

// 内容太短的块没有可藏的内容，不响应折叠（含全局快捷键）。
func TestShortBlocksDoNotFold(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	think := &block{kind: blockThinking, text: "only line", final: true}
	tool := &block{kind: blockTool, toolName: "bash", toolArgs: "ls", toolDone: true, toolOutput: "1\n2", toolDur: time.Millisecond}
	m.addFinal(think)
	m.addFinal(tool)

	// 全局隐藏思考对短块豁免。
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if got := stripANSI(m.renderBlock(think)); !strings.Contains(got, "only line") {
		t.Fatalf("short thinking should stay expanded:\n%s", got)
	}
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})

	y := -1
	for i := range m.ranges {
		if m.ranges[i].block == tool {
			y = m.ranges[i].start - m.viewport.YOffset() + 1
			break
		}
	}
	if y < 0 {
		t.Fatal("tool range not found")
	}
	thinkingClick(t, m, think)
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: y, Button: tea.MouseLeft})
	if think.thinking != thinkingDefault {
		t.Fatalf("short thinking should not fold, state = %v", think.thinking)
	}
	if tool.expanded {
		t.Fatal("short tool should not expand")
	}
}

// 输入框底栏提示要带工具/思考的展开收起快捷键。
func TestEditorHintMentionsBlockShortcuts(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	lines, _ := m.editorPanel()
	bottom := stripANSI(lines[len(lines)-1])
	if !strings.Contains(bottom, "ctrl+o") || !strings.Contains(bottom, "ctrl+t") {
		t.Fatalf("editor hint missing block shortcuts:\n%s", bottom)
	}
}

// 输出中的思考块在点击期间会继续增长并滚动视口，原地单击不能变成拖选复制。
func TestClickDuringStreamingThinkingTogglesWithoutCopy(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	m.blocks = nil
	m.current = nil
	m.historyBuf = ""
	m.rebuildHistory()
	m.addFinal(&block{kind: blockInfo, rendered: "info"})
	m.running = true
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("think line %02d", i)
	}
	m.current = &block{kind: blockThinking, text: strings.Join(lines, "\n")}
	m.blocks = append(m.blocks, m.current)
	m.refreshViewport()

	y := m.viewport.Height()
	_, cmd := m.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	if cmd != nil {
		t.Fatal("mouse click should not run a command")
	}
	m.current.text += "\nthink line 40\nthink line 41\nthink line 42"
	m.current.rendered = ""
	m.refreshViewport()

	_, cmd = m.Update(tea.MouseReleaseMsg{X: 2, Y: y, Button: tea.MouseLeft})
	if cmd != nil {
		t.Fatal("click during streaming thinking should not copy")
	}
	for _, toast := range m.toasts {
		if strings.Contains(toast.text, "copied") {
			t.Fatalf("unexpected copy toast: %+v", m.toasts)
		}
	}
	if m.current.thinking != thinkingClosed {
		t.Fatalf("thinking state = %v, want closed", m.current.thinking)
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
