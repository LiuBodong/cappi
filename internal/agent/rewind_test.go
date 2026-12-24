package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

func initGitDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmds := [][]string{
		{"init", "-q"},
		{"config", "user.name", "test"},
		{"config", "user.email", "test@example.com"},
		{"config", "commit.gpgsign", "false"},
	}
	for _, args := range cmds {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func writeRepoFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func findUserEntryID(t *testing.T, sess *session.Memory, text string) string {
	t.Helper()
	for _, e := range sess.Entries() {
		if e.Type == session.EntryMessage && e.Message != nil && e.Message.Role == ai.RoleUser && e.Message.Text() == text {
			return e.ID
		}
	}
	t.Fatalf("user entry %q not found", text)
	return ""
}

func findAssistantTextEntryID(t *testing.T, sess *session.Memory, text string) string {
	t.Helper()
	for _, e := range sess.Entries() {
		if e.Type == session.EntryMessage && e.Message != nil && e.Message.Role == ai.RoleAssistant && e.Message.Text() == text {
			return e.ID
		}
	}
	t.Fatalf("assistant entry %q not found", text)
	return ""
}

func twoWriteTurnsProvider() *scriptedProvider {
	return &scriptedProvider{replies: []ai.Message{
		toolCallMessage("c1", "write", `{"path":"file.txt","content":"one\n"}`),
		assistantText("turn1 done"),
		{
			Role: ai.RoleAssistant,
			Content: []ai.Block{
				{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{ID: "c2", Name: "write", Arguments: json.RawMessage(`{"path":"file.txt","content":"two\n"}`)}},
				{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{ID: "c2b", Name: "write", Arguments: json.RawMessage(`{"path":"newfile.txt","content":"created\n"}`)}},
			},
			StopReason: ai.StopToolCalls,
		},
		assistantText("turn2 done"),
	}}
}

func TestRewindRestoreFilesAndKeepFiles(t *testing.T) {

	// 子测试：只回退对话，文件保留现状并写入 <workspace_state> 上下文提示。
	t.Run("keep files notifies model", func(t *testing.T) {
		dir := initGitDir(t)
		writeRepoFile(t, dir, "file.txt", "base\n")
		provider := twoWriteTurnsProvider()
		ag := New(provider, tools.NewRegistry(tools.NewWrite(dir)), "sys", 100, 10)
		ag.ConfigureWorkspace(dir, true)
		sess := session.NewMemory()
		ag.AttachSession(sess)
		defer ag.Close()
		ctx := context.Background()
		if _, err := ag.Run(ctx, "prompt 1"); err != nil {
			t.Fatal(err)
		}
		if _, err := ag.Run(ctx, "prompt 2"); err != nil {
			t.Fatal(err)
		}
		u2 := findUserEntryID(t, sess, "prompt 2")

		plan := ag.PlanRewind(u2, true)
		if !plan.Found || !plan.NeedsFileChoice || len(plan.ChangedPaths) != 2 {
			t.Fatalf("unexpected plan: %+v", plan)
		}

		res, err := ag.Rewind(ctx, RewindRequest{EntryID: u2, Before: true, RestoreFiles: false})
		if err != nil {
			t.Fatal(err)
		}
		if res.Restored || !res.NoticeAdded || res.RemainingChangedFiles != 2 {
			t.Fatalf("unexpected rewind result: %+v", res)
		}
		// 磁盘保持现状。
		if b, _ := os.ReadFile(filepath.Join(dir, "file.txt")); string(b) != "two\n" {
			t.Fatalf("disk file.txt should stay 'two', got %q", b)
		}
		// 模型上下文最后一条是 <workspace_state> 提示，且不包含 prompt 2。
		msgs := ag.Messages()
		last := msgs[len(msgs)-1]
		if last.Role != ai.RoleUser || !strings.HasPrefix(last.Text(), WorkspaceTag) {
			t.Fatalf("last message should be workspace notice, got %+v", last)
		}
		if !strings.Contains(last.Text(), filepath.Join(dir, "file.txt")) {
			t.Fatalf("workspace notice should list changed file path:\n%s", last.Text())
		}
		for _, m := range msgs {
			if m.Text() == "prompt 2" {
				t.Fatal("prompt 2 should have been removed from active context")
			}
		}
		// 持久化后重建会话（模拟 /resume）仍然保留提示。
		if got := sess.Context(); got[len(got)-1].Text() != last.Text() {
			t.Fatal("workspace notice should be persisted in session context")
		}
	})

	// 子测试：连文件一起回退，回到 prompt 2 执行前的精确工作区状态。
	t.Run("restore files rewinds disk to snapshot", func(t *testing.T) {
		dir := initGitDir(t)
		writeRepoFile(t, dir, "file.txt", "base\n")
		provider := twoWriteTurnsProvider()
		ag := New(provider, tools.NewRegistry(tools.NewWrite(dir)), "sys", 100, 10)
		ag.ConfigureWorkspace(dir, true)
		sess := session.NewMemory()
		ag.AttachSession(sess)
		defer ag.Close()
		ctx := context.Background()
		if _, err := ag.Run(ctx, "prompt 1"); err != nil {
			t.Fatal(err)
		}
		if _, err := ag.Run(ctx, "prompt 2"); err != nil {
			t.Fatal(err)
		}
		u2 := findUserEntryID(t, sess, "prompt 2")

		res, err := ag.Rewind(ctx, RewindRequest{EntryID: u2, Before: true, RestoreFiles: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Restored || res.NoticeAdded || res.SafetyCommit == "" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "file.txt")); string(b) != "one\n" {
			t.Fatalf("file.txt should be restored to 'one', got %q", b)
		}
		if _, err := os.Stat(filepath.Join(dir, "newfile.txt")); !os.IsNotExist(err) {
			t.Fatalf("newfile.txt created in turn 2 should be removed on rewind to before turn 2")
		}
		// 没有差异时不写 <workspace_state>。
		for _, m := range ag.Messages() {
			if strings.HasPrefix(m.Text(), WorkspaceTag) {
				t.Fatal("should not add workspace notice when files were restored")
			}
		}
	})

	// 子测试：回退后还能向前切回更晚分支，磁盘也恢复到更晚分支的快照。
	t.Run("switch forward restores later files", func(t *testing.T) {
		dir := initGitDir(t)
		writeRepoFile(t, dir, "file.txt", "base\n")
		provider := twoWriteTurnsProvider()
		ag := New(provider, tools.NewRegistry(tools.NewWrite(dir)), "sys", 100, 10)
		ag.ConfigureWorkspace(dir, true)
		sess := session.NewMemory()
		ag.AttachSession(sess)
		defer ag.Close()
		ctx := context.Background()
		if _, err := ag.Run(ctx, "prompt 1"); err != nil {
			t.Fatal(err)
		}
		if _, err := ag.Run(ctx, "prompt 2"); err != nil {
			t.Fatal(err)
		}
		u2 := findUserEntryID(t, sess, "prompt 2")
		turn2Done := findAssistantTextEntryID(t, sess, "turn2 done")
		if _, err := ag.Rewind(ctx, RewindRequest{EntryID: u2, Before: true, RestoreFiles: true}); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "file.txt")); string(b) != "one\n" {
			t.Fatalf("after rewind file.txt = %q", b)
		}
		// 向前切到第二轮最终回复对应的节点。
		res, err := ag.Rewind(ctx, RewindRequest{EntryID: turn2Done, RestoreFiles: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Restored {
			t.Fatalf("forward switch should restore files: %+v", res)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "file.txt")); string(b) != "two\n" {
			t.Fatalf("after forward switch file.txt = %q, want two", b)
		}
	})
}

func TestRewindNonGitDegradesWithContextNotice(t *testing.T) {
	dir := t.TempDir()
	writeRepoFile(t, dir, "notes.txt", "hello\n")
	provider := &scriptedProvider{replies: []ai.Message{
		assistantText("chat only reply"),
		toolCallMessage("e1", "edit", `{"path":"notes.txt","edits":[{"oldText":"hello","newText":"changed"}]}`),
		assistantText("edited notes"),
	}}
	ag := New(provider, tools.NewRegistry(tools.NewEdit(dir)), "sys", 100, 10)
	ag.ConfigureWorkspace(dir, true) // 非 git 目录，快照不可用
	sess := session.NewMemory()
	ag.AttachSession(sess)
	defer ag.Close()
	ctx := context.Background()

	if _, err := ag.Run(ctx, "just chat"); err != nil {
		t.Fatal(err)
	}
	// 先纯聊天回退，离开的分支没有改文件，不应写入多余提示。
	chatReplyID := findAssistantTextEntryID(t, sess, "chat only reply")
	res, err := ag.Rewind(ctx, RewindRequest{EntryID: chatReplyID, RestoreFiles: false})
	if err != nil || res.NoticeAdded {
		t.Fatalf("pure chat rewind should not add workspace notice: res=%+v err=%v", res, err)
	}
	// 再执行一轮带 edit 的对话，然后切回最早的用户消息之前。
	if _, err := ag.Run(ctx, "edit notes"); err != nil {
		t.Fatal(err)
	}
	u1 := findUserEntryID(t, sess, "just chat")
	plan := ag.PlanRewind(u1, true)
	if plan.NeedsFileChoice || plan.TargetCommit != "" {
		t.Fatalf("non-git dir should have no snapshot choice: %+v", plan)
	}
	if len(plan.AbandonedPaths) == 0 || plan.AbandonedPaths[0] != "notes.txt" {
		t.Fatalf("expected abandoned path notes.txt, got %v", plan.AbandonedPaths)
	}
	// 即使调用方传 RestoreFiles=true，无快照时也要安全降级，并在磁盘有改动时告知模型。
	res, err = ag.Rewind(ctx, RewindRequest{EntryID: u1, Before: true, RestoreFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Restored || !res.NoticeAdded {
		t.Fatalf("non-git rewind should fall back to notice: %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(b) != "changed\n" {
		t.Fatalf("notes.txt must remain unchanged on non-git fallback")
	}
	last := ag.Messages()[len(ag.Messages())-1]
	if !strings.HasPrefix(last.Text(), WorkspaceTag) || !strings.Contains(last.Text(), filepath.Join(dir, "notes.txt")) {
		t.Fatalf("notice should contain absolute path of abandoned edit: %s", last.Text())
	}
	// JSON 序列化会话条目时快照旁路条目不会破坏消息内容。
	if _, err := json.Marshal(sess.Entries()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceDetectionFollowsGitLifecycle(t *testing.T) {
	dir := t.TempDir()
	provider := &scriptedProvider{replies: []ai.Message{
		assistantText("first"),
		assistantText("second"),
		assistantText("third"),
	}}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 10)
	ag.ConfigureWorkspace(dir, true)
	sess := session.NewMemory()
	ag.AttachSession(sess)
	defer ag.Close()
	ctx := context.Background()

	checkpointCount := func() int {
		n := 0
		for _, e := range sess.Entries() {
			if e.Type == session.EntryFileCheckpoint {
				n++
			}
		}
		return n
	}

	if _, err := ag.Run(ctx, "before git init"); err != nil {
		t.Fatal(err)
	}
	if got := checkpointCount(); got != 0 {
		t.Fatalf("non-git dir should not record checkpoint, got %d", got)
	}

	// 运行中 git init 后，下一条用户消息前应重新探测并开始记录快照。
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if _, err := ag.Run(ctx, "after git init"); err != nil {
		t.Fatal(err)
	}
	if got := checkpointCount(); got != 1 {
		t.Fatalf("expected checkpoint after git init, got %d", got)
	}

	// 运行中移除 .git 后，下一条消息前也会重新探测，不再写入新快照记录。
	if err := os.RemoveAll(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(ctx, "after removing git dir"); err != nil {
		t.Fatal(err)
	}
	if got := checkpointCount(); got != 1 {
		t.Fatalf("removed git dir should not record new checkpoint, got %d", got)
	}
}
