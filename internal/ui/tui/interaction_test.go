package tui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"strings"
	"sync"
	"testing"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/config"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

type blockingProvider struct {
	release chan struct{}
	started chan struct{}
	once    sync.Once
}

func (p *blockingProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	if p.started != nil {
		p.once.Do(func() { close(p.started) })
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return ai.Message{}, ctx.Err()
	}
	return ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "done"}}, StopReason: ai.StopStop}, nil
}

func TestEnterQueuesSteeringWhileRunning(t *testing.T) {
	provider := &blockingProvider{release: make(chan struct{}), started: make(chan struct{})}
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
	<-provider.started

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
	lines, _ := m.editorPanel()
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

func TestEditorCursorShapeFollowsSetting(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	cases := []struct {
		style string
		shape tea.CursorShape
	}{
		{"block", tea.CursorBlock},
		{"bar", tea.CursorBar},
		{"underline", tea.CursorUnderline},
	}
	for _, tc := range cases {
		m.ui.CursorStyle = tc.style
		view := m.View()
		if view.Cursor == nil {
			t.Fatalf("style %q: cursor missing", tc.style)
		}
		if view.Cursor.Shape != tc.shape {
			t.Fatalf("style %q: shape = %v, want %v", tc.style, view.Cursor.Shape, tc.shape)
		}
	}
}

func TestEditorCursorPositionMatchesRenderedLine(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.editor.SetValue("abc")
	view := m.View()
	if view.Cursor == nil {
		t.Fatal("cursor missing")
	}
	lines := strings.Split(view.Content, "\n")
	if view.Cursor.Position.Y < 0 || view.Cursor.Position.Y >= len(lines) {
		t.Fatalf("cursor row %d outside view (%d lines)", view.Cursor.Position.Y, len(lines))
	}
	line := stripANSI(lines[view.Cursor.Position.Y])
	if !strings.Contains(line, "› abc") {
		t.Fatalf("cursor is on the wrong row: %q", line)
	}
	// 面板左边框 2 列 + prompt 2 列 + "abc" 3 列。
	if view.Cursor.Position.X != 7 {
		t.Fatalf("cursor col = %d, want 7 (%q)", view.Cursor.Position.X, line)
	}
}

func TestEditorCursorHiddenForOverlays(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.picker = newPicker("pick", []pickerItem{{label: "x"}}, nil)
	if m.View().Cursor != nil {
		t.Fatal("picker should hide the editor cursor")
	}
	m.picker = nil
	m.search.active = true
	if m.View().Cursor != nil {
		t.Fatal("search should hide the editor cursor")
	}
}
