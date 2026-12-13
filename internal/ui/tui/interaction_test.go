package tui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"cappi/internal/agent"
	"cappi/internal/ai"
	"cappi/internal/config"
	"cappi/internal/session"
	"cappi/internal/tools"
)

type blockingProvider struct {
	release chan struct{}
}

func (p *blockingProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	select {
	case <-p.release:
	case <-ctx.Done():
		return ai.Message{}, ctx.Err()
	}
	return ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "done"}}, StopReason: ai.StopStop}, nil
}

func TestEnterQueuesSteeringWhileRunning(t *testing.T) {
	provider := &blockingProvider{release: make(chan struct{})}
	ag := agent.New(provider, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(session.NewMemory())
	m := testModel(t, Config{Agent: ag, Cwd: "/tmp", Model: "fake"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.editor.SetValue("start")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.running {
		t.Fatal("expected running")
	}
	_ = cmd

	m.editor.SetValue("please adjust")
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if state := ag.QueueState(); state.Steering != 1 {
		t.Fatalf("queue = %+v", state)
	}
	if m.editor.Value() != "" {
		t.Fatalf("editor should clear after queueing, got %q", m.editor.Value())
	}
	if !strings.Contains(m.primarySegment(false), "steer 1") {
		t.Fatalf("status missing queue: %q", stripANSI(m.primarySegment(false)))
	}
	close(provider.release)
}

func TestSearchFindsAndJumps(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.addFinal(&block{kind: blockUser, text: "first needle"})
	m.addFinal(&block{kind: blockAssistant, text: "answer without"})
	m.addFinal(&block{kind: blockUser, text: "second needle"})
	m.rebuildHistory()

	m.openSearch()
	m.search.query = "needle"
	m.recomputeSearch()
	if len(m.search.matches) != 2 {
		t.Fatalf("matches = %v", m.search.matches)
	}
	m.searchStep(1)
	if m.search.index != 1 {
		t.Fatalf("index = %d", m.search.index)
	}
	plain := stripANSI(strings.Join(m.decorateSearch(strings.Split(m.historyBuf, "\n")), "\n"))
	if !strings.Contains(plain, "needle") {
		t.Fatal("decorated content lost text")
	}
}

func TestSettingsTogglesAndSaves(t *testing.T) {
	dir := t.TempDir()
	m := testModel(t, Config{Home: dir})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m.openSettings()
	// 常规页第 2 个可选项是「内嵌底栏」。
	m.settings.indexes[0] = 1
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.ui.InlineFooter {
		t.Fatal("inline footer not enabled")
	}
	cfg, warnings := config.LoadTUI(dir)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if !cfg.InlineFooter {
		t.Fatal("settings not persisted")
	}
}

func TestInlineFooterFitsWidth(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.ui.InlineFooter = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	lines := m.editorPanel()
	for i, line := range lines {
		if width := lipgloss.Width(line); width != 80 {
			t.Fatalf("line %d width = %d: %s", i, width, stripANSI(line))
		}
	}
}

func TestUserMessageAttachesImage(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/tiny.png"
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	m := testModel(t, Config{Cwd: dir, SupportsImages: true})
	message := m.userMessage("look at @" + path)
	if len(message.Images()) != 1 {
		t.Fatalf("images = %d", len(message.Images()))
	}
}
