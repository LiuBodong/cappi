package tui

import (
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

func TestCloneAfterRewindUsesActivePath(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	sess, err := session.NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	messages := []ai.Message{
		ai.UserMessage("u1"),
		{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "a1"}}},
		ai.UserMessage("u2"),
	}
	for _, msg := range messages {
		if err := sess.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	entries := sess.Entries()
	if len(entries) != 3 {
		t.Fatalf("entries = %d", len(entries))
	}

	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(sess)
	m := testModel(t, Config{Agent: ag, Home: home, Cwd: cwd})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	// 回退到 a1，此时磁盘最后一条记录仍是 u2，内存 leaf 指向 a1。
	m.performTreeRewind(entries[1].ID)
	if got := len(ag.PathEntries()); got != 2 {
		t.Fatalf("active path entries = %d, want 2", got)
	}
	_, diskEntries, err := session.ReadEntries(sess.Path())
	if err != nil {
		t.Fatal(err)
	}
	diskMessages := 0
	for _, entry := range diskEntries {
		if entry.Type == session.EntryMessage {
			diskMessages++
		}
	}
	if diskMessages != 3 {
		t.Fatalf("disk messages = %d, want 3", diskMessages)
	}

	oldID := ag.SessionID()
	m.cmdClone("")
	if ag.SessionID() == oldID {
		t.Fatal("clone should attach a new session")
	}
	cloned := ag.PathEntries()
	if len(cloned) != 2 {
		t.Fatalf("cloned path entries = %d, want 2", len(cloned))
	}
	if cloned[0].Message == nil || cloned[0].Message.Text() != "u1" ||
		cloned[1].Message == nil || cloned[1].Message.Text() != "a1" {
		t.Fatalf("cloned path messages = %+v", cloned)
	}
	_, clonedEntries, err := session.ReadEntries(ag.SessionPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(clonedEntries) != 2 {
		t.Fatalf("cloned file entries = %d, want 2", len(clonedEntries))
	}
}
