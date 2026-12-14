package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRenderEditDiffNoBlankLines(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 80
	raw := json.RawMessage(`{"path":"internal/ui/tui/diff.go","edits":[{"oldText":"line1\nline2\nline3\nline4\nline5\n","newText":"line1\nline2\nCHANGED\nline4\nline5\n"}]}`)
	b := &block{kind: blockTool, toolName: "edit", toolArgs: "internal/ui/tui/diff.go", toolStats: "+1 -1", toolRaw: raw, toolDone: true, toolDur: time.Millisecond}

	for _, mode := range []string{"compact", "native"} {
		m.ui.ToolView.Mode = mode
		out := stripANSI(m.renderBlock(b))
		for _, line := range strings.Split(out, "\n") {
			if strings.TrimSpace(line) == "" {
				t.Fatalf("%s: blank line in edit block:\n%s", mode, out)
			}
		}
		if strings.Contains(out, "line1") || strings.Contains(out, "line5") {
			t.Fatalf("%s: distant context should be compacted away:\n%s", mode, out)
		}
		if !strings.Contains(out, "line2") || !strings.Contains(out, "line4") || !strings.Contains(out, "CHANGED") {
			t.Fatalf("%s: missing change with nearby context:\n%s", mode, out)
		}
	}
}

func TestEditDiffPreviewLimit(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 80
	var oldLines, newLines strings.Builder
	for i := 0; i < 20; i++ {
		oldLines.WriteString("old line\n")
		newLines.WriteString("new line\n")
	}
	args, _ := json.Marshal(map[string]any{
		"path": "a.go",
		"edits": []map[string]string{{
			"oldText": oldLines.String(),
			"newText": newLines.String(),
		}},
	})
	b := &block{
		kind:      blockTool,
		toolName:  "edit",
		toolArgs:  "a.go",
		toolStats: "+20 -20",
		toolRaw:   args,
		toolDone:  true,
	}

	out := stripANSI(m.renderBlock(b))
	diffRows := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  + ") || strings.HasPrefix(line, "  - ") {
			diffRows++
		}
	}
	if diffRows != diffPreviewMaxLines {
		t.Fatalf("diff rows = %d, want %d:\n%s", diffRows, diffPreviewMaxLines, out)
	}
	if !strings.Contains(out, "more diff lines") {
		t.Fatalf("missing fold hint:\n%s", out)
	}
	if !m.toolFoldable(b) {
		t.Fatal("truncated edit block should be foldable")
	}
}
