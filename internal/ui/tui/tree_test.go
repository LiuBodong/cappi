package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"

	"cappi/internal/agent"
	"cappi/internal/ai"
	"cappi/internal/config"
	"cappi/internal/session"
)

func treeTestModel(t *testing.T) (*Model, *agent.Agent, []session.Entry) {
	t.Helper()
	m, ag, _, entries := treeTestModelFull(t)
	return m, ag, entries
}

func treeTestModelFull(t *testing.T) (*Model, *agent.Agent, *session.Memory, []session.Entry) {
	t.Helper()
	sess := session.NewMemory()
	messages := []ai.Message{
		ai.UserMessage("first question"),
		{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "first answer"}}},
		ai.UserMessage("second question"),
		{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "second answer"}}},
	}
	for _, msg := range messages {
		if err := sess.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	ag := agent.New(nil, nil, "", 0, 10)
	ag.AttachSession(sess)
	m := testModel(t, Config{Agent: ag, BranchSummary: config.BranchSummary{Enabled: false}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m, ag, sess, sess.Entries()
}

func pressEsc(m *Model) {
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
}

func TestSingleEscapeArmsDouble(t *testing.T) {
	m, _, _ := treeTestModel(t)
	pressEsc(m)
	if m.tree != nil {
		t.Fatal("single escape should not open tree")
	}
	if m.lastEscape.IsZero() {
		t.Fatal("single escape should record timestamp")
	}
}

func TestDoubleEscapeOpensTree(t *testing.T) {
	m, _, entries := treeTestModel(t)
	m.lastEscape = time.Now().Add(-100 * time.Millisecond)
	pressEsc(m)
	if m.tree == nil {
		t.Fatal("double escape should open tree")
	}
	if len(m.tree.nodes) != len(entries) {
		t.Fatalf("items=%d, want %d", len(m.tree.nodes), len(entries))
	}
	if m.tree.nodes[m.tree.index].entry.ID != entries[len(entries)-1].ID {
		t.Fatal("tree panel should start at the current leaf")
	}
	if !m.lastEscape.IsZero() {
		t.Fatal("trigger should reset escape timestamp")
	}
}

func TestDoubleEscapeWindowExpired(t *testing.T) {
	m, _, _ := treeTestModel(t)
	m.lastEscape = time.Now().Add(-600 * time.Millisecond)
	pressEsc(m)
	if m.tree != nil {
		t.Fatal("expired window should not open tree")
	}
	if m.lastEscape.IsZero() {
		t.Fatal("expired press should rearm timestamp")
	}
}

func TestEscapeWithEditorTextCancels(t *testing.T) {
	m, _, _ := treeTestModel(t)
	m.editor.SetValue("draft")
	m.lastEscape = time.Now().Add(-100 * time.Millisecond)
	pressEsc(m)
	if m.tree != nil {
		t.Fatal("escape with text should cancel, not open tree")
	}
	if m.editor.Value() != "" {
		t.Fatalf("editor not cleared: %q", m.editor.Value())
	}
	if !m.lastEscape.IsZero() {
		t.Fatal("cancel should reset escape timestamp")
	}
}

func TestEscapeWhileRunningCancels(t *testing.T) {
	m, _, _ := treeTestModel(t)
	m.running = true
	m.lastEscape = time.Now().Add(-100 * time.Millisecond)
	pressEsc(m)
	if m.tree != nil {
		t.Fatal("running escape should interrupt, not open tree")
	}
	if !m.lastEscape.IsZero() {
		t.Fatal("interrupt should reset escape timestamp")
	}
}

func TestDoubleEscapeDoesNotChain(t *testing.T) {
	m, _, _ := treeTestModel(t)
	m.lastEscape = time.Now().Add(-100 * time.Millisecond)
	pressEsc(m)
	if m.tree == nil {
		t.Fatal("expected tree picker")
	}
	pressEsc(m)
	if m.tree != nil {
		t.Fatal("escape in picker should close it")
	}
	if !m.lastEscape.IsZero() {
		t.Fatal("picker escape should reset timestamp")
	}
}

func TestTreePickerUserMessageGoesBackToEditor(t *testing.T) {
	m, ag, entries := treeTestModel(t)
	m.openTree()
	if m.tree == nil {
		t.Fatal("expected tree picker")
	}
	target := entries[0].ID
	for i, item := range m.tree.nodes {
		if item.entry.ID == target {
			m.tree.index = i
			break
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, leaf := ag.Tree()
	if leaf != "" {
		t.Fatalf("leaf=%q, want empty (before root user message)", leaf)
	}
	if got := m.editor.Value(); got != "first question" {
		t.Fatalf("editor=%q, want original user text", got)
	}
	if len(m.blocks) != 0 {
		t.Fatalf("blocks=%d, want 0 after rewinding past the user message", len(m.blocks))
	}
}

func TestTreePickerNonUserForksToEntry(t *testing.T) {
	m, ag, entries := treeTestModel(t)
	m.openTree()
	if m.tree == nil {
		t.Fatal("expected tree picker")
	}
	target := entries[1].ID
	for i, item := range m.tree.nodes {
		if item.entry.ID == target {
			m.tree.index = i
			break
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, leaf := ag.Tree()
	if leaf != target {
		t.Fatalf("leaf=%q, want %q", leaf, target)
	}
	if m.editor.Value() != "" {
		t.Fatalf("editor should stay empty for non-user entry: %q", m.editor.Value())
	}
	if len(m.blocks) != 2 {
		t.Fatalf("blocks=%d, want 2 after forking to assistant", len(m.blocks))
	}
}

func TestTreeRenderingAndFilter(t *testing.T) {
	m, _, _ := treeTestModel(t)
	m.openTree()
	lines := m.treeView(12)
	joined := stripANSI(strings.Join(lines, "\n"))
	for _, want := range []string{"Session Tree", "Type to search:", "●", "user:", "assistant:", "(4/4)"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("tree view missing %q:\n%s", want, joined)
		}
	}

	m.tree.query = "second"
	m.tree.rebuild()
	if len(m.tree.nodes) != 2 {
		t.Fatalf("filtered=%d, want 2", len(m.tree.nodes))
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.tree.index != 1 {
		t.Fatalf("index=%d, want 1", m.tree.index)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tree != nil {
		t.Fatal("escape should close tree panel")
	}
}

func TestTreeBranchesRenderConnectors(t *testing.T) {
	m, ag, sess, entries := treeTestModelFull(t)
	// 从第一条助手消息再分两条用户分支，形成三个子节点。
	if err := ag.Fork(entries[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := sess.AppendMessage(ai.UserMessage("branch A")); err != nil {
		t.Fatal(err)
	}
	if err := ag.Fork(entries[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := sess.AppendMessage(ai.UserMessage("branch B")); err != nil {
		t.Fatal(err)
	}
	m.openTree()
	joined := stripANSI(strings.Join(m.treeView(20), "\n"))
	for _, want := range []string{"├", "└", "branch A", "branch B", "second question"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("tree view missing %q:\n%s", want, joined)
		}
	}
	if !strings.Contains(joined, "  ├") {
		t.Fatalf("branch rows should be indented:\n%s", joined)
	}
}

func TestTreeFiltersHideBookkeeping(t *testing.T) {
	m, _, sess, _ := treeTestModelFull(t)
	if err := sess.AppendModelChange("local", "qwen"); err != nil {
		t.Fatal(err)
	}
	if err := sess.AppendSessionInfo("demo"); err != nil {
		t.Fatal(err)
	}
	if err := sess.AppendMessage(ai.Message{Role: ai.RoleTool, ToolName: "bash", Content: []ai.Block{{Type: ai.BlockText, Text: "ok"}}}); err != nil {
		t.Fatal(err)
	}
	m.openTree()
	joined := stripANSI(strings.Join(m.treeView(20), "\n"))
	if strings.Contains(joined, "[model:") || strings.Contains(joined, "[title:") {
		t.Fatalf("default filter should hide bookkeeping entries:\n%s", joined)
	}
	if !strings.Contains(joined, "[bash]") {
		t.Fatalf("default filter should keep tool results:\n%s", joined)
	}

	m.tree.filter = treeFilterNoTools
	m.tree.rebuild()
	joined = stripANSI(strings.Join(m.treeView(20), "\n"))
	if strings.Contains(joined, "[bash]") {
		t.Fatalf("no-tools filter should hide tool results:\n%s", joined)
	}

	m.tree.filter = treeFilterAll
	m.tree.rebuild()
	joined = stripANSI(strings.Join(m.treeView(20), "\n"))
	for _, want := range []string{"[model:", "[title:", "[bash]"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("all filter missing %q:\n%s", want, joined)
		}
	}
}

func TestTreeLabelShowsAndFilters(t *testing.T) {
	m, ag, entries := treeTestModel(t)
	target := entries[1].ID
	if err := ag.AppendLabel(target, "mark"); err != nil {
		t.Fatal(err)
	}
	m.openTree()
	joined := stripANSI(strings.Join(m.treeView(20), "\n"))
	if !strings.Contains(joined, "[mark]") {
		t.Fatalf("labeled entry should show its label:\n%s", joined)
	}

	m.tree.filter = treeFilterLabeled
	m.tree.rebuild()
	if len(m.tree.nodes) != 1 {
		t.Fatalf("labeled filter nodes=%d, want 1", len(m.tree.nodes))
	}
	if m.tree.nodes[0].entry.ID != target {
		t.Fatalf("labeled filter selected %q, want %q", m.tree.nodes[0].entry.ID, target)
	}
}

func TestTreeLabelEditFlow(t *testing.T) {
	m, ag, entries := treeTestModel(t)
	m.openTree()
	m.tree.selectID(entries[1].ID)
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModShift})
	if m.tree.labelEdit == nil {
		t.Fatal("shift+l should start label editing")
	}
	m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m.Update(tea.KeyPressMsg{Code: 'k', Text: "k"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tree.labelEdit != nil {
		t.Fatal("enter should close label editing")
	}
	got, _ := ag.Tree()
	labels := session.CollectLabels(got)
	if labels[entries[1].ID].Text != "mk" {
		t.Fatalf("label=%q, want %q", labels[entries[1].ID].Text, "mk")
	}
}

func TestTreeFoldingHidesDescendants(t *testing.T) {
	m, _, entries := treeTestModel(t)
	m.openTree()
	m.tree.selectID(entries[1].ID)
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl})
	joined := stripANSI(strings.Join(m.treeView(20), "\n"))
	if !strings.Contains(joined, "⊞") {
		t.Fatalf("folded node should show the folded marker:\n%s", joined)
	}
	if strings.Contains(joined, "second question") {
		t.Fatalf("folded branch should hide descendants:\n%s", joined)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl})
	joined = stripANSI(strings.Join(m.treeView(20), "\n"))
	if !strings.Contains(joined, "second question") {
		t.Fatalf("unfold should restore descendants:\n%s", joined)
	}
}

func TestTreeBlockedWhileRunning(t *testing.T) {
	m, _, _ := treeTestModel(t)
	m.running = true
	m.openTree()
	if m.tree != nil {
		t.Fatal("tree should not open while a turn is running")
	}
}

func TestTreeRewindUserAsksSummary(t *testing.T) {
	m, ag, entries := treeTestModel(t)
	m.cfg.BranchSummary = config.BranchSummary{Enabled: true}
	m.openTree()
	m.tree.selectID(entries[0].ID)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picker == nil {
		t.Fatal("rewinding to a user message should ask about summarizing")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // 默认 No
	_, leaf := ag.Tree()
	if leaf != "" {
		t.Fatalf("leaf=%q, want empty before the root user message", leaf)
	}
	if got := m.editor.Value(); got != "first question" {
		t.Fatalf("editor=%q, want the original user text", got)
	}
}

func TestStaleTurnDoneKeepsRunAlive(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.runSeq = 2
	m.running = true
	canceled := false
	m.cancel = func() { canceled = true }
	m.Update(turnDoneMsg{err: errors.New("reached max turns (100)"), run: 1})
	if !m.running {
		t.Fatal("stale turnDone should not stop the current run")
	}
	if m.cancel == nil {
		t.Fatal("stale turnDone should not clear the current cancel")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !canceled {
		t.Fatal("esc should cancel the current run")
	}
	m.Update(turnDoneMsg{run: 2})
	if m.running {
		t.Fatal("current turnDone should stop the run")
	}
	if m.cancel != nil {
		t.Fatal("current turnDone should clear cancel")
	}
}

func TestStaleAgentEventIgnored(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.runSeq = 2
	_, cmd := m.Update(agentEventMsg{event: agent.Notice{Text: "stale"}, run: 1})
	if cmd != nil {
		t.Fatal("stale event should not subscribe to the current channel")
	}
	if len(m.toasts) != 0 {
		t.Fatalf("stale event added %d toasts", len(m.toasts))
	}
}

func TestRenderThinkingDropsBlankRuns(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	b := &block{kind: blockThinking, text: "first\n\n\n\n\n\n\n\nsecond"}
	out := stripANSI(m.renderThinking(b))
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("blank runs should be dropped entirely:\n%q", out)
	}
	for _, want := range []string{"first", "second"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			t.Fatalf("blank line left in thinking block:\n%q", out)
		}
	}
}
