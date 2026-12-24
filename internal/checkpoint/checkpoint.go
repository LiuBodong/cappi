// Package checkpoint 用 git 对象库存储和恢复工作区文件快照。
// 所有快照操作都使用临时 index 文件，绝不改动用户的真实暂存区、HEAD、分支或 stash。
package checkpoint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Store 为某个会话的工作目录管理快照，所有快照 commit 都挂在同一个内部 ref 下。
type Store struct {
	cwd     string
	ref     string
	checked bool
	avail   bool
	root    string
	realIdx string
	reason  string
}

// New 创建一个工作区快照管理器。sessionID 会被转义成安全的 git ref 片段。
func New(cwd, sessionID string) *Store {
	return &Store{cwd: cwd, ref: "refs/cappi/checkpoints/" + sanitizeRefPart(sessionID)}
}

func sanitizeRefPart(s string) string {
	if s == "" {
		return "default"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "default"
	}
	return out
}

// Root 返回 git 仓库根目录；未确认可用前返回空串。
func (s *Store) Root() string {
	s.check(context.Background())
	return s.root
}

// Refresh 丢弃已缓存的探测结果，让下一次操作重新检查当前目录是否是可用的 git 工作区。
// 用于 /reload、切换会话，以及每轮用户消息前重新探测。
func (s *Store) Refresh() {
	s.checked = false
	s.avail = false
	s.root = ""
	s.realIdx = ""
	s.reason = ""
}

func (s *Store) check(ctx context.Context) {
	if s.checked {
		return
	}
	// 只有探测成功才缓存；探测失败不缓存，这样运行中 git init 后
	// 无需重启或重建 Store，下一次操作就会自动生效。
	s.avail = false
	s.root = ""
	s.realIdx = ""
	s.reason = ""
	if _, err := exec.LookPath("git"); err != nil {
		s.reason = "未安装 git，无法创建文件快照"
		return
	}
	out, err := s.git(ctx, s.cwd, nil, nil, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(out) != "true" {
		s.reason = "当前目录不在 git 工作区内，无法创建文件快照"
		return
	}
	rootOut, err := s.git(ctx, s.cwd, nil, nil, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(rootOut) == "" {
		s.reason = "无法确定 git 仓库根目录"
		return
	}
	s.root = strings.TrimSpace(rootOut)
	idxOut, err := s.git(ctx, s.cwd, nil, nil, "rev-parse", "--git-path", "index")
	if err == nil {
		idxPath := strings.TrimSpace(idxOut)
		if idxPath != "" {
			if !filepath.IsAbs(idxPath) {
				idxPath = filepath.Join(s.cwd, idxPath)
			}
			s.realIdx = idxPath
		}
	}
	s.avail = true
	s.checked = true
}

// Available 返回当前目录是否支持 git 快照；不支持时返回原因。
func (s *Store) Available(ctx context.Context) (bool, string) {
	s.check(ctx)
	return s.avail, s.reason
}

func (s *Store) git(ctx context.Context, dir string, env []string, stdin []byte, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	base := append(os.Environ(), "GIT_LITERAL_PATHSPECS=1", "GIT_TERMINAL_PROMPT=0")
	cmd.Env = append(base, env...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// tempIndex 复制真实 index 以复用 git 的 stat 缓存，避免每次快照重新哈希所有文件。
func (s *Store) tempIndex() (string, func(), error) {
	tmpDir, err := os.MkdirTemp("", "cappi-git-index-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }
	idx := filepath.Join(tmpDir, "index")
	if s.realIdx != "" {
		if data, err := os.ReadFile(s.realIdx); err == nil && len(data) > 0 {
			if err := os.WriteFile(idx, data, 0o600); err != nil {
				cleanup()
				return "", nil, err
			}
		}
	}
	return idx, cleanup, nil
}

func (s *Store) indexEnv(idx string) []string {
	return []string{"GIT_INDEX_FILE=" + idx}
}

// writeTree 把当前工作区（含未跟踪的非忽略文件）写成一个 tree 对象，返回 tree SHA。
func (s *Store) writeTree(ctx context.Context) (string, error) {
	if ok, reason := s.Available(ctx); !ok {
		return "", errors.New(reason)
	}
	idx, cleanup, err := s.tempIndex()
	if err != nil {
		return "", err
	}
	defer cleanup()
	env := s.indexEnv(idx)

	// 没有可用 index 种子时用 HEAD（或空树）初始化临时 index。
	if _, err := os.Stat(idx); err != nil {
		if _, err := s.git(ctx, s.root, env, nil, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
			if _, err := s.git(ctx, s.root, env, nil, "read-tree", "HEAD"); err != nil {
				return "", err
			}
		} else if _, err := s.git(ctx, s.root, env, nil, "read-tree", "--empty"); err != nil {
			return "", err
		}
	}
	if _, err := s.git(ctx, s.root, env, nil, "add", "-A"); err != nil {
		return "", err
	}
	out, err := s.git(ctx, s.root, env, nil, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (s *Store) refHead(ctx context.Context) string {
	out, err := s.git(ctx, s.root, nil, nil, "rev-parse", "--verify", "-q", s.ref)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (s *Store) commitTree(ctx context.Context, tree string, parents []string) (string, error) {
	args := []string{
		"-c", "user.name=cappi", "-c", "user.email=cappi@localhost",
		"commit-tree", tree,
	}
	seen := map[string]bool{}
	for _, p := range parents {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		args = append(args, "-p", p)
	}
	out, err := s.git(ctx, s.root, nil, []byte("cappi workspace checkpoint\n"), args...)
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(out)
	if _, err := s.git(ctx, s.root, nil, nil, "update-ref", s.ref, commit); err != nil {
		return "", err
	}
	return commit, nil
}

// Snapshot 为当前工作区状态创建一个快照 commit 并返回其 SHA。
// 工作区自上次快照以来没有变化时直接复用上一个 commit，不制造冗余对象。
func (s *Store) Snapshot(ctx context.Context) (string, error) {
	tree, err := s.writeTree(ctx)
	if err != nil {
		return "", err
	}
	head := s.refHead(ctx)
	if head != "" {
		if prevTree, err := s.treeOf(ctx, head); err == nil && prevTree == tree {
			return head, nil
		}
	}
	parents := []string{}
	if head != "" {
		parents = append(parents, head)
	}
	return s.commitTree(ctx, tree, parents)
}

func (s *Store) treeOf(ctx context.Context, commit string) (string, error) {
	out, err := s.git(ctx, s.root, nil, nil, "rev-parse", commit+"^{tree}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (s *Store) diffTrees(ctx context.Context, treeA, treeB string) ([]string, error) {
	if treeA == treeB {
		return nil, nil
	}
	out, err := s.git(ctx, s.root, nil, nil, "diff-tree", "-r", "--no-renames", "--name-only", "-z", treeA, treeB)
	if err != nil {
		return nil, err
	}
	return splitNUL(out), nil
}

func splitNUL(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\x00")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ChangedPaths 返回目标快照与当前工作区之间有差异的文件路径（相对于仓库根目录）。
func (s *Store) ChangedPaths(ctx context.Context, commit string) ([]string, error) {
	if ok, reason := s.Available(ctx); !ok {
		return nil, errors.New(reason)
	}
	if commit == "" {
		return nil, errors.New("empty checkpoint commit")
	}
	targetTree, err := s.treeOf(ctx, commit)
	if err != nil {
		return nil, err
	}
	curTree, err := s.writeTree(ctx)
	if err != nil {
		return nil, err
	}
	return s.diffTrees(ctx, targetTree, curTree)
}

// RestoreResult 描述一次文件还原的结果。
type RestoreResult struct {
	RestoredFiles int      // 内容被写回目标快照状态的文件数
	RemovedFiles  int      // 目标快照中不存在、被移除的文件数
	RemovedPaths  []string // 被移除的文件（相对仓库根目录）
	SafetyCommit  string   // 还原前为当前工作区留下的保险快照 commit（未发生改动时为空）
}

// Restore 把工作区中目标快照与当前状态有差异的文件还原到目标快照。
// 只处理非忽略文件之间的差异；.gitignore 忽略的文件（如 node_modules）原样保留。
// 还原前会自动为当前工作区拍一张保险快照，用户误操作后仍能找回原状态。
func (s *Store) Restore(ctx context.Context, commit string) (RestoreResult, error) {
	var res RestoreResult
	if ok, reason := s.Available(ctx); !ok {
		return res, errors.New(reason)
	}
	targetTree, err := s.treeOf(ctx, commit)
	if err != nil {
		return res, err
	}
	curTree, err := s.writeTree(ctx)
	if err != nil {
		return res, err
	}
	changed, err := s.diffTrees(ctx, targetTree, curTree)
	if err != nil {
		return res, err
	}
	if len(changed) == 0 {
		return res, nil
	}

	// 先留保险快照；即使后续恢复失败，用户也能找回还原前状态。
	safety, err := s.Snapshot(ctx)
	if err != nil {
		return res, fmt.Errorf("create safety checkpoint: %w", err)
	}
	res.SafetyCommit = safety

	out, err := s.git(ctx, s.root, nil, nil, "ls-tree", "-z", "-r", "--full-tree", "--name-only", targetTree)
	if err != nil {
		return res, err
	}
	inTarget := make(map[string]bool)
	for _, p := range splitNUL(out) {
		inTarget[p] = true
	}

	var present, absent []string
	for _, rel := range changed {
		if !safeRelPath(rel) {
			return res, fmt.Errorf("unsafe path from git diff: %q", rel)
		}
		if inTarget[rel] {
			present = append(present, rel)
		} else {
			absent = append(absent, rel)
		}
	}

	// 先删后写，避免文件/目录类型互换时冲突。
	// 父目录比子路径长，倒序删除可以避免残留空目录挡住恢复。
	sort.Slice(absent, func(i, j int) bool { return len(absent[i]) > len(absent[j]) })
	for _, rel := range absent {
		full := filepath.Join(s.root, filepath.FromSlash(rel))
		if err := removeFileAndEmptyParents(full, s.root); err != nil {
			return res, fmt.Errorf("remove %s: %w", rel, err)
		}
		res.RemovedPaths = append(res.RemovedPaths, rel)
	}
	res.RemovedFiles = len(absent)

	if len(present) > 0 {
		tmpDir, err := os.MkdirTemp("", "cappi-restore-index-*")
		if err != nil {
			return res, err
		}
		defer os.RemoveAll(tmpDir)
		tmpIndex := filepath.Join(tmpDir, "index")
		env := s.indexEnv(tmpIndex)
		if _, err := s.git(ctx, s.root, env, nil, "read-tree", targetTree); err != nil {
			return res, err
		}
		const batchSize = 200
		for start := 0; start < len(present); start += batchSize {
			end := min(start+batchSize, len(present))
			stdin := []byte(strings.Join(present[start:end], "\x00") + "\x00")
			// 使用临时 index 执行 checkout，不会改动用户的真实暂存区。
			if _, err := s.git(ctx, s.root, env, stdin, "checkout", commit, "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
				return res, err
			}
		}
	}
	res.RestoredFiles = len(present)

	// 把保险快照和目标快照都作为父节点挂到会话 ref 下，确保两者都不会被 git GC 回收。
	restoredTree, err := s.writeTree(ctx)
	if err != nil {
		return res, fmt.Errorf("snapshot restored worktree: %w", err)
	}
	if _, err := s.commitTree(ctx, restoredTree, []string{safety, commit}); err != nil {
		return res, fmt.Errorf("record post-restore snapshot: %w", err)
	}
	return res, nil
}

func safeRelPath(rel string) bool {
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
		return false
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, ".."+string(filepath.Separator))
}

// removeFileAndEmptyParents 删除单个文件/符号链接，并清理因此变空的父目录（不碰非空目录）。
func removeFileAndEmptyParents(full, root string) error {
	cleanRoot := filepath.Clean(root)
	cleanFull := filepath.Clean(full)
	if cleanFull == cleanRoot || !strings.HasPrefix(cleanFull, cleanRoot+string(filepath.Separator)) {
		return fmt.Errorf("refuse to remove outside repository root: %s", full)
	}
	info, err := os.Lstat(cleanFull)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		// 只对空目录生效，非空目录（例如含未跟踪忽略文件）绝不递归删除。
		if err := os.Remove(cleanFull); err != nil {
			return err
		}
	} else if err := os.Remove(cleanFull); err != nil {
		return err
	}
	for dir := filepath.Dir(cleanFull); dir != cleanRoot && strings.HasPrefix(dir, cleanRoot+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if err := os.Remove(dir); err != nil {
			break // 目录非空或不可删即停止，安全忽略
		}
	}
	return nil
}
