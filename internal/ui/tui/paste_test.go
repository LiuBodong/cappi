package tui

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/ai"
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

func TestUserDisplayShowsImages(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", SupportsImages: true})
	if got := m.userDisplay("hello"); got != "hello" {
		t.Fatalf("no images = %q", got)
	}
	m.pendingImages = []ai.Image{{MIMEType: "image/png", Data: "abc"}}
	if got := m.userDisplay("look"); got != "<图片>look" {
		t.Fatalf("with text = %q", got)
	}
	if got := m.userDisplay(""); got != "<图片>" {
		t.Fatalf("image only = %q", got)
	}
	m.pendingImages = append(m.pendingImages, ai.Image{MIMEType: "image/png", Data: "abc"})
	if got := m.userDisplay(""); got != "<2 张图片>" {
		t.Fatalf("two images = %q", got)
	}
}

func TestPasteMultilineKeepsInputPanelOnScreen(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	content := strings.Repeat("line\n", 30) + "\n\n\n"
	_, _ = m.Update(tea.PasteMsg{Content: content})
	view := m.View()
	lines := strings.Split(view.Content, "\n")
	if len(lines) > 24 {
		t.Fatalf("view has %d lines, terminal height is 24", len(lines))
	}
	plain := stripANSI(view.Content)
	if !strings.Contains(plain, "╯") {
		t.Fatalf("input panel bottom border is off screen:\n%s", plain)
	}
}

func TestReadURIListFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "截图 one.png")
	if err := os.WriteFile(path, []byte("fake-png"), 0o600); err != nil {
		t.Fatal(err)
	}
	uri := (&url.URL{Scheme: "file", Path: path}).String()
	raw := "# copied files\r\n\r\n" + uri + "\r\n" +
		"https://example.com/a.png\r\n" +
		"file:///definitely/not/exists.png\r\n"
	files := readURIListFiles([]byte(raw))
	if len(files) != 1 || string(files[0]) != "fake-png" {
		t.Fatalf("files = %q", files)
	}
}
