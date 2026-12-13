package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
)

func TestRenderFencedCodeFrame(t *testing.T) {
	res := renderMarkdown("before\n\n```go\nx := 1\n```\n\nafter", 60, true, true)
	plain := stripANSI(res.text)
	for _, want := range []string{"╭─ go", "[Copy]", "│  x := 1", "╰"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in:\n%s", want, plain)
		}
	}
	if len(res.copies) != 1 {
		t.Fatalf("copies = %d", len(res.copies))
	}
	if res.copies[0].text != "x := 1" {
		t.Fatalf("copy text = %q", res.copies[0].text)
	}
	if res.copies[0].width != len(copyLabel) || res.copies[0].col <= 0 {
		t.Fatalf("copy region = %+v", res.copies[0])
	}
}

func TestRenderFencedCodeWithoutCopyLabel(t *testing.T) {
	res := renderMarkdown("```go\nx := 1\n```", 60, true, false)
	plain := stripANSI(res.text)
	if strings.Contains(plain, "[Copy]") {
		t.Fatalf("streaming frame should not show label:\n%s", plain)
	}
	if len(res.copies) != 0 {
		t.Fatalf("copies = %d", len(res.copies))
	}
	if !strings.Contains(plain, "╭─ go") {
		t.Fatalf("missing frame:\n%s", plain)
	}
}

func TestCodeCopyAtHitsLabel(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.width = 60
	b := &block{kind: blockAssistant, text: "```go\nx := 1\n```"}
	m.addFinal(b)
	if len(b.copies) != 1 {
		t.Fatalf("copies = %d", len(b.copies))
	}
	target := b.copies[0]
	text, ok := m.codeCopyAt(b.lineStart+target.line, target.col)
	if !ok || text != "x := 1" {
		t.Fatalf("hit = %v %q", ok, text)
	}
	if _, ok := m.codeCopyAt(b.lineStart+target.line, target.col-1); ok {
		t.Fatal("click outside label should miss")
	}
}

func TestClickCodeCopyLabel(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	b := &block{kind: blockAssistant, text: "```go\nx := 1\n```"}
	m.addFinal(b)
	if len(b.copies) != 1 {
		t.Fatalf("copies = %d", len(b.copies))
	}
	target := b.copies[0]
	_, cmd := m.Update(tea.MouseClickMsg{
		X:      target.col,
		Y:      b.lineStart + target.line + 1,
		Button: tea.MouseLeft,
	})
	if cmd == nil {
		t.Fatal("click on [Copy] did not return a clipboard command")
	}
	found := false
	for _, item := range m.toasts {
		if strings.Contains(item.text, "copied code") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing copy toast: %+v", m.toasts)
	}
}

func TestCodeBlockExpandsTabsForDisplayOnly(t *testing.T) {
	res := renderMarkdown("```go\nif x {\n\treturn\n}\n```", 60, true, true)
	plain := stripANSI(res.text)
	if !strings.Contains(plain, "    return") {
		t.Fatalf("tab not expanded for display:\n%s", plain)
	}
	if len(res.copies) != 1 || res.copies[0].text != "if x {\n\treturn\n}" {
		t.Fatalf("copy text should keep tabs: %+v", res.copies)
	}
}
