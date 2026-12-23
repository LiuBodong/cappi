package session

import (
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func TestFileCheckpointSideRecordDoesNotMoveLeaf(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(ai.UserMessage("hello")); err != nil {
		t.Fatal(err)
	}
	u1 := m.LeafID()
	if err := m.AppendFileCheckpoint(u1, map[string]any{"commit": "abc123", "phase": "before_user"}); err != nil {
		t.Fatal(err)
	}
	if m.LeafID() != u1 {
		t.Fatalf("checkpoint side-record moved leaf: got %q, want %q", m.LeafID(), u1)
	}
	if err := m.AppendMessage(ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "world"}}}); err != nil {
		t.Fatal(err)
	}
	a1 := m.LeafID()
	path := m.PathEntries()
	if len(path) != 2 || len(m.Entries()) != 3 {
		t.Fatalf("path=%d entries=%d, want path=2 entries=3", len(path), len(m.Entries()))
	}
	pathCopy := m.Path()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(pathCopy, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.LeafID() != a1 {
		t.Fatalf("reopened leaf = %q, want %q", reopened.LeafID(), a1)
	}
	if len(reopened.PathEntries()) != 2 || len(reopened.Context()) != 2 {
		t.Fatalf("reopened path/context polluted by checkpoint side-record")
	}
	found := false
	for _, e := range reopened.Entries() {
		if e.Type == EntryFileCheckpoint && e.TargetID == u1 {
			found = true
		}
	}
	if !found {
		t.Fatal("checkpoint side-record was not persisted across reopen")
	}
	if eff := effectiveLeaf(reopened.Entries()); eff != a1 {
		t.Fatalf("effectiveLeaf = %q, want %q", eff, a1)
	}
}
