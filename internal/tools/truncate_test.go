package tools

import (
	"strings"
	"testing"
)

func TestLimitTextSmall(t *testing.T) {
	limit := LimitText("hello\nworld\n")
	if limit.Truncated {
		t.Fatal("should not be truncated")
	}
	if limit.Content != "hello\nworld" {
		t.Fatalf("content = %q", limit.Content)
	}
	if limit.OutputLines != 2 {
		t.Fatalf("lines = %d", limit.OutputLines)
	}
}

func TestLimitTextLines(t *testing.T) {
	limit := LimitText(strings.Repeat("x\n", MaxLines+500))
	if !limit.Truncated || limit.By != "lines" {
		t.Fatalf("limit = %+v", limit)
	}
	if limit.OutputLines != MaxLines {
		t.Fatalf("lines = %d", limit.OutputLines)
	}
}

func TestLimitTextBytes(t *testing.T) {
	limit := LimitText(strings.Repeat("a", MaxBytes+100))
	if !limit.Truncated || limit.By != "bytes" {
		t.Fatalf("limit = %+v", limit)
	}
	if len(limit.Content) > MaxBytes {
		t.Fatalf("content bytes = %d", len(limit.Content))
	}
}
