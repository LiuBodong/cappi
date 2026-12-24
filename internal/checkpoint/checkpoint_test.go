package checkpoint

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "config", "user.name", "test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, dir, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func TestStoreUnavailableOutsideGit(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, "s1")
	ctx := context.Background()
	if ok, reason := s.Available(ctx); ok || reason == "" {
		t.Fatalf("expected unavailable with reason, got ok=%v reason=%q", ok, reason)
	}
	if _, err := s.Snapshot(ctx); err == nil {
		t.Fatal("expected Snapshot to fail outside git repo")
	}
	if _, err := s.Restore(ctx, "abc"); err == nil {
		t.Fatal("expected Restore to fail outside git repo")
	}
}

func TestSnapshotAndRestorePreserveIndexAndIgnoredFiles(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, ".gitignore", "ignored/\n*.log\n")
	writeFile(t, dir, "a.txt", "v1\n")
	runGit(t, dir, "add", ".gitignore", "a.txt")
	runGit(t, dir, "commit", "-q", "-m", "init")

	// 基线工作区状态：修改 a.txt，新增未跟踪 new.txt 和已暂存 staged.txt。
	writeFile(t, dir, "a.txt", "v2\n")
	writeFile(t, dir, "new.txt", "new-v1\n")
	writeFile(t, dir, "staged.txt", "staged-v1\n")
	runGit(t, dir, "add", "staged.txt")
	writeFile(t, dir, "ignored/cache.bin", "keep-ignored-1\n")
	writeFile(t, dir, "debug.log", "keep-log-1\n")

	beforeStatus := runGit(t, dir, "status", "--porcelain")
	ctx := context.Background()
	s := New(dir, "session/with:bad*chars")
	c1, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot c1: %v", err)
	}
	if afterStatus := runGit(t, dir, "status", "--porcelain"); afterStatus != beforeStatus {
		t.Fatalf("Snapshot modified real index/worktree status:\nbefore:\n%s\nafter:\n%s", beforeStatus, afterStatus)
	}
	if s.Root() != dir {
		t.Fatalf("Root() = %q, want %q", s.Root(), dir)
	}
	// 工作区未变化时复用同一个快照 commit。
	c1Again, err := s.Snapshot(ctx)
	if err != nil || c1Again != c1 {
		t.Fatalf("unchanged Snapshot should reuse commit: got %q (err=%v), want %q", c1Again, err, c1)
	}

	// 在快照之后继续产生修改、删除和新增。
	writeFile(t, dir, "a.txt", "v3\n")
	writeFile(t, dir, "new.txt", "new-v2\n")
	writeFile(t, dir, "sub/extra.txt", "extra-data\n")
	writeFile(t, dir, "staged.txt", "staged-v2\n")
	writeFile(t, dir, "staged2.txt", "staged2-data\n")
	runGit(t, dir, "add", "staged2.txt")
	writeFile(t, dir, "ignored/cache.bin", "keep-ignored-2\n")
	writeFile(t, dir, "debug.log", "keep-log-2\n")

	changed, err := s.ChangedPaths(ctx, c1)
	if err != nil {
		t.Fatalf("ChangedPaths: %v", err)
	}
	got := map[string]bool{}
	for _, p := range changed {
		got[p] = true
	}
	for _, want := range []string{"a.txt", "new.txt", "sub/extra.txt", "staged.txt", "staged2.txt"} {
		if !got[want] {
			t.Fatalf("expected %q in changed paths %v", want, changed)
		}
	}
	for _, ignored := range []string{"ignored/cache.bin", "debug.log"} {
		if got[ignored] {
			t.Fatalf("ignored file %q must not appear in changed paths %v", ignored, changed)
		}
	}

	idxBefore, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}

	res, err := s.Restore(ctx, c1)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if res.RestoredFiles != 3 || res.RemovedFiles != 2 || res.SafetyCommit == "" {
		t.Fatalf("unexpected restore result: %+v", res)
	}
	if got := readFile(t, dir, "a.txt"); got != "v2\n" {
		t.Fatalf("a.txt = %q, want v2", got)
	}
	if got := readFile(t, dir, "new.txt"); got != "new-v1\n" {
		t.Fatalf("new.txt = %q, want new-v1", got)
	}
	if got := readFile(t, dir, "staged.txt"); got != "staged-v1\n" {
		t.Fatalf("staged.txt = %q, want staged-v1", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub/extra.txt")); !os.IsNotExist(err) {
		t.Fatalf("sub/extra.txt should be removed, stat err=%v", err)
	}
	// 忽略文件完全不受还原影响。
	if got := readFile(t, dir, "ignored/cache.bin"); got != "keep-ignored-2\n" {
		t.Fatalf("ignored file changed: %q", got)
	}
	if got := readFile(t, dir, "debug.log"); got != "keep-log-2\n" {
		t.Fatalf("ignored log changed: %q", got)
	}
	// 真实 index 字节级不变（staged2.txt 仍保持已暂存状态）。
	idxAfter, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(idxBefore, idxAfter) {
		t.Fatalf("real index bytes changed during Restore")
	}

	// 保险快照能找回还原前的内容，且还原后相对目标快照应无差异。
	left, err := s.ChangedPaths(ctx, c1)
	if err != nil || len(left) != 0 {
		t.Fatalf("after restore ChangedPaths should be empty, got %v err=%v", left, err)
	}
	safetyContent := runGit(t, dir, "show", res.SafetyCommit+":sub/extra.txt")
	if safetyContent != "extra-data" {
		t.Fatalf("safety commit should keep extra.txt content, got %q", safetyContent)
	}
}

func TestSnapshotEmptyRepoWithoutHeadAndSubdirectoryCwd(t *testing.T) {
	dir := initRepo(t)
	sub := filepath.Join(dir, "pkg", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := New(sub, "sub-session")
	// 空仓库（无 HEAD）+ 子目录 cwd。
	c0, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot in empty repo: %v", err)
	}
	writeFile(t, dir, "pkg/a.txt", "from-a\n")
	writeFile(t, dir, "top.txt", "top-level\n")
	res, err := s.Restore(ctx, c0)
	if err != nil {
		t.Fatalf("restore to empty snapshot: %v", err)
	}
	if res.RemovedFiles != 2 {
		t.Fatalf("expected 2 removed files, got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "top.txt")); !os.IsNotExist(err) {
		t.Fatalf("top-level file added after target snapshot should be removed")
	}
	if s.Root() != dir {
		t.Fatalf("subdirectory store root = %q, want %q", s.Root(), dir)
	}
}

func TestStoreRedetectsGitRepoChanges(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := New(dir, "s1")

	// 启动时不是 git 仓库：探测失败不缓存。
	if ok, reason := s.Available(ctx); ok || reason == "" {
		t.Fatalf("expected unavailable before git init, got ok=%v reason=%q", ok, reason)
	}
	runGit(t, dir, "init", "-q")
	if ok, reason := s.Available(ctx); !ok {
		t.Fatalf("store should detect git repo after init without rebuild: %s", reason)
	}
	if s.Root() != dir {
		t.Fatalf("Root() = %q, want %q", s.Root(), dir)
	}

	// 成功结果会缓存；移除 .git 后需要 Refresh 才会重新探测并失败。
	if err := os.RemoveAll(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Available(ctx); !ok {
		t.Fatal("successful detection should stay cached until Refresh")
	}
	s.Refresh()
	if ok, reason := s.Available(ctx); ok || reason == "" {
		t.Fatalf("Refresh should re-detect missing git dir, got ok=%v reason=%q", ok, reason)
	}
}
