package tui

import (
	"strings"
	"testing"
)

// referenceLines 是不带行缓存的旧实现，用来确认缓存前后输出一致。
func referenceLines(m *Model) []string {
	content := m.historyBuf
	if m.current != nil {
		if rendered := m.renderBlock(m.current); rendered != "" {
			content += rendered + "\n"
		}
	}
	content = strings.TrimRight(content, "\n")
	if content == "" {
		return nil
	}
	return strings.Split(content, "\n")
}

func TestContentLinesMatchReference(t *testing.T) {
	for _, width := range []int{40, 80} {
		m := testModel(t, Config{})
		m.width = width
		m.addFinal(&block{kind: blockUser, text: "hello\n"})
		m.addFinal(&block{kind: blockAssistant, text: "# Title\n\nbody"})
		m.addFinal(&block{kind: blockInfo, text: "info"})

		got := m.contentLines()
		want := referenceLines(m)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("width %d lines mismatch:\ngot  %#v\nwant %#v", width, got, want)
		}
	}
}

func TestContentLinesMatchReferenceWhileStreaming(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 80
	m.addFinal(&block{kind: blockUser, text: "hello\n"})
	m.current = &block{kind: blockAssistant, text: "streaming", final: true}

	got := m.contentLines()
	want := referenceLines(m)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("streaming lines mismatch:\ngot  %#v\nwant %#v", got, want)
	}
}

func TestAssistantStreamingRendersMarkdown(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 60
	streaming := &block{kind: blockAssistant, text: "**bold** text"}
	m.blocks = append(m.blocks, streaming)
	m.current = streaming

	lines := m.contentLines()
	if len(lines) == 0 {
		t.Fatal("expected lines while streaming")
	}
	if streaming.renderedWidth != m.contentWidth() {
		t.Fatalf("renderedWidth = %d, want %d", streaming.renderedWidth, m.contentWidth())
	}
	plain := stripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "bold") || strings.Contains(plain, "**") {
		t.Fatalf("streaming markdown not rendered:\n%s", plain)
	}

	m.width = 40
	m.contentLines()
	if streaming.renderedWidth != m.contentWidth() {
		t.Fatalf("width change not applied: %d != %d", streaming.renderedWidth, m.contentWidth())
	}
}
