package tui

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"
	glamouransi "charm.land/glamour/v2/ansi"
	"charm.land/lipgloss/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

func TestRenderUserBlockFillsWidth(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 40
	out := m.renderBlock(&block{kind: blockUser, text: "hello"})
	if width := lipgloss.Width(out); width != 40 {
		t.Fatalf("user block width = %d, want 40:\n%s", width, out)
	}
	if !strings.Contains(out, "hello") {
		t.Fatalf("missing text:\n%s", out)
	}
}

func TestRenderToolPreviewAndExpand(t *testing.T) {
	m := testModel(t, Config{})
	m.width = 60
	tool := &block{
		kind:       blockTool,
		toolName:   "bash",
		toolArgs:   "ls",
		toolDone:   true,
		toolOutput: "line1\nline2\nline3\nline4\nline5\nline6",
		toolDur:    5 * time.Millisecond,
	}

	preview := m.renderBlock(tool)
	plain := stripANSI(preview)
	if !strings.Contains(plain, "● bash(ls)") {
		t.Fatalf("missing success marker:\n%s", plain)
	}
	if strings.Contains(plain, "line6") {
		t.Fatalf("preview should hide line6:\n%s", plain)
	}
	if !strings.Contains(plain, "more lines") || !strings.Contains(plain, "ctrl+o") {
		t.Fatalf("missing expand hint:\n%s", plain)
	}

	m.expanded = true
	full := stripANSI(m.renderBlock(tool))
	if !strings.Contains(full, "line6") {
		t.Fatalf("expanded view should show line6:\n%s", full)
	}

	tool.toolErr = true
	errorView := stripANSI(m.renderBlock(tool))
	if !strings.Contains(errorView, "● bash(ls)") || !strings.Contains(errorView, "Failed") {
		t.Fatalf("missing error header:\n%s", errorView)
	}
}

// 工具块行首有状态圆点；运行中显示动态计时。
func TestToolMarkerAndRunningElapsed(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.width = 60
	running := &block{
		kind:      blockTool,
		toolName:  "bash",
		toolArgs:  "sleep 5",
		toolStart: time.Now().Add(-3 * time.Second),
	}
	out := stripANSI(m.renderBlock(running))
	if !strings.Contains(out, "● bash(sleep 5)") {
		t.Fatalf("missing marker:\n%s", out)
	}
	if !strings.Contains(out, "Running · 3s") {
		t.Fatalf("missing running elapsed:\n%s", out)
	}

	running.toolDone = true
	running.toolDur = 3 * time.Second
	running.toolStart = time.Time{}
	done := stripANSI(m.renderBlock(running))
	if !strings.Contains(done, "Done") || strings.Contains(done, "Running") {
		t.Fatalf("done rendering:\n%s", done)
	}
}

func TestToolCallStats(t *testing.T) {
	edit := ai.ToolCall{
		Name:      "edit",
		Arguments: json.RawMessage(`{"path":"a.go","edits":[{"oldText":"a\nb\n","newText":"a\nb\nc"}]}`),
	}
	if got := toolCallStats(edit); got != "+3 -2" {
		t.Fatalf("edit stats = %q", got)
	}
	write := ai.ToolCall{
		Name:      "write",
		Arguments: json.RawMessage(`{"path":"a.go","content":"x\ny\n"}`),
	}
	if got := toolCallStats(write); got != "2 lines" {
		t.Fatalf("write stats = %q", got)
	}
	if got := toolCallStats(ai.ToolCall{Name: "bash", Arguments: json.RawMessage(`{"command":"ls"}`)}); got != "" {
		t.Fatalf("bash stats = %q", got)
	}
}

func TestRenderMarkdownFallback(t *testing.T) {
	if out := renderMarkdown("   \n", 40, true, false).text; out != "" {
		t.Fatalf("empty markdown = %q", out)
	}
	out := stripANSI(renderMarkdown("# Title\n\nbody text", 40, true, false).text)
	if !strings.Contains(out, "Title") || !strings.Contains(out, "body") || !strings.Contains(out, "text") {
		t.Fatalf("unexpected markdown output:\n%s", out)
	}
}

func TestMarkdownKeepsTildes(t *testing.T) {
	in := "4. 3.8 输出更长：平均约 ~~10201060 token（3.6 为 877995）~~，范围 3~5 与 10~20，行内 `x~y`"
	out := renderMarkdown(in, 200, true, false).text
	if strings.Contains(out, ";9m") {
		t.Fatalf("正文里不应出现删除线：\n%q", out)
	}
	plain := stripANSI(out)
	for _, want := range []string{"~~10201060 token（3.6 为 877995）~~", "3~5", "10~20", "x~y"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("缺少 %q：\n%s", want, plain)
		}
	}
}

func TestMarkdownRendersLatex(t *testing.T) {
	inline := stripANSI(renderMarkdown("加速度 $a=\\frac{F}{m}$ 与 $x_i^2$", 80, true, false).text)
	if strings.Contains(inline, "$") || !strings.Contains(inline, "F/m") || !strings.Contains(inline, "xᵢ²") {
		t.Fatalf("行内公式未按 Unicode 排版：\n%s", inline)
	}

	display := stripANSI(renderMarkdown("$$\n\\frac{1}{3}\n$$", 60, true, false).text)
	if strings.Contains(display, "$") || !strings.Contains(display, "─") {
		t.Fatalf("独立公式未按分式展开：\n%s", display)
	}

	fence := "\x60\x60\x60bash\necho $HOME $((1+2))\n\x60\x60\x60"
	code := stripANSI(renderMarkdown(fence, 60, true, false).text)
	if !strings.Contains(code, "echo $HOME $((1+2))") {
		t.Fatalf("代码块里的 $ 被改写：\n%s", code)
	}

	cur := stripANSI(renderMarkdown("行内 \x60$x$\x60 保持原样", 60, true, false).text)
	if !strings.Contains(cur, "$x$") {
		t.Fatalf("行内代码里的 $ 被改写：\n%s", cur)
	}

	bad := stripANSI(renderMarkdown("$\\frac{a}{b}", 60, true, false).text)
	if !strings.Contains(bad, "frac") {
		t.Fatalf("不完整公式应原样保留：\n%s", bad)
	}

	price := stripANSI(renderMarkdown("价格 $5 和 $10 的区间", 60, true, false).text)
	if !strings.Contains(price, "$5") || !strings.Contains(price, "$10") {
		t.Fatalf("货币符号被当成公式：\n%s", price)
	}
}

func TestMarkdownMathToggle(t *testing.T) {
	const in = "公式 $$a=\\frac{F}{m}$$ 与 $x_i^2$"
	on := stripANSI(renderMarkdownWith(in, 60, true, false, true).text)
	if strings.Contains(on, "$$") || !strings.Contains(on, "─") {
		t.Fatalf("开启时公式应排版：\n%s", on)
	}
	off := stripANSI(renderMarkdownWith(in, 60, true, false, false).text)
	if !strings.Contains(off, "$$a=\\frac{F}{m}$$") || !strings.Contains(off, "$x_i^2$") {
		t.Fatalf("关闭时应保留源码：\n%s", off)
	}
}

func TestMarkdownHeadingsDropMarkers(t *testing.T) {
	for _, dark := range []bool{true, false} {
		out := renderMarkdown("# H1\n\n## H2\n\n### H3\n\n#### H4\n", 60, dark, false).text
		plain := stripANSI(out)
		if strings.Contains(plain, "#") {
			t.Fatalf("dark=%v heading markers left in output:\n%q", dark, plain)
		}
		for _, want := range []string{"H1", "H2", "H3", "H4"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("dark=%v missing %q in %q", dark, want, plain)
			}
		}
		if !strings.Contains(out, "\x1b[") {
			t.Fatalf("dark=%v headings lost their styling", dark)
		}
	}
}

func TestMarkdownHeadingLevelsDiffer(t *testing.T) {
	for _, dark := range []bool{true, false} {
		cfg := markdownStyles(dark)
		levels := []glamouransi.StyleBlock{cfg.H2, cfg.H3, cfg.H4, cfg.H5, cfg.H6}
		seen := map[string]bool{}
		for i, h := range levels {
			if h.Color == nil || h.Bold == nil || h.Prefix != "" {
				t.Fatalf("dark=%v H%d style is incomplete: %+v", dark, i+2, h)
			}
			key := *h.Color + "/" + strconv.FormatBool(*h.Bold)
			if seen[key] {
				t.Fatalf("dark=%v H%d repeats the style of an earlier level", dark, i+2)
			}
			seen[key] = true
		}
		if !*cfg.H2.Bold || *cfg.H6.Bold {
			t.Fatalf("dark=%v heading emphasis does not taper off", dark)
		}

		out := renderMarkdown("# H1\n\n## H2\n\n### H3\n\n#### H4\n\n##### H5\n\n###### H6\n", 60, dark, false).text
		distinct := map[string]bool{}
		for _, seq := range ansiPattern.FindAllString(out, -1) {
			if strings.HasPrefix(seq, "\x1b[38;2;") {
				distinct[seq] = true
			}
		}
		if len(distinct) < len(levels) {
			t.Fatalf("dark=%v only %d distinct heading colors in rendered output", dark, len(distinct))
		}
	}
}

func TestAssistantBlockRefreshesWhileStreaming(t *testing.T) {
	m := testModel(t, Config{})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	b := &block{kind: blockAssistant, text: "# 标题\n"}
	first := stripANSI(m.renderBlock(b))
	if !strings.Contains(first, "标题") {
		t.Fatalf("first render = %q", first)
	}

	b.text += "正文内容"
	b.renderedAt = time.Now().Add(-2 * streamRenderInterval)
	second := stripANSI(m.renderBlock(b))
	if second == first || !strings.Contains(second, "正文内容") {
		t.Fatalf("streaming block stayed on the first render:\n%s", second)
	}
}

func TestThinkingStreamHasNoBlankLines(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp", Model: "m"})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	for _, text := range []string{"first line", strings.Repeat("\n", 30), "second line"} {
		m.handleAgentEvent(agent.MessageUpdate{Delta: ai.Delta{Kind: ai.DeltaThinking, Text: text}})
	}
	m.finishCurrent()

	thinking := m.blocks[len(m.blocks)-1]
	for _, line := range strings.Split(stripANSI(m.renderBlock(thinking)), "\n") {
		if strings.TrimSpace(line) == "" {
			t.Fatalf("blank line in thinking block: %q", stripANSI(m.renderBlock(thinking)))
		}
	}
	maxBlank, blank := 0, 0
	for _, line := range m.contentLines() {
		if strings.TrimSpace(stripANSI(line)) == "" {
			blank++
			maxBlank = max(maxBlank, blank)
		} else {
			blank = 0
		}
	}
	if maxBlank > 1 {
		t.Fatalf("transcript has %d consecutive blank lines", maxBlank)
	}
}

func TestInterruptFinishesRunningToolBlock(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.running = true
	canceled := false
	m.cancel = func() { canceled = true }
	m.handleAgentEvent(agent.ToolStart{Call: ai.ToolCall{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"command":"sleep 5"}`)}})

	m.interrupt()

	if !canceled {
		t.Fatal("cancel func was not called")
	}
	var tool *block
	for _, blk := range m.blocks {
		if blk.kind == blockTool {
			tool = blk
		}
	}
	if tool == nil || !tool.toolDone || !tool.toolErr || tool.toolOutput != canceledText {
		t.Fatalf("canceled tool block = %+v", tool)
	}
	if m.toolRunning() {
		t.Fatal("no tool block should remain running after interrupt")
	}
	view := stripANSI(m.historyBuf)
	if strings.Contains(view, "Running") || !strings.Contains(view, canceledText) {
		t.Fatalf("transcript still shows running tool:\n%s", view)
	}
}

func TestCanceledTurnDoneFinishesRunningToolBlock(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.running = true
	m.handleAgentEvent(agent.ToolStart{Call: ai.ToolCall{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"command":"sleep 5"}`)}})

	m.applyTurnDone(turnDoneMsg{err: context.Canceled})

	for _, blk := range m.blocks {
		if blk.kind == blockTool && (!blk.toolDone || !blk.toolErr) {
			t.Fatalf("tool block not finalized: %+v", blk)
		}
	}
	if m.toolRunning() {
		t.Fatal("no tool block should remain running after canceled turn")
	}
}

func TestInterruptNoticeDisplay(t *testing.T) {
	msg := ai.Message{
		Role:    ai.RoleUser,
		Content: []ai.Block{{Type: ai.BlockText, Text: interruptTag + "用户取消了本次回答，请等待用户的下一条指示。</user_interrupt>"}},
	}
	mem := session.NewMemory()
	if err := mem.AppendMessage(msg); err != nil {
		t.Fatal(err)
	}
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(mem)
	m := testModel(t, Config{Agent: ag, Cwd: "/tmp"})

	if strings.Contains(m.historyBuf, interruptTag) {
		t.Fatalf("raw interrupt tag leaked into transcript:\n%s", m.historyBuf)
	}
	if !strings.Contains(m.historyBuf, interruptText) {
		t.Fatalf("transcript is missing the cancel notice:\n%s", m.historyBuf)
	}
	if got := treeMessageText(msg); got != "["+interruptText+"]" {
		t.Fatalf("tree row = %q", got)
	}
	entry := session.Entry{Type: session.EntryMessage, Message: &msg}
	if got := treeCopyText(entry); got != interruptText {
		t.Fatalf("tree copy = %q", got)
	}
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiPattern.ReplaceAllString(s, "")
}
