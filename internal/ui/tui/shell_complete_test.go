package tui

import (
	"os"
	"path/filepath"
	"testing"

	"charm.land/bubbletea/v2"
)

func writeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func newCompleteTestModel(t *testing.T, cwd, home string) *Model {
	t.Helper()
	m := testModel(t, Config{Cwd: cwd, UserHome: home})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

func pressTab(m *Model) {
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
}

func TestShellTabCompletesCommand(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(bin, "cappi-test-cmd"))
	t.Setenv("PATH", bin)

	m := newCompleteTestModel(t, dir, "")
	m.editor.SetValue("!cappi-test-c")
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != "!cappi-test-cmd " {
		t.Fatalf("editor = %q", got)
	}

	m.editor.SetValue("!!cappi-test-c")
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != "!!cappi-test-cmd " {
		t.Fatalf("editor after !! = %q", got)
	}
}

func TestShellTabCommonPrefixAndSelect(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(bin, "foo-bar"))
	writeExecutable(t, filepath.Join(bin, "foo-baz"))
	t.Setenv("PATH", bin)

	m := newCompleteTestModel(t, dir, "")
	m.editor.SetValue("!foo-b")
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != "!foo-ba" {
		t.Fatalf("common prefix completion = %q", got)
	}
	if !m.shell.completion.active || len(m.shell.completion.items) != 2 {
		t.Fatalf("completion state = %+v", m.shell.completion)
	}
	if m.shellCompletionView() == "" {
		t.Fatal("missing completion view")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	pressTab(m)
	if got := m.editor.Value(); got != "!foo-baz " {
		t.Fatalf("selected completion = %q", got)
	}
	if m.shell.completion.active {
		t.Fatal("completion should close after selection")
	}
}

func TestShellTabCompletesPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".secret"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "srcdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "srcdir", "main.go"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")

	m := newCompleteTestModel(t, dir, "")
	cases := []struct {
		in   string
		want string
	}{
		{"!cat hel", "!cat hello.txt "},
		{"!cat src", "!cat srcdir/"},
		{"!cat srcdir/ma", "!cat srcdir/main.go "},
		{"!cat .se", "!cat .secret "},
		{"!cd hel", "!cd hel"},
	}
	for _, tc := range cases {
		m.editor.SetValue(tc.in)
		m.editor.MoveToEnd()
		pressTab(m)
		if got := m.editor.Value(); got != tc.want {
			t.Fatalf("Tab on %q = %q, want %q", tc.in, got, tc.want)
		}
		if tc.in == "!cd hel" && m.shell.completion.active {
			t.Fatal("cd should only complete directories")
		}
	}
}

func TestShellTabQuotesAndEscapesPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "my file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "my dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")

	m := newCompleteTestModel(t, dir, "")
	m.editor.SetValue(`!cat "my f`)
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != `!cat "my file.txt" ` {
		t.Fatalf("double-quoted completion = %q", got)
	}

	m.editor.SetValue(`!cat my\ f`)
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != `!cat my\ file.txt ` {
		t.Fatalf("escaped-space completion = %q", got)
	}

	m.editor.SetValue(`!cat "my d`)
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != `!cat "my dir/` {
		t.Fatalf("quoted directory completion = %q", got)
	}
}

func TestShellTabCompletesCommandAfterPipe(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := newCompleteTestModel(t, t.TempDir(), "")
	m.editor.SetValue("!echo hi | ec")
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != "!echo hi | echo " {
		t.Fatalf("pipe completion = %q", got)
	}
}

func TestShellTabCompletesHomePaths(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "notes.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")

	m := newCompleteTestModel(t, t.TempDir(), home)
	m.editor.SetValue("!cat ~/no")
	m.editor.MoveToEnd()
	pressTab(m)
	if got := m.editor.Value(); got != "!cat ~/notes.md " {
		t.Fatalf("home completion = %q", got)
	}
}
