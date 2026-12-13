package tui

import (
	"os"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseGitStatus(t *testing.T) {
	out := `# branch.oid 1234567890abcdef
# branch.head feature/x
# branch.upstream origin/feature/x
# branch.ab +2 -3
1 .M N... 100644 100644 100644 aaa bbb file1.go
1 M. N... 100644 100644 100644 aaa bbb file2.go
2 R. N... 100644 100644 100644 aaa bbb R100 new.go	old.go
u UU N... 100644 100644 100644 100644 aaa bbb ccc conflict.go
? untracked.txt
`
	state := parseGitStatus(out)
	if state == nil {
		t.Fatal("expected state")
	}
	if state.Branch != "feature/x" || state.Detached {
		t.Fatalf("branch = %q detached=%v", state.Branch, state.Detached)
	}
	if state.Ahead != 2 || state.Behind != 3 {
		t.Fatalf("ahead/behind = %d/%d", state.Ahead, state.Behind)
	}
	if state.Staged != 2 || state.Modified != 1 || state.Untracked != 1 || state.Conflicts != 1 {
		t.Fatalf("counts = %+v", state)
	}
	if !state.dirty() {
		t.Fatal("expected dirty")
	}
}

func TestParseGitStatusDetachedClean(t *testing.T) {
	state := parseGitStatus("# branch.head (detached)\n# branch.ab +0 -0\n")
	if state == nil || !state.Detached {
		t.Fatalf("state = %+v", state)
	}
	if state.dirty() {
		t.Fatal("expected clean")
	}
}

func TestParseGitStatusNotRepo(t *testing.T) {
	if state := parseGitStatus(""); state != nil {
		t.Fatalf("expected nil, got %+v", state)
	}
	if state := parseGitStatus("fatal: not a git repository\n"); state != nil {
		t.Fatalf("expected nil, got %+v", state)
	}
}

func TestDetectRuntime(t *testing.T) {
	dir := t.TempDir()
	if got := detectRuntime(dir); got != "" {
		t.Fatalf("empty dir runtime = %q", got)
	}
	writeFile(t, dir+"/go.mod", "module x\n\ngo 1.26.1\n")
	if got := detectRuntime(dir); !strings.HasPrefix(got, "Go ") {
		t.Fatalf("go runtime = %q", got)
	}
}
