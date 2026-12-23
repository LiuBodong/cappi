package session

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
)

func textMessage(role ai.Role, text string) ai.Message {
	return ai.Message{Role: role, Content: []ai.Block{{Type: ai.BlockText, Text: text}}}
}

func TestEscapeCwd(t *testing.T) {
	if got := EscapeCwd("/data/Code/Go/cappi"); got != "--data-Code-Go-cappi--" {
		t.Fatalf("escape = %q", got)
	}
}

func TestAppendReopen(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "hello")); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleAssistant, "hi")); err != nil {
		t.Fatal(err)
	}
	path := m.Path()
	id := m.ID()
	if m.MessageCount() != 2 {
		t.Fatalf("messages = %d", m.MessageCount())
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	m2, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	if m2.ID() != id || m2.MessageCount() != 2 {
		t.Fatalf("reopened = id %q messages %d", m2.ID(), m2.MessageCount())
	}
	ctx := m2.Context()
	if len(ctx) != 2 || ctx[0].Text() != "hello" || ctx[1].Text() != "hi" {
		t.Fatalf("context = %+v", ctx)
	}
}

func TestNewSession(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.AppendMessage(textMessage(ai.RoleUser, "one")); err != nil {
		t.Fatal(err)
	}
	oldPath := m.Path()

	if err := m.New(); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "two")); err != nil {
		t.Fatal(err)
	}
	if m.Path() == oldPath {
		t.Fatal("new session should use a new file")
	}
	newPath := m.Path()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	latest, err := OpenLatest(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer latest.Close()
	if latest.Path() != newPath {
		t.Fatalf("latest = %q, want %q", latest.Path(), newPath)
	}
	if got := latest.Context(); len(got) != 1 || got[0].Text() != "two" {
		t.Fatalf("latest context = %+v", got)
	}

	old, err := Open(oldPath, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if got := old.Context(); len(got) != 1 || got[0].Text() != "one" {
		t.Fatalf("old context = %+v", got)
	}
}

func TestOpenLatestEmpty(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()

	latest, err := OpenLatest(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if latest != nil {
		t.Fatal("expected no session")
	}
}

func TestCompactionContext(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	for _, msg := range []ai.Message{
		textMessage(ai.RoleUser, "u1"),
		textMessage(ai.RoleAssistant, "a1"),
		textMessage(ai.RoleUser, "u2"),
		textMessage(ai.RoleAssistant, "a2"),
		textMessage(ai.RoleUser, "u3"),
		textMessage(ai.RoleAssistant, "a3"),
	} {
		if err := m.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}

	entries := m.Entries()
	if err := m.AppendCompaction("summary", entries[2].ID, 100, nil); err != nil {
		t.Fatal(err)
	}
	ctx := m.Context()
	if len(ctx) != 5 {
		t.Fatalf("context = %d", len(ctx))
	}
	if !strings.Contains(ctx[0].Text(), "<conversation_summary>") || !strings.Contains(ctx[0].Text(), "summary") {
		t.Fatalf("summary = %q", ctx[0].Text())
	}
	if ctx[1].Text() != "u2" || ctx[4].Text() != "a3" {
		t.Fatalf("context = %+v", ctx)
	}
}

func TestBadLineSkipped(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "hello")); err != nil {
		t.Fatal(err)
	}
	path := m.Path()
	m.Close()

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("not json\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	m2, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	if len(m2.Warnings()) != 1 {
		t.Fatalf("warnings = %v", m2.Warnings())
	}
	if ctx := m2.Context(); len(ctx) != 1 || ctx[0].Text() != "hello" {
		t.Fatalf("context = %+v", ctx)
	}
}

func TestOpenRejectsDifferentCwd(t *testing.T) {
	home := t.TempDir()
	cwd1 := t.TempDir()
	cwd2 := t.TempDir()
	m, err := NewManager(home, cwd1)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "hello")); err != nil {
		t.Fatal(err)
	}
	path := m.Path()
	m.Close()

	if _, err := Open(path, cwd2); err == nil {
		t.Fatal("expected cwd mismatch error")
	}
}

func TestMemory(t *testing.T) {
	m := NewMemory()
	if err := m.AppendMessage(textMessage(ai.RoleUser, "hi")); err != nil {
		t.Fatal(err)
	}
	if m.MessageCount() != 1 || m.Label() != "none" {
		t.Fatalf("memory = %+v", m)
	}
	if err := m.New(); err != nil {
		t.Fatal(err)
	}
	if len(m.Context()) != 0 {
		t.Fatal("new memory should be empty")
	}
}

func TestList(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()

	a, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.AppendMessage(textMessage(ai.RoleUser, "one")); err != nil {
		t.Fatal(err)
	}
	pathA := a.Path()
	a.Close()

	b, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.AppendMessage(textMessage(ai.RoleUser, "two")); err != nil {
		t.Fatal(err)
	}
	if err := b.AppendMessage(textMessage(ai.RoleAssistant, "three")); err != nil {
		t.Fatal(err)
	}
	pathB := b.Path()
	b.Close()

	now := time.Now()
	if err := os.Chtimes(pathA, now.Add(-time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(pathB, now, now); err != nil {
		t.Fatal(err)
	}

	infos, err := List(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 2 {
		t.Fatalf("infos = %d", len(infos))
	}
	if infos[0].Path != pathB || infos[0].Messages != 2 || infos[0].ID == "" {
		t.Fatalf("first = %+v", infos[0])
	}
	if infos[1].Path != pathA || infos[1].Messages != 1 {
		t.Fatalf("second = %+v", infos[1])
	}
}

func TestFork(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"u1", "a1", "u2", "a2"} {
		role := ai.RoleUser
		if i%2 == 1 {
			role = ai.RoleAssistant
		}
		if err := m.AppendMessage(textMessage(role, text)); err != nil {
			t.Fatal(err)
		}
	}

	entries := m.Entries()
	if err := m.Fork(entries[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "u3")); err != nil {
		t.Fatal(err)
	}

	ctx := m.Context()
	if len(ctx) != 3 || ctx[0].Text() != "u1" || ctx[1].Text() != "a1" || ctx[2].Text() != "u3" {
		t.Fatalf("context = %+v", ctx)
	}
	if len(m.PathEntries()) != 3 || m.MessageCount() != 3 {
		t.Fatalf("path=%d messages=%d", len(m.PathEntries()), m.MessageCount())
	}
	if len(m.Entries()) != 5 {
		t.Fatalf("entries = %d", len(m.Entries()))
	}

	path := m.Path()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	m2, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	ctx = m2.Context()
	if len(ctx) != 3 || ctx[2].Text() != "u3" {
		t.Fatalf("reopened context = %+v", ctx)
	}
}

func TestModelChangeEntry(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	if err := m.AppendMessage(textMessage(ai.RoleUser, "u")); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendModelChange("provider", "model-2"); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleAssistant, "a")); err != nil {
		t.Fatal(err)
	}

	ctx := m.Context()
	if len(ctx) != 2 || ctx[0].Text() != "u" || ctx[1].Text() != "a" {
		t.Fatalf("context = %+v", ctx)
	}
	entries := m.Entries()
	if len(entries) != 3 || entries[1].Type != EntryModelChange {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[1].Provider != "provider" || entries[1].Model != "model-2" {
		t.Fatalf("model change = %+v", entries[1])
	}
	if m.MessageCount() != 2 {
		t.Fatalf("messages = %d", m.MessageCount())
	}
}

func TestMemoryFork(t *testing.T) {
	m := NewMemory()
	for i, text := range []string{"u1", "a1", "u2"} {
		role := ai.RoleUser
		if i%2 == 1 {
			role = ai.RoleAssistant
		}
		if err := m.AppendMessage(textMessage(role, text)); err != nil {
			t.Fatal(err)
		}
	}
	entries := m.Entries()
	if err := m.Fork(entries[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "u3")); err != nil {
		t.Fatal(err)
	}
	ctx := m.Context()
	if len(ctx) != 3 || ctx[2].Text() != "u3" || m.MessageCount() != 3 {
		t.Fatalf("context = %+v messages=%d", ctx, m.MessageCount())
	}
}

func TestLabelPersistAndClear(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "hello")); err != nil {
		t.Fatal(err)
	}
	target := m.LeafID()
	if err := m.AppendLabel(target, "mark"); err != nil {
		t.Fatal(err)
	}
	labels := CollectLabels(m.Entries())
	if labels[target].Text != "mark" {
		t.Fatalf("label = %q, want mark", labels[target].Text)
	}
	if got := len(m.Context()); got != 1 {
		t.Fatalf("label entry leaked into context: %d messages", got)
	}

	path := m.Path()
	if err := m.AppendLabel(target, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := CollectLabels(m.Entries())[target]; ok {
		t.Fatal("empty label should clear the mark")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, ok := CollectLabels(reopened.Entries())[target]; ok {
		t.Fatal("cleared label should stay cleared after reopen")
	}
	if got := len(reopened.Context()); got != 1 {
		t.Fatalf("context after reopen = %d messages, want 1", got)
	}
}

func TestBranchEntriesAfter(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range []ai.Message{
		textMessage(ai.RoleUser, "u1"),
		textMessage(ai.RoleAssistant, "a1"),
		textMessage(ai.RoleUser, "u2"),
		textMessage(ai.RoleAssistant, "a2"),
	} {
		if err := m.AppendMessage(msg); err != nil {
			t.Fatal(err)
		}
	}
	entries := m.Entries()
	tail := BranchEntriesAfter(entries, m.LeafID(), entries[1].ID)
	if len(tail) != 2 || tail[0].ID != entries[2].ID || tail[1].ID != entries[3].ID {
		t.Fatalf("tail = %+v", tail)
	}
	if got := BranchEntriesAfter(entries, m.LeafID(), ""); len(got) != 4 {
		t.Fatalf("root fork tail = %d entries, want 4", len(got))
	}
	if got := BranchEntriesAfter(entries, m.LeafID(), "missing"); len(got) != 4 {
		t.Fatalf("missing fork point should fall back to the full branch, got %d", len(got))
	}
}
