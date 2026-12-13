package tui

import (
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
