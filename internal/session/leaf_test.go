package session

import (
	"os"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func TestForkPersistsLeafAfterReopen(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	_ = m.AppendMessage(textMessage(ai.RoleUser, "u1"))
	_ = m.AppendMessage(textMessage(ai.RoleAssistant, "a1"))
	_ = m.AppendMessage(textMessage(ai.RoleUser, "u2"))
	entries := m.Entries()
	if err := m.Fork(entries[1].ID); err != nil {
		t.Fatal(err)
	}
	path := m.Path()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.LeafID() != entries[1].ID {
		t.Fatalf("leaf = %q, want %q", reopened.LeafID(), entries[1].ID)
	}
	pathEntries := reopened.PathEntries()
	if len(pathEntries) != 2 || pathEntries[1].ID != entries[1].ID {
		t.Fatalf("path entries = %+v", pathEntries)
	}
	ctx := reopened.Context()
	if len(ctx) != 2 || ctx[0].Text() != "u1" || ctx[1].Text() != "a1" {
		t.Fatalf("context = %+v", ctx)
	}

	reopened.ResetLeaf()
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	reset, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer reset.Close()
	if reset.LeafID() != "" || len(reset.Context()) != 0 {
		t.Fatalf("reset leaf = %q context=%d", reset.LeafID(), len(reset.Context()))
	}
}

func TestOpenRepairsMissingTrailingNewline(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(textMessage(ai.RoleUser, "u1")); err != nil {
		t.Fatal(err)
	}
	path := m.Path()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"broken":`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Warnings()) != 1 {
		t.Fatalf("warnings = %v", reopened.Warnings())
	}
	if err := reopened.AppendMessage(textMessage(ai.RoleUser, "u2")); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	ctx := again.Context()
	if len(ctx) != 2 || ctx[0].Text() != "u1" || ctx[1].Text() != "u2" {
		t.Fatalf("context after repair = %+v", ctx)
	}
}

func TestCloneFromUsesPersistedLeafMarker(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	_ = m.AppendMessage(textMessage(ai.RoleUser, "u1"))
	_ = m.AppendMessage(textMessage(ai.RoleAssistant, "a1"))
	_ = m.AppendMessage(textMessage(ai.RoleUser, "u2"))
	entries := m.Entries()
	if err := m.Fork(entries[1].ID); err != nil {
		t.Fatal(err)
	}
	cloned, err := CloneFrom(home, cwd, m.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer cloned.Close()
	if cloned.MessageCount() != 2 {
		t.Fatalf("messages = %d", cloned.MessageCount())
	}
	ctx := cloned.Context()
	if len(ctx) != 2 || ctx[0].Text() != "u1" || ctx[1].Text() != "a1" {
		t.Fatalf("context = %+v", ctx)
	}
	if strings.Contains(cloned.Path(), m.ID()) {
		t.Fatalf("clone path should use new id: %s", cloned.Path())
	}
}
