package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func TestToastOverlayTopRight(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.addNotice("copied 12 characters")
	view := m.View()
	lines := strings.Split(view.Content, "\n")
	if len(lines) < 2 {
		t.Fatal("view too short")
	}
	first := stripANSI(lines[0])
	if !strings.Contains(first, "copied 12 characters") {
		t.Fatalf("toast missing from first line: %q", first)
	}
	if width := lipgloss.Width(lines[0]); width != 80 {
		t.Fatalf("toast line width = %d: %q", width, first)
	}
}

func TestToastOverlayWithCJK(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.addNotice("粘贴图片: 剪贴板里没有图片（需要 wl-paste 或 xclip）")
	lines := strings.Split(m.View().Content, "\n")
	if width := lipgloss.Width(lines[0]); width != 80 {
		t.Fatalf("toast line width = %d: %q", width, stripANSI(lines[0]))
	}
}

func TestToastExpires(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.addNotice("short lived")
	if len(m.toasts) != 1 {
		t.Fatalf("toasts = %d", len(m.toasts))
	}
	m.toasts[0].until = time.Now().Add(-time.Second)
	m.pruneToasts()
	if len(m.toasts) != 0 {
		t.Fatal("expired toast kept")
	}
}
