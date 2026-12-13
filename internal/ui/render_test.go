package ui

import (
	"bytes"
	"strings"
	"testing"
)

func TestRendererCodeBlock(t *testing.T) {
	var out bytes.Buffer
	r := NewRenderer(&out, false)
	r.Write("before\n```go\nfmt.Println(\"hi\")\n```\nafter")
	r.Flush()

	got := out.String()
	if strings.Contains(got, "```") {
		t.Fatalf("fence should be hidden:\n%s", got)
	}
	if !strings.Contains(got, "  fmt.Println(\"hi\")\n") {
		t.Fatalf("code should be indented:\n%s", got)
	}
	if !strings.Contains(got, "before\n") || !strings.Contains(got, "after\n") {
		t.Fatalf("text missing:\n%s", got)
	}
}

func TestRendererColor(t *testing.T) {
	var out bytes.Buffer
	r := NewRenderer(&out, true)
	r.Write("```\ncode\n```\n")
	r.Flush()

	got := out.String()
	if !strings.Contains(got, codeBackground) || !strings.Contains(got, ansiReset) {
		t.Fatalf("missing color codes:\n%q", got)
	}
}

func TestRendererUnclosedCodeBlock(t *testing.T) {
	var out bytes.Buffer
	r := NewRenderer(&out, false)
	r.Write("```\ncode")
	r.Flush()

	if !strings.Contains(out.String(), "  code\n") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestRendererPlainText(t *testing.T) {
	var out bytes.Buffer
	r := NewRenderer(&out, false)
	r.Write("hello\nworld")
	r.Flush()

	if out.String() != "hello\nworld\n" {
		t.Fatalf("output = %q", out.String())
	}
}
