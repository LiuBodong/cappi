package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

func newShellTestModel(t *testing.T, cwd string) (*Model, *agent.Agent, *session.Memory) {
	t.Helper()
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	mem := session.NewMemory()
	ag.AttachSession(mem)
	m := testModel(t, Config{Agent: ag, Cwd: cwd, Model: "fake"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m, ag, mem
}

func TestParseShellInput(t *testing.T) {
	for _, tc := range []struct {
		input   string
		command string
		record  bool
		ok      bool
	}{
		{"!ls -la", "ls -la", true, true},
		{"!!npm test", "npm test", false, true},
		{"  ! echo hi", "echo hi", true, true},
		{"!", "", true, true},
		{"!!", "", false, true},
		{"/help", "", false, false},
		{"hello", "", false, false},
	} {
		command, record, ok := parseShellInput(tc.input)
		if command != tc.command || record != tc.record || ok != tc.ok {
			t.Fatalf("parseShellInput(%q) = (%q, %v, %v), want (%q, %v, %v)",
				tc.input, command, record, ok, tc.command, tc.record, tc.ok)
		}
	}
}

func TestBangExecutesAndRecordsHistory(t *testing.T) {
	m, ag, mem := newShellTestModel(t, t.TempDir())
	m.editor.SetValue("!echo hello-bang")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.editor.Value() != "" {
		t.Fatalf("editor should be cleared, got %q", m.editor.Value())
	}
	drainCmds(t, m, cmd)

	transcript := stripANSI(m.historyBuf)
	if !strings.Contains(transcript, "bash(echo hello-bang)") {
		t.Fatalf("missing bash block:\n%s", transcript)
	}
	if !strings.Contains(transcript, "hello-bang") {
		t.Fatalf("missing command output:\n%s", transcript)
	}

	msgs := ag.Messages()
	if len(msgs) != 2 {
		t.Fatalf("agent messages = %d, want 2", len(msgs))
	}
	calls := msgs[0].ToolCalls()
	if msgs[0].Role != ai.RoleAssistant || len(calls) != 1 || calls[0].Name != "bash" {
		t.Fatalf("first message is not a bash tool call: %+v", msgs[0])
	}
	if !strings.Contains(string(calls[0].Arguments), "echo hello-bang") {
		t.Fatalf("tool call args = %s", calls[0].Arguments)
	}
	if msgs[1].Role != ai.RoleTool || msgs[1].ToolCallID != calls[0].ID || !strings.Contains(msgs[1].Text(), "hello-bang") {
		t.Fatalf("second message is not the matching tool result: %+v", msgs[1])
	}
	if entries := mem.Entries(); len(entries) != 2 {
		t.Fatalf("session entries = %d, want 2", len(entries))
	}
	if len(m.history) != 1 || m.history[0] != "!echo hello-bang" {
		t.Fatalf("input history = %v", m.history)
	}
}

func TestDoubleBangSkipsHistory(t *testing.T) {
	m, ag, mem := newShellTestModel(t, t.TempDir())
	m.editor.SetValue("!!echo local-only")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	drainCmds(t, m, cmd)

	transcript := stripANSI(m.historyBuf)
	if !strings.Contains(transcript, "local-only") {
		t.Fatalf("missing command output:\n%s", transcript)
	}
	if got := ag.Messages(); len(got) != 0 {
		t.Fatalf("!! should not add agent messages, got %d", len(got))
	}
	if entries := mem.Entries(); len(entries) != 0 {
		t.Fatalf("!! should not add session entries, got %d", len(entries))
	}
	if len(m.history) != 0 {
		t.Fatalf("!! should not add input history, got %v", m.history)
	}
}

func TestBangFailureStillRecorded(t *testing.T) {
	m, ag, _ := newShellTestModel(t, t.TempDir())
	m.editor.SetValue("!exit 3")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	drainCmds(t, m, cmd)

	msgs := ag.Messages()
	if len(msgs) != 2 {
		t.Fatalf("agent messages = %d, want 2", len(msgs))
	}
	if !msgs[1].IsError || !strings.Contains(msgs[1].Text(), "exited with code 3") {
		t.Fatalf("tool result should record failure: %+v", msgs[1])
	}
	var blk *block
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].kind == blockTool {
			blk = m.blocks[i]
			break
		}
	}
	if blk == nil || !blk.toolDone || !blk.toolErr {
		t.Fatalf("bash block should finish with error: %+v", blk)
	}
}

func TestBangCommandReplaysFromSession(t *testing.T) {
	dir := t.TempDir()
	m, ag, _ := newShellTestModel(t, dir)
	m.editor.SetValue("!echo replay-me")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	drainCmds(t, m, cmd)

	m2 := testModel(t, Config{Agent: ag, Cwd: dir})
	m2.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	replay := stripANSI(m2.historyBuf)
	if !strings.Contains(replay, "bash(echo replay-me)") || !strings.Contains(replay, "replay-me") {
		t.Fatalf("replay missing bang command:\n%s", replay)
	}
}
