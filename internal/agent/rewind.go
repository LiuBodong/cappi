package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/checkpoint"
	"github.com/LiuBodong/cappi/internal/session"
)

// WorkspaceTag 标记「只切换了对话、文件没有回滚」的上下文提示消息。
// TUI 识别这个前缀，把它渲染成提示块而不是用户输入气泡。
const WorkspaceTag = "<workspace_state>"

const maxWorkspaceNoticePaths = 80

// ConfigureWorkspace 设置工作目录并开启/关闭文件快照。
func (a *Agent) ConfigureWorkspace(cwd string, checkpointEnabled bool) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.cwd = cwd
	a.checkpointEnabled = checkpointEnabled
	a.ckptStore = nil
	a.ckptStoreKey = ""
}

func (a *Agent) workDir() string {
	if a.cwd != "" {
		return a.cwd
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

// checkpointStore 按当前会话 ID 返回快照管理器；会话重建（/new 等）后自动切换 ref。
func (a *Agent) checkpointStore() *checkpoint.Store {
	if !a.checkpointEnabled || a.sess == nil {
		return nil
	}
	cwd := a.workDir()
	key := cwd + "\x00" + a.sess.ID()
	if a.ckptStore == nil || a.ckptStoreKey != key {
		a.ckptStore = checkpoint.New(cwd, a.sess.ID())
		a.ckptStoreKey = key
	}
	return a.ckptStore
}

// captureBeforeUser 在用户消息写入前拍快照；未开启快照或不在 git 仓库时返回 ("", nil)。
func (a *Agent) captureBeforeUser(ctx context.Context) (string, error) {
	store := a.checkpointStore()
	if store == nil {
		return "", nil
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	// 每轮用户消息前重新探测：运行中 git init 或移除 .git 都能立刻生效。
	store.Refresh()
	if ok, _ := store.Available(sctx); !ok {
		return "", nil
	}
	return store.Snapshot(sctx)
}

func (a *Agent) recordUserCheckpoint(targetID, commit string, captureErr error) {
	if a.sess == nil || targetID == "" || (commit == "" && captureErr == nil) {
		return
	}
	details := map[string]any{"phase": "before_user"}
	if captureErr != nil {
		details["error"] = captureErr.Error()
	} else {
		details["commit"] = commit
	}
	if err := a.sess.AppendFileCheckpoint(targetID, details); err != nil {
		a.emit(Notice{Text: "record file checkpoint failed: " + err.Error()})
	}
}

func (a *Agent) recordToolsCheckpoint(ctx context.Context) {
	store := a.checkpointStore()
	if store == nil || a.sess == nil {
		return
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if ok, _ := store.Available(sctx); !ok {
		return
	}
	commit, err := store.Snapshot(sctx)
	targetID := a.sess.LeafID()
	if targetID == "" {
		return
	}
	details := map[string]any{"phase": "after_tools"}
	if err != nil {
		details["error"] = err.Error()
	} else {
		details["commit"] = commit
	}
	if err := a.sess.AppendFileCheckpoint(targetID, details); err != nil {
		a.emit(Notice{Text: "record file checkpoint failed: " + err.Error()})
	}
}

// RewindPlan 在真正回退前给用户展示的预览信息。
type RewindPlan struct {
	EntryID           string
	Before            bool
	Found             bool
	TargetCommit      string   // 目标位置的快照 commit，空表示没有可用快照
	UnavailableReason string   // 没有可用快照时的原因
	ChangedPaths      []string // 目标快照与当前磁盘之间不同的文件（相对仓库根目录）
	NeedsFileChoice   bool     // 有可用快照且磁盘确实有差异，值得询问用户是否还原文件
	AbandonedPaths    []string // 当前活跃分支将被离开的部分中，edit/write 工具改过的文件
	AbandonedBash     bool     // 将被离开的部分中执行过 bash（可能也改动过文件）
	LeavingCount      int      // 当前活跃分支将被离开的条目数
}

// RewindRequest 指定一次会话分支切换。
type RewindRequest struct {
	EntryID      string
	Before       bool   // 把 leaf 移到目标条目之前（用于把目标用户消息放回输入框）
	RestoreFiles bool   // 是否把磁盘文件还原到目标位置的快照
	WithSummary  bool   // 是否先把离开的分支压缩成 branch_summary
	SummaryNote  string // 传给摘要请求的用户补充说明
}

// RewindResult 汇报回退结果。
type RewindResult struct {
	LeafID                string
	Summary               string
	Restored              bool   // 是否执行了文件还原
	FilesRestored         int    // 写回旧内容的文件数
	FilesRemoved          int    // 删除的新增文件数
	SafetyCommit          string // 还原前的保险快照 commit
	RemainingChangedFiles int    // 文件未回滚时，磁盘与目标快照仍有多少文件差异
	NoticeAdded           bool   // 是否向模型上下文写入了 <workspace_state> 提示
}

// PlanRewind 计算回退到目标位置的文件差异与离开分支的工具修改情况；不修改任何状态。
func (a *Agent) PlanRewind(entryID string, before bool) RewindPlan {
	a.runMu.Lock()
	defer a.runMu.Unlock()

	plan := RewindPlan{EntryID: entryID, Before: before}
	if a.sess == nil {
		plan.UnavailableReason = "当前没有会话"
		return plan
	}
	entries := a.sess.Entries()
	target, ok := findEntry(entries, entryID)
	if !ok {
		plan.UnavailableReason = "未找到目标条目"
		return plan
	}
	plan.Found = true

	forkPoint := entryID
	if before {
		forkPoint = parentIDOf(target)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	store := a.checkpointStore()
	var commit string
	var reason string
	if store == nil {
		reason = "文件快照未开启"
	} else if avail, why := store.Available(ctx); !avail {
		reason = why
	} else {
		commit, reason = targetCheckpoint(entries, entryID, forkPoint, before)
	}

	if commit != "" {
		changed, err := store.ChangedPaths(ctx, commit)
		if err == nil {
			plan.TargetCommit = commit
			plan.ChangedPaths = changed
			plan.NeedsFileChoice = len(changed) > 0
		} else {
			plan.UnavailableReason = "无法比较文件快照差异: " + err.Error()
		}
	} else {
		plan.UnavailableReason = reason
	}

	abandoned := abandonedBranchEntries(entries, a.sess.LeafID(), forkPoint)
	plan.LeavingCount = len(abandoned)
	plan.AbandonedPaths, plan.AbandonedBash = abandonedToolTargets(abandoned)
	return plan
}

// Rewind 执行会话分支切换，按请求决定是否还原文件或写入上下文提示。
// 顺序上先完成 LLM 摘要（失败则什么都不改），再处理文件，最后移动会话 leaf 并同步 history。
func (a *Agent) Rewind(ctx context.Context, req RewindRequest) (RewindResult, error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()

	var res RewindResult
	if a.sess == nil {
		return res, errors.New("no session")
	}
	entries := a.sess.Entries()
	target, ok := findEntry(entries, req.EntryID)
	if !ok {
		return res, fmt.Errorf("entry %q not found", req.EntryID)
	}
	forkPoint := req.EntryID
	if req.Before {
		forkPoint = parentIDOf(target)
	}
	currentLeaf := a.sess.LeafID()

	// 1. 先算摘要：LLM 调用失败时，会话和磁盘都还没动。
	summary := ""
	if req.WithSummary {
		tail := session.BranchEntriesAfter(entries, currentLeaf, forkPoint)
		var err error
		summary, err = a.summarizeBranch(ctx, tail, req.SummaryNote)
		if err != nil {
			return res, err
		}
	}

	// git 文件操作不允许被外部取消打断到一半（使用 WithoutCancel + 超时兜底）。
	gctx, gcancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer gcancel()

	store := a.checkpointStore()
	targetCommit := ""
	if store != nil {
		if avail, _ := store.Available(gctx); avail {
			targetCommit, _ = targetCheckpoint(entries, req.EntryID, forkPoint, req.Before)
		}
	}

	// 2. 处理文件。
	abandonedPaths, abandonedBash := abandonedToolTargets(abandonedBranchEntries(entries, currentLeaf, forkPoint))
	var changedPaths []string
	if targetCommit != "" {
		if req.RestoreFiles {
			rr, err := store.Restore(gctx, targetCommit)
			res.FilesRestored = rr.RestoredFiles
			res.FilesRemoved = rr.RemovedFiles
			res.SafetyCommit = rr.SafetyCommit
			res.Restored = err == nil
			if err != nil {
				return res, fmt.Errorf("restore files failed (pre-restore state saved in snapshot %s): %w", shortHash(rr.SafetyCommit), err)
			}
		} else if changed, err := store.ChangedPaths(gctx, targetCommit); err == nil {
			changedPaths = changed
		}
	}

	// 3. 移动会话 leaf 并写分支摘要。
	if forkPoint == "" {
		a.sess.ResetLeaf()
	} else if err := a.sess.Fork(forkPoint); err != nil {
		return res, err
	}
	if summary != "" {
		if err := a.sess.AppendBranchSummary(summary, map[string]any{"forkedFrom": req.EntryID}); err != nil {
			return res, err
		}
	}
	a.history = a.sess.Context()
	a.setLastInput(0)
	a.lastRequestLen = 0
	a.refreshContextTokens()
	res.LeafID = a.sess.LeafID()
	res.Summary = summary

	// 4. 文件没有一起还原时，若磁盘与目标位置不一致，必须把真实情况告诉模型，
	// 并持久化成会话消息，保证 /resume 或重新打开后模型依然知道。
	if !res.Restored {
		if targetCommit != "" && len(changedPaths) > 0 {
			res.RemainingChangedFiles = len(changedPaths)
			root := store.Root()
			absPaths := make([]string, 0, len(changedPaths))
			for _, rel := range changedPaths {
				absPaths = append(absPaths, filepath.Join(root, filepath.FromSlash(rel)))
			}
			notice := buildWorkspaceNotice(absPaths, false, false, root)
			a.appendWorkspaceNotice(notice)
			res.NoticeAdded = true
		} else if targetCommit == "" && (len(abandonedPaths) > 0 || abandonedBash) {
			res.NoticeAdded = true
			notice := buildWorkspaceNotice(resolvePaths(a.workDir(), abandonedPaths), abandonedBash, true, a.workDir())
			a.appendWorkspaceNotice(notice)
		}
	}
	return res, nil
}

func (a *Agent) appendWorkspaceNotice(text string) {
	msg := ai.Message{
		Role:      ai.RoleUser,
		Content:   []ai.Block{{Type: ai.BlockText, Text: text}},
		Timestamp: time.Now().UnixMilli(),
	}
	a.history = append(a.history, msg)
	if err := a.persist(msg); err != nil {
		a.emit(Notice{Text: "failed to record workspace state notice: " + err.Error()})
	}
	a.refreshContextTokens()
}

func buildWorkspaceNotice(paths []string, bashRan, noSnapshot bool, baseDir string) string {
	var b strings.Builder
	b.WriteString(WorkspaceTag + "\n")
	b.WriteString("The user switched the conversation branch without rolling back filesystem changes. ")
	b.WriteString("The conversation history now ends at an earlier point, but files on disk may still contain edits from abandoned turns or later work.\n\n")
	if noSnapshot {
		b.WriteString("No file snapshot is available for that conversation point, so files were left untouched. ")
		b.WriteString("The abandoned part of the conversation included file edits or shell commands. ")
		if bashRan {
			b.WriteString("(Shell commands were run in the abandoned branch; they may have modified files beyond the explicit edit/write paths listed below.)\n")
		} else {
			b.WriteByte('\n')
		}
	} else {
		b.WriteString(fmt.Sprintf("Files on disk that currently differ from this conversation point's snapshot (absolute paths; base directory %s):\n", baseDir))
	}
	if len(paths) > 0 {
		for i, p := range paths {
			if i >= maxWorkspaceNoticePaths {
				b.WriteString(fmt.Sprintf("- ... and %d more files\n", len(paths)-i))
				break
			}
			fmt.Fprintf(&b, "- %s\n", p)
		}
		b.WriteByte('\n')
	}
	b.WriteString("Before assuming file contents or re-applying edits, inspect the current files on disk (e.g. read, or git status / git diff) instead of relying on earlier tool outputs from the abandoned branch.")
	b.WriteString("\n" + "</workspace_state>")
	return b.String()
}

// targetCheckpoint 找出目标位置对应的快照 commit。
// 返回 ("", reason) 表示没有可靠快照可用，绝不退回到更早的陈旧快照冒充当前节点。
func targetCheckpoint(entries []session.Entry, entryID, forkPoint string, before bool) (string, string) {
	records := map[string]session.Entry{}
	for _, e := range entries {
		if e.Type == session.EntryFileCheckpoint && e.TargetID != "" {
			records[e.TargetID] = e
		}
	}
	commitOf := func(targetID string) (string, bool, string) {
		rec, ok := records[targetID]
		if !ok {
			return "", false, ""
		}
		if c, ok := rec.Details["commit"].(string); ok && c != "" {
			return c, true, ""
		}
		why := "该位置的快照记录失败"
		if e, ok := rec.Details["error"].(string); ok && e != "" {
			why = "该位置的快照记录失败: " + e
		}
		return "", true, why // 失败记录是屏障，不能越过它去拿更早的快照
	}

	if before {
		// before 模式回到用户消息之前：该用户消息自己的 before_user 快照最精确。
		if commit, present, why := commitOf(entryID); present {
			return commit, why
		}
	}
	path := session.PathEntriesPublic(entries, forkPoint)
	for i := len(path) - 1; i >= 0; i-- {
		if commit, present, why := commitOf(path[i].ID); present {
			return commit, why
		}
	}
	return "", "目标位置之前没有记录文件快照（可能是历史旧会话或更早的回退点）"
}

func findEntry(entries []session.Entry, id string) (session.Entry, bool) {
	for _, e := range entries {
		if e.ID == id {
			return e, true
		}
	}
	return session.Entry{}, false
}

func parentIDOf(e session.Entry) string {
	if e.ParentID == nil {
		return ""
	}
	return *e.ParentID
}

// abandonedBranchEntries 返回当前活跃路径上、不在 forkPoint 上下文路径里的条目。
func abandonedBranchEntries(entries []session.Entry, currentLeaf, forkPoint string) []session.Entry {
	keep := map[string]bool{}
	for _, e := range session.PathEntriesPublic(entries, forkPoint) {
		keep[e.ID] = true
	}
	var out []session.Entry
	for _, e := range session.PathEntriesPublic(entries, currentLeaf) {
		if !keep[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

func abandonedToolTargets(entries []session.Entry) (paths []string, bashRan bool) {
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Type != session.EntryMessage || e.Message == nil || e.Message.Role != ai.RoleAssistant {
			continue
		}
		for _, call := range e.Message.ToolCalls() {
			switch call.Name {
			case "edit", "write":
				var args struct {
					Path string `json:"path"`
				}
				if json.Unmarshal(call.Arguments, &args) == nil && args.Path != "" && !seen[args.Path] {
					seen[args.Path] = true
					paths = append(paths, args.Path)
				}
			case "bash":
				bashRan = true
			}
		}
	}
	return paths, bashRan
}

func resolvePaths(cwd string, paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if filepath.IsAbs(p) {
			out = append(out, p)
		} else {
			out = append(out, filepath.Join(cwd, p))
		}
	}
	return out
}

func shortHash(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
