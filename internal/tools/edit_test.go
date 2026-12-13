package tools

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readTestFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEditSingle(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "hello world\n")

	result, err := NewEdit(dir).Run(context.Background(), testCall("edit", `{"path":"a.txt","edits":[{"oldText":"world","newText":"there"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("error: %s", resultText(result))
	}
	if got := readTestFile(t, dir, "a.txt"); got != "hello there\n" {
		t.Fatalf("content = %q", got)
	}
	if !strings.Contains(resultText(result), "1 replacements") {
		t.Fatalf("result = %q", resultText(result))
	}
}

func TestEditMultiple(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "foo bar\n")

	_, err := NewEdit(dir).Run(context.Background(), testCall("edit", `{"path":"a.txt","edits":[{"oldText":"foo","newText":"a"},{"oldText":"bar","newText":"b"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, dir, "a.txt"); got != "a b\n" {
		t.Fatalf("content = %q", got)
	}
}

func TestEditNoMatch(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "hello\n")
	result, err := NewEdit(dir).Run(context.Background(), testCall("edit", `{"path":"a.txt","edits":[{"oldText":"nope","newText":"x"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(resultText(result), "not found") {
		t.Fatalf("result = %+v", result)
	}
}

func TestEditMultipleMatches(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "x x\n")
	result, err := NewEdit(dir).Run(context.Background(), testCall("edit", `{"path":"a.txt","edits":[{"oldText":"x","newText":"y"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(resultText(result), "found 2 times") {
		t.Fatalf("result = %+v", result)
	}
}

func TestEditOverlap(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "abcdef\n")
	result, err := NewEdit(dir).Run(context.Background(), testCall("edit", `{"path":"a.txt","edits":[{"oldText":"abc","newText":"x"},{"oldText":"bcd","newText":"y"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(resultText(result), "overlap") {
		t.Fatalf("result = %+v", result)
	}
}

func TestEditPreservesCRLF(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "a\r\nb\r\n")
	_, err := NewEdit(dir).Run(context.Background(), testCall("edit", `{"path":"a.txt","edits":[{"oldText":"a\nb","newText":"x\ny"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, dir, "a.txt"); got != "x\r\ny\r\n" {
		t.Fatalf("content = %q", got)
	}
}

func TestEditPreservesBOM(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "\xEF\xBB\xBFhello\n")
	_, err := NewEdit(dir).Run(context.Background(), testCall("edit", `{"path":"a.txt","edits":[{"oldText":"hello","newText":"world"}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte{0xEF, 0xBB, 0xBF}) || !strings.Contains(string(got), "world") {
		t.Fatalf("content = %q", got)
	}
}
