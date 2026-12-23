package session

import (
	"os"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func newTestManager(t *testing.T) (*Manager, string, string) {
	t.Helper()
	home := t.TempDir()
	cwd := t.TempDir()
	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, home, cwd
}

func TestExportHTMLAndJSONL(t *testing.T) {
	m, _, _ := newTestManager(t)
	if err := m.AppendMessage(ai.UserMessage("question")); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockText, Text: "# Answer\n\nhello"}},
		StopReason: ai.StopStop,
	}); err != nil {
		t.Fatal(err)
	}
	header, entries, err := ReadEntries(m.Path())
	if err != nil {
		t.Fatal(err)
	}
	htmlPath := t.TempDir() + "/out.html"
	if err := ExportHTML(htmlPath, header, entries); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(htmlPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "<h1>Answer</h1>") || !strings.Contains(text, "question") {
		t.Fatalf("unexpected html:\n%s", text)
	}
	jsonlPath := t.TempDir() + "/out.jsonl"
	if err := ExportJSONL(jsonlPath, header, entries); err != nil {
		t.Fatal(err)
	}
	if _, entries2, err := ReadEntries(jsonlPath); err != nil || len(entries2) != 2 {
		t.Fatalf("jsonl entries = %d err=%v", len(entries2), err)
	}
}

func TestImportForkGeneratesNewID(t *testing.T) {
	m, home, cwd := newTestManager(t)
	if err := m.AppendMessage(ai.UserMessage("hi")); err != nil {
		t.Fatal(err)
	}
	src := m.Path()
	originalID := m.ID()
	imported, err := Import(home, cwd, src, ImportFork)
	if err != nil {
		t.Fatal(err)
	}
	defer imported.Close()
	if imported.ID() == originalID {
		t.Fatal("fork should generate a new id")
	}
	if imported.MessageCount() != 1 {
		t.Fatalf("messages = %d", imported.MessageCount())
	}
}

func TestCloneFromCopiesLeafPath(t *testing.T) {
	m, home, cwd := newTestManager(t)
	_ = m.AppendMessage(ai.UserMessage("u1"))
	_ = m.AppendMessage(ai.Message{Role: ai.RoleAssistant, Content: []ai.Block{{Type: ai.BlockText, Text: "a1"}}})
	_ = m.AppendMessage(ai.UserMessage("u2"))
	cloned, err := CloneFrom(home, cwd, m.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer cloned.Close()
	if cloned.ID() == m.ID() {
		t.Fatal("clone should have a new id")
	}
	if cloned.MessageCount() != 3 {
		t.Fatalf("messages = %d", cloned.MessageCount())
	}
	if cloned.Context()[0].Text() != "u1" {
		t.Fatalf("context = %+v", cloned.Context())
	}
}
