package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/config"
	"github.com/LiuBodong/cappi/internal/prompt"
)

func TestReloadAppliesEverything(t *testing.T) {
	calls := 0
	keymap := DefaultKeymap()
	m := testModel(t, Config{
		Cwd: "/tmp",
		Reload: func() ReloadResult {
			calls++
			return ReloadResult{
				Skills: []prompt.Skill{{Name: "demo", Description: "d", Path: "/tmp/SKILL.md"}},
				Agents: []prompt.ProjectInstructions{{Path: "/tmp/AGENTS.md"}},
				Models: []ModelChoice{{Selector: "p/m2", ID: "m2", Name: "M2"}},
				Model: &ModelInfo{
					Label: "m2", Provider: "p", ContextWindow: 200000, SupportsImages: true,
				},
				UI: config.TUIConfig{
					Header:       false,
					CursorStyle:  "bar",
					HideThinking: true,
					Icons:        config.IconConfig{Mode: "unicode"},
				},
				Keymap:        keymap,
				BranchSummary: config.BranchSummary{Enabled: true, SkipPrompt: true},
			}
		},
	})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	if cmd := m.executeInput("/reload"); cmd != nil {
		t.Fatal("reload should not return a command")
	}
	if calls != 1 {
		t.Fatalf("reload calls = %d", calls)
	}
	if len(m.cfg.Skills) != 1 || m.cfg.Skills[0].Name != "demo" {
		t.Fatalf("skills = %+v", m.cfg.Skills)
	}
	if len(m.cfg.Agents) != 1 || len(m.cfg.Models) != 1 {
		t.Fatalf("agents = %+v models = %+v", m.cfg.Agents, m.cfg.Models)
	}
	if m.cfg.Model != "m2" || m.cfg.Provider != "p" || !m.cfg.SupportsImages || m.cfg.ContextWindow != 200000 {
		t.Fatalf("model = %s provider = %s images = %v window = %d",
			m.cfg.Model, m.cfg.Provider, m.cfg.SupportsImages, m.cfg.ContextWindow)
	}
	if m.ui.Header || m.ui.CursorStyle != "bar" || !m.hideThinking {
		t.Fatalf("ui = %+v hideThinking = %v", m.ui, m.hideThinking)
	}
	if m.keymap != keymap {
		t.Fatal("keymap not replaced")
	}
	if !m.cfg.BranchSummary.Enabled || !m.cfg.BranchSummary.SkipPrompt {
		t.Fatalf("branch summary = %+v", m.cfg.BranchSummary)
	}
	if len(m.toasts) == 0 || !strings.Contains(m.toasts[len(m.toasts)-1].text, "reloaded") {
		t.Fatalf("toasts = %+v", m.toasts)
	}
}

func TestReloadBlockedWhileRunning(t *testing.T) {
	calls := 0
	m := testModel(t, Config{
		Cwd: "/tmp",
		Reload: func() ReloadResult {
			calls++
			return ReloadResult{}
		},
	})
	m.running = true
	m.executeInput("/reload")
	if calls != 0 {
		t.Fatal("reload should not run while a turn is active")
	}
	if len(m.toasts) == 0 || !strings.Contains(m.toasts[len(m.toasts)-1].text, "运行") {
		t.Fatalf("toasts = %+v", m.toasts)
	}
}
