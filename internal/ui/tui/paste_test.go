package tui

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"cappi/internal/ai"
)

func TestOutgoingMessageMergesPendingImages(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", SupportsImages: true})
	m.pendingImages = []ai.Image{{MIMEType: "image/png", Data: "abc"}}
	message := m.outgoingMessage("look")
	if len(message.Images()) != 1 {
		t.Fatalf("images = %d", len(message.Images()))
	}
	if len(m.pendingImages) != 0 {
		t.Fatal("pending images should clear after send")
	}

	m.pendingImages = []ai.Image{{MIMEType: "image/png", Data: "abc"}}
	message = m.outgoingMessage("")
	if len(message.Images()) != 1 || message.Text() != "" {
		t.Fatalf("image-only message = %+v", message.Content)
	}
}

func TestHighlightMatchPreservesANSI(t *testing.T) {
	line := "\x1b[31mneedle\x1b[0m and needle"
	out := highlightMatch(line, "needle")
	if !strings.Contains(out, "\x1b[31m") {
		t.Fatalf("original color lost: %q", out)
	}
	if !strings.Contains(out, reverseOn) || !strings.Contains(out, reverseOff) {
		t.Fatalf("missing reverse markers: %q", out)
	}
	plain := stripANSI(out)
	if plain != "needle and needle" {
		t.Fatalf("plain = %q", plain)
	}
}

func TestVisualHeightAccountsForWrap(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 20})
	m.viewport.SetWidth(20)
	if got := m.visualHeight("12345678901234567890123456789012345678901234567890"); got != 3 {
		t.Fatalf("height = %d", got)
	}
	if got := m.visualHeight("a\nb"); got != 2 {
		t.Fatalf("height = %d", got)
	}
}
