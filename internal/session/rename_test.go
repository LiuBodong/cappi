package session

import (
	"os"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func TestSetNameAppendsSessionInfo(t *testing.T) {
	m, _, _ := newTestManager(t)
	_ = m.AppendMessage(ai.UserMessage("hi"))
	path := m.Path()
	_ = m.Close()
	if err := SetName(path, "renamed"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\"name\":\"renamed\"") {
		t.Fatalf("name not written:\n%s", data)
	}
}
