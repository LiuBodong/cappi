package tui

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/config"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

type tuiRewindProvider struct {
	replies []ai.Message
}

func (p *tuiRewindProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	msg := p.replies[0]
	p.replies = p.replies[1:]
	return msg, nil
}

func setupRewindTUI(t *testing.T, branchSummary config.BranchSummary) (*Model, string, string) {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.name", "test"},
		{"config", "user.email", "test@example.com"},
	} {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	provider := &tuiRewindProvider{replies: []ai.Message{
		{
			Role: ai.RoleAssistant,
			Content: []ai.Block{{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{
				ID: "w1", Name: "write", Arguments: json.RawMessage(`{"path":"file.txt","content":"one\n"}`),
			}}},
			StopReason: ai.StopToolCalls,
		},
		{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "done 1"}}, StopReason: ai.StopStop},
		{
			Role: ai.RoleAssistant,
			Content: []ai.Block{{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{
				ID: "w2", Name: "write", Arguments: json.RawMessage(`{"path":"file.txt","content":"two\n"}`),
			}}},
			StopReason: ai.StopToolCalls,
		},
		{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "done 2"}}, StopReason: ai.StopStop},
	}}
	ag := agent.New(provider, tools.NewRegistry(tools.NewWrite(dir)), "sys", 100, 10)
	ag.ConfigureWorkspace(dir, true)
	ag.AttachSession(session.NewMemory())
	ctx := context.Background()
	if _, err := ag.Run(ctx, "first prompt"); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(ctx, "second prompt"); err != nil {
		t.Fatal(err)
	}

	m := testModel(t, Config{Cwd: dir, Agent: ag, BranchSummary: branchSummary})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	u2 := ""
	entries, _ := ag.Tree()
	for _, e := range entries {
		if e.Type == session.EntryMessage && e.Message != nil && e.Message.Text() == "second prompt" {
			u2 = e.ID
		}
	}
	return m, u2, dir
}

func TestTreeRewindOffersFileRestoreWhenDiskDiffers(t *testing.T) {
	t.Run("choose restore files", func(t *testing.T) {
		m, u2, dir := setupRewindTUI(t, config.BranchSummary{Enabled: true, SkipPrompt: false})
		m.performTreeRewind(u2)
		if m.picker == nil || m.picker.title != "切换分支时如何处理磁盘文件？" {
			t.Fatalf("expected file rewind picker, got %+v", m.picker)
		}
		if len(m.picker.items) != 4 {
			t.Fatalf("expected 4 items with summary prompt, got %d", len(m.picker.items))
		}
		// 下移到「对话和文件一起切换」后回车。
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.picker != nil {
			t.Fatal("picker should close after selection")
		}
		if cmd != nil {
			cmd() // 刷新 git 状态命令本身无副作用
		}
		b, err := os.ReadFile(filepath.Join(dir, "file.txt"))
		if err != nil || string(b) != "one\n" {
			t.Fatalf("file.txt after restore = %q err=%v, want 'one'", b, err)
		}
		if m.editor.Value() != "second prompt" {
			t.Fatalf("editor should contain user message, got %q", m.editor.Value())
		}
	})

	t.Run("default keep files notifies model and shows notice block", func(t *testing.T) {
		m, u2, dir := setupRewindTUI(t, config.BranchSummary{Enabled: false})
		m.performTreeRewind(u2)
		if m.picker == nil || len(m.picker.items) != 2 {
			t.Fatalf("expected 2 file-choice items without summary prompt, got %+v", m.picker)
		}
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // 默认第 0 项：仅切换对话
		if cmd != nil {
			cmd()
		}
		b, err := os.ReadFile(filepath.Join(dir, "file.txt"))
		if err != nil || string(b) != "two\n" {
			t.Fatalf("file.txt should stay 'two', got %q err=%v", b, err)
		}
		foundNoticeBlock := false
		for _, blk := range m.blocks {
			if blk.kind == blockNotice && blk.text == workspaceNoticeTx {
				foundNoticeBlock = true
			}
		}
		if !foundNoticeBlock {
			t.Fatal("expected transcript blockNotice showing files were not rolled back")
		}
		msgs := m.cfg.Agent.Messages()
		if !strings.HasPrefix(msgs[len(msgs)-1].Text(), agent.WorkspaceTag) {
			t.Fatal("expected last context message to be workspace notice")
		}
	})
}

func TestTreeHidesCheckpointSideRecords(t *testing.T) {
	m, _, _ := setupRewindTUI(t, config.BranchSummary{})
	m.openTree()
	if m.tree == nil {
		t.Fatal("expected tree panel")
	}
	m.tree.setFilter(treeFilterAll)
	for _, node := range m.tree.nodes {
		if node.entry.Type == session.EntryFileCheckpoint {
			t.Fatal("checkpoint side-record must not appear as a tree node")
		}
	}
}
