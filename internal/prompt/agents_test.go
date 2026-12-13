package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAgents(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("root rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "AGENTS.md"), []byte("sub rule"), 0o644); err != nil {
		t.Fatal(err)
	}

	instructions, warnings := LoadAgents(sub)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(instructions) != 2 {
		t.Fatalf("instructions = %d", len(instructions))
	}
	if instructions[0].Path != filepath.Join(root, "AGENTS.md") || instructions[0].Content != "root rule" {
		t.Fatalf("first = %+v", instructions[0])
	}
	if instructions[1].Path != filepath.Join(sub, "AGENTS.md") || instructions[1].Content != "sub rule" {
		t.Fatalf("second = %+v", instructions[1])
	}
}

func TestLoadAgentsTruncates(t *testing.T) {
	root := t.TempDir()
	large := strings.Repeat("x", MaxAgentFileBytes+100)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(large), 0o644); err != nil {
		t.Fatal(err)
	}

	instructions, _ := LoadAgents(root)
	if len(instructions) != 1 || !instructions[0].Truncated {
		t.Fatalf("instructions = %+v", instructions)
	}
	if len(instructions[0].Content) > MaxAgentFileBytes+len("\n[truncated]") {
		t.Fatalf("content bytes = %d", len(instructions[0].Content))
	}
}

func TestLoadAgentsTotalLimit(t *testing.T) {
	root := t.TempDir()
	dir := root
	for i := 0; i < 3; i++ {
		dir = filepath.Join(dir, "d")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(strings.Repeat("y", MaxAgentFileBytes)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	instructions, _ := LoadAgents(dir)
	if len(instructions) > 2 {
		t.Fatalf("instructions = %d", len(instructions))
	}
	total := 0
	for _, instruction := range instructions {
		total += len(instruction.Content)
	}
	if total > MaxAgentTotalBytes+2*len("\n[truncated]") {
		t.Fatalf("total bytes = %d", total)
	}
}

func TestLoadAgentsReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode 000 files")
	}
	root := t.TempDir()
	path := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(path, []byte("secret"), 0o000); err != nil {
		t.Fatal(err)
	}
	instructions, warnings := LoadAgents(root)
	if len(instructions) != 0 || len(warnings) == 0 {
		t.Fatalf("instructions=%v warnings=%v", instructions, warnings)
	}
}

func TestBuildProjectContext(t *testing.T) {
	text := Build(nil, []ProjectInstructions{{
		Path:    "/x/AGENTS.md",
		Content: "rule",
	}}, nil)
	for _, want := range []string{"<project_context>", "path=\"/x/AGENTS.md\"", "rule", "</project_context>"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
}
