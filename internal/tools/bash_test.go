package tools

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestBashExitCodeAndStderr(t *testing.T) {
	tool := NewBash(t.TempDir())
	result, err := tool.Run(context.Background(), testCall("bash", `{"command":"echo out; echo err >&2; exit 3"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(result)
	if !result.IsError || !strings.Contains(text, "out") || !strings.Contains(text, "err") {
		t.Fatalf("result = %+v", result)
	}
	if !strings.Contains(text, "Command exited with code 3") {
		t.Fatalf("text = %q", text)
	}
}

func TestBashTimeout(t *testing.T) {
	tool := NewBash(t.TempDir())
	result, err := tool.Run(context.Background(), testCall("bash", `{"command":"sleep 5","timeout":0.1}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(resultText(result), "timed out") {
		t.Fatalf("result = %+v", result)
	}
}

func TestBashTruncatesOutput(t *testing.T) {
	tool := NewBash(t.TempDir())
	result, err := tool.Run(context.Background(), testCall("bash", `{"command":"seq 1 3000"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(result)
	if !strings.Contains(text, "Output truncated") || !strings.Contains(text, "Full output:") {
		t.Fatalf("text = %q", text)
	}
	if i := strings.Index(text, "Full output: "); i >= 0 {
		path := strings.TrimSuffix(text[i+len("Full output: "):], "]")
		os.Remove(path)
	}
}
