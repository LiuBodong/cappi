package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestPanelWidths(t *testing.T) {
	theme := themeFor(true)
	for _, width := range []int{12, 40, 80} {
		lines := panel("cappi 0.1.0", "enter 发送", []string{"hello", "世界，这是一个很长的行需要被截断", ""}, width, theme.Border)
		if len(lines) != 5 {
			t.Fatalf("width %d: got %d lines", width, len(lines))
		}
		for i, line := range lines {
			if got := lipgloss.Width(line); got != width {
				t.Fatalf("width %d line %d = %d:\n%s", width, i, got, line)
			}
		}
		plain := stripANSI(strings.Join(lines, "\n"))
		if width == 12 && strings.Contains(plain, "被截断") {
			t.Fatalf("width %d: long line not truncated:\n%s", width, plain)
		}
	}
}

func TestPanelTitleAndHint(t *testing.T) {
	lines := panel("cappi", "hint", []string{"x"}, 40, themeFor(true).Border)
	plain := stripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "cappi") {
		t.Fatalf("missing title:\n%s", plain)
	}
	if !strings.Contains(plain, "hint") {
		t.Fatalf("missing hint:\n%s", plain)
	}
	if !strings.HasPrefix(plain, "╭") || !strings.HasSuffix(plain, "╯") {
		t.Fatalf("unexpected frame:\n%s", plain)
	}
}
