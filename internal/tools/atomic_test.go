package tools

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func TestWriteToolAtomicPreservesModeAndSymlink(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.sh")
	if err := os.WriteFile(realPath, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "link.sh")
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Fatal(err)
	}

	w := NewWrite(dir)
	call := ai.ToolCall{
		Name:      "write",
		Arguments: json.RawMessage(`{"path":"link.sh","content":"#!/bin/sh\necho new\n"}`),
	}
	res, err := w.Run(t.Context(), call, nil)
	if err != nil || res.IsError {
		t.Fatalf("write failed: res=%+v err=%v", res, err)
	}

	// 符号链接不能被替换成普通文件。
	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("atomic rename must not replace the symlink itself")
	}
	got, _ := os.ReadFile(realPath)
	if string(got) != "#!/bin/sh\necho new\n" {
		t.Fatalf("real.sh content = %q", got)
	}
	realInfo, _ := os.Stat(realPath)
	if realInfo.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %o, want 755", realInfo.Mode().Perm())
	}
	// 目录里不能残留临时文件。
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("unexpected leftover files in dir: %v", entries)
	}
}

func TestEditToolAtomicPreservesBOMCRLFAndMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "win.txt")
	content := append([]byte{0xEF, 0xBB, 0xBF}, []byte("a\r\nb\r\n")...)
	if err := os.WriteFile(p, content, 0o640); err != nil {
		t.Fatal(err)
	}
	ed := NewEdit(dir)
	call := ai.ToolCall{
		Name:      "edit",
		Arguments: json.RawMessage(`{"path":"win.txt","edits":[{"oldText":"b","newText":"B"}]}`),
	}
	res, err := ed.Run(t.Context(), call, nil)
	if err != nil || res.IsError {
		t.Fatalf("edit failed: res=%+v err=%v", res, err)
	}
	got, _ := os.ReadFile(p)
	want := append([]byte{0xEF, 0xBB, 0xBF}, []byte("a\r\nB\r\n")...)
	if !bytes.Equal(got, want) {
		t.Fatalf("content mismatch: got %q, want %q", got, want)
	}
	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o, want 640", info.Mode().Perm())
	}
}

func TestWriteFileAtomicCleansTempOnFailure(t *testing.T) {
	dir := t.TempDir()
	// 让目标路径是一个非空目录，os.Rename 文件到非空目录会失败。
	targetDir := filepath.Join(dir, "occupied")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := writeFileAtomic(targetDir, []byte("data"), 0o644)
	if err == nil {
		t.Fatal("expected rename failure when target is a non-empty directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "occupied" {
		t.Fatalf("temporary file was not cleaned up after failure: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(targetDir, "keep")); err != nil {
		t.Fatal("existing target directory content should remain intact")
	}
}

func TestLockFileReclaimsAndSerializes(t *testing.T) {
	keys := []string{"/tmp/lock-a", "/tmp/lock-b", "/tmp/lock-c", "/tmp/lock-d"}
	counters := make([]int, len(keys))
	const workers = 16
	const iters = 200

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				idx := (w + i) % len(keys)
				unlock := lockFile(keys[idx])
				// 非原子计数：只有在同一把锁互斥正确且不会被第三把锁打断时才不会丢更新。
				counters[idx]++
				unlock()
			}
		}(w)
	}
	wg.Wait()

	want := workers * iters / len(keys)
	for i, got := range counters {
		if got != want {
			t.Fatalf("counter[%d] = %d, want %d (lock mutual exclusion broken)", i, got, want)
		}
	}
	fileLocksMu.Lock()
	size := len(fileLocks)
	fileLocksMu.Unlock()
	if size != 0 {
		t.Fatalf("fileLocks map leaked %d entries after all unlocks", size)
	}
}
