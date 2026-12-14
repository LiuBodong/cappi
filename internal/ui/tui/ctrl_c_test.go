package tui

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
)

func TestCtrlCCancelsBeforeQuit(t *testing.T) {
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	for _, state := range []string{"idle", "draft", "running", "prompt"} {
		t.Run(state, func(t *testing.T) {
			m := testModel(t, Config{})
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			canceled := false
			switch state {
			case "draft":
				m.editor.SetValue("hello")
			case "running":
				m.running = true
				m.cancel = func() { canceled = true }
			case "prompt":
				m.openPrompt("name", "", nil)
			}
			_, cmd := m.Update(ctrlC)
			if cmd != nil || m.editor.Value() != "" || m.running || m.prompt != nil || (state == "running" && !canceled) {
				t.Fatal("first Ctrl+C should cancel the current operation and stay in the TUI")
			}
			if !strings.Contains(stripANSI(m.View().Content), "再按 Ctrl+C 退出") {
				t.Fatal("missing quit confirmation hint")
			}
			_, cmd = m.Update(ctrlC)
			if cmd == nil {
				t.Fatal("second Ctrl+C did not issue a command")
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("second Ctrl+C should quit")
			}
		})
	}
}

func TestCtrlCRequiresConsecutivePresses(t *testing.T) {
	m := testModel(t, Config{})
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	m.Update(ctrlC)
	repeat := ctrlC
	repeat.IsRepeat = true
	if _, cmd := m.Update(repeat); cmd != nil {
		t.Fatal("key repeat should not confirm quit")
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if _, cmd := m.Update(ctrlC); cmd != nil || m.editor.Value() != "" {
		t.Fatal("typing should disarm quit before canceling the new draft")
	}
	m.quitConfirmUntil = time.Now().Add(-time.Second)
	if _, cmd := m.Update(ctrlC); cmd != nil || !time.Now().Before(m.quitConfirmUntil) {
		t.Fatal("expired confirmation should start a new window")
	}
}
