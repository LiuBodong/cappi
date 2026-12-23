package session

import (
	"os"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func TestSessionInfoRoundTrip(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()

	m, err := NewManager(home, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.AppendMessage(ai.UserMessage("hi")); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendSessionInfo("my session"); err != nil {
		t.Fatal(err)
	}
	if m.Name() != "my session" {
		t.Fatalf("name = %q", m.Name())
	}
	if got := len(m.Context()); got != 1 {
		t.Fatalf("context length = %d, want 1", got)
	}

	path := m.Path()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"session_info"`) || !strings.Contains(string(data), `"name":"my session"`) {
		t.Fatalf("session file missing session_info entry:\n%s", data)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.Name() != "my session" {
		t.Fatalf("reloaded name = %q", reopened.Name())
	}
	if got := len(reopened.Context()); got != 1 {
		t.Fatalf("reloaded context length = %d, want 1", got)
	}
}

func TestMemorySessionInfo(t *testing.T) {
	m := NewMemory()
	if err := m.AppendSessionInfo("scratch"); err != nil {
		t.Fatal(err)
	}
	if m.Name() != "scratch" {
		t.Fatalf("name = %q", m.Name())
	}
	if err := m.New(); err != nil {
		t.Fatal(err)
	}
	if m.Name() != "" {
		t.Fatalf("name after reset = %q", m.Name())
	}
}
