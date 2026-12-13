package tui

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"cappi/internal/ai"
)

func TestRenderUserBlockFillsWidth(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 40
	out := m.renderBlock(&block{kind: blockUser, text: "hello"})
	if width := lipgloss.Width(out); width != 40 {
		t.Fatalf("user block width = %d, want 40:\n%s", width, out)
	}
	if !strings.Contains(out, "hello") {
		t.Fatalf("missing text:\n%s", out)
	}
}

func TestRenderToolPreviewAndExpand(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 60
	tool := &block{
		kind:       blockTool,
		toolName:   "bash",
		toolArgs:   "ls",
		toolDone:   true,
		toolOutput: "line1\nline2\nline3\nline4\nline5\nline6",
		toolDur:    5 * time.Millisecond,
	}

	preview := m.renderBlock(tool)
	plain := stripANSI(preview)
	if !strings.Contains(plain, "✓ bash(ls)") {
		t.Fatalf("missing success header:\n%s", plain)
	}
	if strings.Contains(plain, "line6") {
		t.Fatalf("preview should hide line6:\n%s", plain)
	}
	if !strings.Contains(plain, "more lines") {
		t.Fatalf("missing expand hint:\n%s", plain)
	}

	m.expanded = true
	full := stripANSI(m.renderBlock(tool))
	if !strings.Contains(full, "line6") {
		t.Fatalf("expanded view should show line6:\n%s", full)
	}

	tool.toolErr = true
	errorView := stripANSI(m.renderBlock(tool))
	if !strings.Contains(errorView, "✗ bash(ls)") || !strings.Contains(errorView, "Failed") {
		t.Fatalf("missing error header:\n%s", errorView)
	}
}

func TestToolCallStats(t *testing.T) {
	edit := ai.ToolCall{
		Name:      "edit",
		Arguments: json.RawMessage(`{"path":"a.go","edits":[{"oldText":"a\nb\n","newText":"a\nb\nc"}]}`),
	}
	if got := toolCallStats(edit); got != "+3 -2" {
		t.Fatalf("edit stats = %q", got)
	}
	write := ai.ToolCall{
		Name:      "write",
		Arguments: json.RawMessage(`{"path":"a.go","content":"x\ny\n"}`),
	}
	if got := toolCallStats(write); got != "2 lines" {
		t.Fatalf("write stats = %q", got)
	}
	if got := toolCallStats(ai.ToolCall{Name: "bash", Arguments: json.RawMessage(`{"command":"ls"}`)}); got != "" {
		t.Fatalf("bash stats = %q", got)
	}
}

func TestRenderMarkdownFallback(t *testing.T) {
	if out := renderMarkdown("   \n", 40, true, false).text; out != "" {
		t.Fatalf("empty markdown = %q", out)
	}
	out := stripANSI(renderMarkdown("# Title\n\nbody text", 40, true, false).text)
	if !strings.Contains(out, "Title") || !strings.Contains(out, "body") || !strings.Contains(out, "text") {
		t.Fatalf("unexpected markdown output:\n%s", out)
	}
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiPattern.ReplaceAllString(s, "")
}
