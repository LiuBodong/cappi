package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadOffsetLimit(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "1\n2\n3\n")

	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"a.txt","offset":2,"limit":2}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("error: %s", resultText(result))
	}
	if got := resultText(result); got != "2\n3\n" {
		t.Fatalf("content = %q", got)
	}
}

func TestReadTruncatesLines(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", strings.Repeat("line\n", 2500))

	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"a.txt"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	text := resultText(result)
	if !strings.Contains(text, "Showing lines 1-2000") || !strings.Contains(text, "offset=2001") {
		t.Fatalf("content = %q", text)
	}
	if _, ok := result.Details["totalLines"]; ok {
		t.Fatalf("truncated read should not scan to EOF to count total lines: %v", result.Details)
	}
}

func TestReadStopsAfterLimitLookahead(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	for i := 0; i < 50000; i++ {
		b.WriteString("line\n")
	}
	writeTestFile(t, dir, "big.txt", b.String())

	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"big.txt","limit":20}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("error: %s", resultText(result))
	}
	text := resultText(result)
	if strings.Count(text, "line\n") != 20 {
		t.Fatalf("selected lines = %d, want 20", strings.Count(text, "line\n"))
	}
	if !strings.Contains(text, "offset=21") {
		t.Fatalf("missing next offset: %q", text)
	}
	if result.Details["lines"] != 20 {
		t.Fatalf("details = %v", result.Details)
	}
	if _, ok := result.Details["totalLines"]; ok {
		t.Fatalf("limited read should stop after lookahead: %v", result.Details)
	}
}

func TestReadLongLine(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", strings.Repeat("x", MaxBytes+100))

	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"a.txt"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resultText(result), "exceeds") {
		t.Fatalf("content = %q", resultText(result))
	}
}

func TestReadBinary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"a.bin"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(resultText(result), "binary") {
		t.Fatalf("result = %+v", result)
	}
}

func TestReadEmpty(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "")
	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"a.txt"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError || resultText(result) != "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestReadOffsetBeyondEOF(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "1\n2\n")
	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"a.txt","offset":10}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(resultText(result), "beyond end") {
		t.Fatalf("result = %+v", result)
	}
}

func TestReadImage(t *testing.T) {
	dir := t.TempDir()
	data := testPNG(t, 10, 10)
	if err := os.WriteFile(filepath.Join(dir, "a.png"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := NewRead(dir, true).Run(context.Background(), testCall("read", `{"path":"a.png"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("error: %s", resultText(result))
	}
	if len(result.Content) != 2 {
		t.Fatalf("blocks = %d", len(result.Content))
	}
	if result.Content[1].Type != ai.BlockImage || result.Content[1].Image == nil {
		t.Fatalf("image block = %+v", result.Content[1])
	}
	if result.Content[1].Image.MIMEType != "image/png" || result.Content[1].Image.Data == "" {
		t.Fatalf("image = %+v", result.Content[1].Image)
	}
	if got := result.Details["image"]; got != "10x10" {
		t.Fatalf("details = %v", result.Details)
	}
}

func TestReadImageUnsupportedModel(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), testPNG(t, 10, 10), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := NewRead(dir, false).Run(context.Background(), testCall("read", `{"path":"a.png"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("blocks = %d", len(result.Content))
	}
	if !strings.Contains(resultText(result), "does not accept image input") {
		t.Fatalf("text = %q", resultText(result))
	}
}
