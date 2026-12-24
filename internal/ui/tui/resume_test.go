package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/session"
)

func testSessionInfos(n int) []session.Info {
	base := time.Date(2026, 12, 24, 9, 0, 0, 0, time.Local)
	infos := make([]session.Info, 0, n)
	for i := 0; i < n; i++ {
		infos = append(infos, session.Info{
			ID:       string(rune('a' + i)),
			Messages: i + 1,
			Modified: base.Add(-time.Duration(i) * time.Hour),
		})
	}
	return infos
}

func TestSessionPickerUpDownAndEnter(t *testing.T) {
	m := &sessionPicker{infos: testSessionInfos(3), theme: themeFor(true)}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := stripANSI(m.View().Content)
	if !strings.Contains(view, "恢复会话") || !strings.Contains(view, "a") {
		t.Fatalf("unexpected view:\n%s", view)
	}
	if !strings.Contains(view, "-> a") {
		t.Fatalf("first item should be selected:\n%s", view)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.index != 2 {
		t.Fatalf("index after two downs = %d, want 2", m.index)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.index != 1 {
		t.Fatalf("index after up = %d, want 1", m.index)
	}
	// 越界不会移出列表。
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.index != 0 {
		t.Fatalf("index should clamp at 0, got %d", m.index)
	}

	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter should return quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("enter cmd = %T, want tea.QuitMsg", cmd())
	}
}

func TestSessionPickerCancel(t *testing.T) {
	m := &sessionPicker{infos: testSessionInfos(2), theme: themeFor(true)}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !m.canceled {
		t.Fatal("esc should mark picker canceled")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("esc cmd = %T, want tea.QuitMsg", cmd())
	}
}

func TestSessionPickerScrollsToSelection(t *testing.T) {
	m := &sessionPicker{infos: testSessionInfos(15), theme: themeFor(true)}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if m.index != 14 {
		t.Fatalf("end index = %d, want 14", m.index)
	}
	view := stripANSI(m.View().Content)
	if !strings.Contains(view, "-> o") {
		t.Fatalf("last item should be visible and selected:\n%s", view)
	}
	if strings.Contains(view, "-> a") {
		t.Fatalf("first item should have scrolled out:\n%s", view)
	}
	if !strings.Contains(view, "15/15") {
		t.Fatalf("position indicator missing:\n%s", view)
	}
	// 最多显示 10 行列表项（标题 + 空行 + 10 项 + 位置行）。
	if lines := strings.Count(strings.TrimRight(view, "\n"), "\n") + 1; lines > 14 {
		t.Fatalf("view too tall: %d lines\n%s", lines, view)
	}
}
