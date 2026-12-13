package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteCreatesDirectories(t *testing.T) {
	dir := t.TempDir()
	_, err := NewWrite(dir).Run(context.Background(), testCall("write", `{"path":"a/b/c.txt","content":"hello"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "a", "b", "c.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("content = %q", data)
	}
}

func TestWriteOverwrites(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "old")
	_, err := NewWrite(dir).Run(context.Background(), testCall("write", `{"path":"a.txt","content":"new"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, dir, "a.txt"); got != "new" {
		t.Fatalf("content = %q", got)
	}
}
