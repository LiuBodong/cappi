package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
)

func TestMouseClickTogglesToolBlock(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	tool := &block{
		kind:       blockTool,
		toolName:   "bash",
		toolArgs:   "ls",
		toolDone:   true,
		toolOutput: "line1\nline2\nline3\nline4\nline5\nline6",
		toolDur:    time.Millisecond,
	}
	m.addFinal(tool)

	start := -1
	for _, r := range m.ranges {
		if r.block == tool {
			start = r.start
			break
		}
	}
	if start < 0 {
		t.Fatal("tool range not recorded")
	}
	headerRows := 1
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: start + headerRows, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: start + headerRows, Button: tea.MouseLeft})
	if !tool.expanded {
		t.Fatal("click did not expand tool block")
	}
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: start + headerRows, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: start + headerRows, Button: tea.MouseLeft})
	if tool.expanded {
		t.Fatal("second click did not collapse tool block")
	}
}

// 工具块的可点击范围必须落在它真实渲染的行上，不能随前面的块累计下移。
func TestToolClickHitAreaMatchesRendering(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	for i := 0; i < 4; i++ {
		m.addFinal(&block{kind: blockInfo, rendered: fmt.Sprintf("info-%d", i)})
	}
	tool := &block{
		kind:       blockTool,
		toolName:   "bash",
		toolArgs:   "ls",
		toolDone:   true,
		toolOutput: "line1\nline2\nline3\nline4\nline5\nline6",
		toolDur:    time.Millisecond,
	}
	m.addFinal(tool)
	m.addFinal(&block{kind: blockInfo, rendered: "after"})

	toolLine := -1
	for i, line := range m.contentLines() {
		if strings.Contains(stripANSI(line), "bash(ls)") {
			toolLine = i
			break
		}
	}
	if toolLine < 0 {
		t.Fatalf("tool line not found: %v", m.contentLines())
	}
	wantStart := -1
	for row, vr := range m.visualRows() {
		if vr.line == toolLine && vr.startRune == 0 {
			wantStart = row
			break
		}
	}
	if wantStart < 0 {
		t.Fatal("tool visual row not found")
	}
	var got *blockRange
	for i := range m.ranges {
		if m.ranges[i].block == tool {
			got = &m.ranges[i]
			break
		}
	}
	if got == nil {
		t.Fatal("tool range not recorded")
	}
	if got.start != wantStart {
		t.Fatalf("tool range start = %d, rendered row = %d", got.start, wantStart)
	}

	// 和 View 实际输出的屏幕行对照。
	screenRow := -1
	for i, line := range strings.Split(stripANSI(m.View().Content), "\n") {
		if strings.Contains(line, "bash(ls)") {
			screenRow = i
			break
		}
	}
	if screenRow < 0 {
		t.Fatal("tool line not on screen")
	}
	y := wantStart - m.viewport.YOffset() + 1
	if screenRow != y {
		t.Fatalf("tool rendered at screen row %d, range says %d", screenRow, y)
	}

	// 点击工具块的总结行和标题行都应该切换展开。
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: screenRow + 1, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: screenRow + 1, Button: tea.MouseLeft})
	if !tool.expanded {
		t.Fatal("click on tool summary row should expand")
	}
	_, _ = m.Update(tea.MouseClickMsg{X: 2, Y: screenRow, Button: tea.MouseLeft})
	_, _ = m.Update(tea.MouseReleaseMsg{X: 2, Y: screenRow, Button: tea.MouseLeft})
	if tool.expanded {
		t.Fatal("second click on tool title row should collapse")
	}
}
