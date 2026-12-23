package tui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/prompt"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

func TestReseedRestoresLastAssistant(t *testing.T) {
	mem := session.NewMemory()
	if err := mem.AppendMessage(ai.UserMessage("question")); err != nil {
		t.Fatal(err)
	}
	if err := mem.AppendMessage(ai.Message{
		Role:    ai.RoleAssistant,
		Content: []ai.Block{{Type: ai.BlockText, Text: "answer"}},
	}); err != nil {
		t.Fatal(err)
	}
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(mem)
	m := testModel(t, Config{Agent: ag, Cwd: "/tmp"})
	if m.lastAssistant != "answer" {
		t.Fatalf("lastAssistant = %q, want answer", m.lastAssistant)
	}
	m.lastAssistant = ""
	m.reseed()
	if m.lastAssistant != "answer" {
		t.Fatalf("reseed lastAssistant = %q, want answer", m.lastAssistant)
	}
	if cmd := m.cmdCopy(""); cmd == nil {
		t.Fatal("copy should be available after reseed")
	}
}

func TestCommandsBlockedWhileRunning(t *testing.T) {
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(session.NewMemory())
	ag.ConfigureThinking("low", map[string]json.RawMessage{
		"low":  json.RawMessage("\"low\""),
		"high": json.RawMessage("\"high\""),
	})

	switches := 0
	m := testModel(t, Config{
		Agent: ag,
		Model: "m1",
		Models: []ModelChoice{
			{Selector: "p/m1", ID: "m1"},
			{Selector: "p/m2", ID: "m2"},
		},
		SwitchModel: func(string) (ModelInfo, error) {
			switches++
			return ModelInfo{Label: "m2", Provider: "p"}, nil
		},
		Cwd: "/tmp",
	})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.running = true

	m.cmdModel("")
	if m.picker != nil {
		t.Fatal("model picker should not open while running")
	}
	m.cmdModel("p/m2")
	if switches != 0 {
		t.Fatalf("switchModel called %d times while running", switches)
	}
	m.cmdThink("high")
	if got := ag.ThinkingLevel(); got != "low" {
		t.Fatalf("thinking changed while running: %q", got)
	}
	m.cmdName("renamed")
	if got := ag.SessionName(); got != "" {
		t.Fatalf("session renamed while running: %q", got)
	}
	historyLen := len(m.history)
	m.submitDisplay("hello", "hello", "")
	if len(m.history) != historyLen {
		t.Fatal("submitDisplay started a second turn while running")
	}

	skillPath := t.TempDir() + "/SKILL.md"
	if err := os.WriteFile(skillPath, []byte("---\nname: demo\ndescription: d\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runSeq := m.runSeq
	m.runSkill(prompt.Skill{Name: "demo", Path: skillPath}, "")
	if m.runSeq != runSeq {
		t.Fatal("runSkill started a second turn while running")
	}
}

func TestCommandsBlockedDuringBackgroundTask(t *testing.T) {
	mem := session.NewMemory()
	if err := mem.AppendMessage(ai.UserMessage("keep me")); err != nil {
		t.Fatal(err)
	}
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(mem)
	reloads := 0
	m := testModel(t, Config{
		Agent: ag,
		Cwd:   "/tmp",
		Reload: func() ReloadResult {
			reloads++
			return ReloadResult{}
		},
	})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.status = "compacting"

	m.cmdNew("")
	if len(ag.Messages()) != 1 {
		t.Fatal("cmdNew reset the session during background compaction")
	}
	if cmd := m.cmdCompact("note"); cmd != nil {
		t.Fatal("cmdCompact started a second compaction")
	}
	m.cmdReload("")
	if reloads != 0 {
		t.Fatal("reload ran during background compaction")
	}
	m.cmdFork("missing")
	if m.tree != nil {
		t.Fatal("tree opened during background compaction")
	}
	if len(m.toasts) == 0 || !strings.Contains(m.toasts[len(m.toasts)-1].text, "后台任务") {
		t.Fatalf("toasts = %+v", m.toasts)
	}
}

func TestCycleModelMatchesProviderWhenIDsCollide(t *testing.T) {
	var switched string
	m := testModel(t, Config{
		Model:    "shared",
		Provider: "p2",
		Models: []ModelChoice{
			{Selector: "p1/shared", ID: "shared"},
			{Selector: "p2/shared", ID: "shared"},
		},
		SwitchModel: func(selector string) (ModelInfo, error) {
			switched = selector
			return ModelInfo{Label: "shared", Provider: "p1"}, nil
		},
	})
	if cmd := m.cycleModel(1); cmd != nil {
		_ = cmd()
	}
	if switched != "p1/shared" {
		t.Fatalf("switched = %q, want p1/shared", switched)
	}
}

func TestRenameCurrentSessionFromPicker(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	mgr, err := session.NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.AppendMessage(ai.UserMessage("hello")); err != nil {
		t.Fatal(err)
	}
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(mgr)
	m := testModel(t, Config{Agent: ag, Home: home, Cwd: cwd})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	m.cmdResume("")
	p := m.picker
	if p == nil {
		t.Fatal("expected resume picker")
	}
	if handled, _ := p.onKey(m, "ctrl+r"); !handled {
		t.Fatal("ctrl+r was not handled")
	}
	if m.prompt == nil {
		t.Fatal("expected rename prompt")
	}
	m.prompt.value = "renamed"
	m.handlePromptKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := ag.SessionName(); got != "renamed" {
		t.Fatalf("session name = %q, want renamed", got)
	}
}

func TestResumeCurrentSessionIsRejected(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	mgr, err := session.NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.AppendMessage(ai.UserMessage("hello")); err != nil {
		t.Fatal(err)
	}
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(mgr)
	m := testModel(t, Config{Agent: ag, Home: home, Cwd: cwd})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	m.cmdResume("")
	if m.picker == nil {
		t.Fatal("expected resume picker")
	}
	if len(m.picker.items) == 0 {
		t.Fatal("expected current session in picker")
	}
	cmd := m.picker.handleKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("selecting current session should not return a command")
	}
	if !strings.Contains(m.toasts[len(m.toasts)-1].text, "already") {
		t.Fatalf("toasts = %+v", m.toasts)
	}
}
