package tools

import (
	"bytes"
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

func TestProgressWriterLimitMatchesLimitText(t *testing.T) {
	cases := map[string]string{
		"empty":            "",
		"no newline":       "hello",
		"trailing newline": "hello\n",
		"blank lines":      "\n\n",
		"lines limit":      strings.Repeat("line\n", MaxLines+100),
		"bytes limit":      strings.Repeat("x", MaxBytes+100),
		"exact bytes":      strings.Repeat("a", MaxBytes) + "\n",
		"both limits":      strings.Repeat(strings.Repeat("x", 100)+"\n", MaxLines+10),
		"utf8 cut":         strings.Repeat("汉字", MaxBytes/3),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			for _, chunk := range []int{1, 13, 4096} {
				w := newProgressWriter(nil)
				for offset := 0; offset < len(input); offset += chunk {
					end := offset + chunk
					if end > len(input) {
						end = len(input)
					}
					if _, err := w.Write([]byte(input[offset:end])); err != nil {
						t.Fatal(err)
					}
				}
				got, path := w.finalize()
				want := LimitText(input)
				if got != want {
					t.Fatalf("chunk=%d got len=%d lines=%d truncated=%v by=%q; want len=%d lines=%d truncated=%v by=%q",
						chunk, len(got.Content), got.OutputLines, got.Truncated, got.By,
						len(want.Content), want.OutputLines, want.Truncated, want.By)
				}
				if want.Truncated {
					if path == "" {
						t.Fatal("truncated output should spill to a temp file")
					}
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					_ = os.Remove(path)
					if string(data) != input {
						t.Fatalf("spilled output len=%d, want %d", len(data), len(input))
					}
				} else if path != "" {
					_ = os.Remove(path)
					t.Fatal("non-truncated output should not create a temp file")
				}
			}
		})
	}
}

func TestProgressWriterBoundsLongLine(t *testing.T) {
	w := newProgressWriter(nil)
	chunk := bytes.Repeat([]byte("a"), 4096)
	for i := 0; i < 1000; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.pending) > maxProgressLineBytes || !w.pendingTruncated {
		t.Fatalf("pending len=%d truncated=%v", len(w.pending), w.pendingTruncated)
	}
	if len(w.head) > maxPreviewBytes {
		t.Fatalf("head len=%d, cap=%d", len(w.head), maxPreviewBytes)
	}
	if _, err := w.Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	if len(w.last) != 1 || len(w.last[0]) > maxProgressLineBytes {
		t.Fatalf("last lines = %d, first len=%d", len(w.last), len(w.last[0]))
	}
	limit, path := w.finalize()
	if !limit.Truncated || path == "" {
		t.Fatalf("limit=%+v path=%q", limit, path)
	}
	_ = os.Remove(path)
}
