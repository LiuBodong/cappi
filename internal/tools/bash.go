package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
)

const (
	progressInterval = 100 * time.Millisecond
	// maxProgressLineBytes 限制进度预览里单行保留的长度，避免超长行无限累积。
	maxProgressLineBytes = 512
	// maxPreviewBytes 是结果预览需要保留的原始输出上限（末尾换行会被去掉）。
	maxPreviewBytes = MaxBytes + 1
)

var bashSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "command": {"type": "string", "description": "Shell command to execute"},
    "timeout": {"type": "number", "description": "Timeout in seconds (optional)"}
  },
  "required": ["command"]
}`)

type Bash struct {
	cwd string
}

func NewBash(cwd string) *Bash {
	return &Bash{cwd: cwd}
}

func (t *Bash) Name() string { return "bash" }

func (t *Bash) Description() string {
	return "Execute a bash command and return its combined stdout/stderr. Prefer rg (ripgrep) over grep and fd/fdfind over find when searching or listing files. Use for running tests and other shell work."
}

func (t *Bash) Schema() json.RawMessage { return bashSchema }

func (t *Bash) Snippet() string { return "Execute bash commands (rg, fd, etc.)" }

func (t *Bash) Guidelines() []string {
	return []string{
		"Prefer rg (ripgrep) over grep and fd/fdfind over find when searching or listing files.",
		"Use bash for shell work such as running tests and other commands.",
	}
}

func (t *Bash) Sequential() bool { return false }

type bashArgs struct {
	Command string  `json:"command"`
	Timeout float64 `json:"timeout"`
}

func (t *Bash) Run(ctx context.Context, call ai.ToolCall, out func(Partial)) (Result, error) {
	var args bashArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return ErrorResult("bash: invalid arguments: %v", err), nil
	}
	if args.Command == "" {
		return ErrorResult("bash: command is required"), nil
	}

	runCtx := ctx
	cancel := func() {}
	if args.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(args.Timeout*float64(time.Second)))
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, "/bin/bash", "-lc", args.Command)
	cmd.Dir = t.cwd
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second

	writer := newProgressWriter(out)
	defer writer.discard()
	cmd.Stdout = writer
	cmd.Stderr = writer
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		switch {
		case errors.Is(runCtx.Err(), context.DeadlineExceeded):
			return ErrorResult("bash: command timed out after %s", time.Duration(args.Timeout*float64(time.Second))), nil
		case ctx.Err() != nil:
			return Result{}, ctx.Err()
		default:
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				return ErrorResult("bash: %v", err), nil
			}
		}
	}

	limit, path := writer.finalize()
	text := limit.Content
	if limit.Truncated {
		if path != "" {
			text += fmt.Sprintf("\n\n[Output truncated (%s). Full output: %s]", limit.By, path)
		} else {
			text += "\n\n[Output truncated.]"
		}
	}
	if exitCode != 0 {
		if text != "" {
			if !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			text += "\n"
		}
		text += fmt.Sprintf("Command exited with code %d", exitCode)
	}

	details := map[string]any{
		"exitCode": exitCode,
		"lines":    limit.OutputLines,
		"noOutput": strings.TrimSpace(limit.Content) == "",
	}
	if limit.Truncated {
		details["truncated"] = limit.By
	}
	return Result{
		Content: []ai.Block{{Type: ai.BlockText, Text: text}},
		IsError: exitCode != 0,
		Details: details,
	}, nil
}

// progressWriter 把输出转发给工具进度回调，同时流式保留结果预览；
// 输出超过阈值后会边写边转存到临时文件，内存占用不随输出总量增长。
type progressWriter struct {
	mu sync.Mutex

	// 预览统计：只保留开头 maxPreviewBytes 字节和行数信息，等价于 LimitText。
	head        []byte
	totalBytes  int64
	newlines    int
	lastByte    byte
	maxLinesEnd int64
	spilled     bool
	temp        *os.File
	tempPath    string
	tempErr     error

	pending          []byte
	pendingTruncated bool
	last             []string
	lastEmit         time.Time
	out              func(Partial)
}

func newProgressWriter(out func(Partial)) *progressWriter {
	return &progressWriter{
		out:     out,
		pending: make([]byte, 0, maxProgressLineBytes),
	}
}

func (w *progressWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	w.updateStats(p)
	w.updateProgress(p)
	if w.out != nil && len(w.last) > 0 && time.Since(w.lastEmit) >= progressInterval {
		w.lastEmit = time.Now()
		w.out(Partial{Text: strings.Join(w.last, "\n")})
	}
	if !w.spilled && w.definitelyTruncated() {
		w.startSpill(p)
	} else if w.spilled {
		w.writeSpill(p)
	}
	w.appendHead(p)
	return len(p), nil
}

func (w *progressWriter) updateStats(p []byte) {
	base := w.totalBytes
	for offset := 0; offset < len(p); {
		index := bytes.IndexByte(p[offset:], '\n')
		if index < 0 {
			break
		}
		w.newlines++
		if w.newlines == MaxLines {
			w.maxLinesEnd = base + int64(offset+index)
		}
		offset += index + 1
	}
	w.totalBytes += int64(len(p))
	w.lastByte = p[len(p)-1]
}

// definitelyTruncated 判断继续输出下去是否必然会被 LimitText 截断。
func (w *progressWriter) definitelyTruncated() bool {
	if w.newlines > MaxLines || (w.newlines == MaxLines && w.totalBytes > w.maxLinesEnd+1) {
		return true
	}
	contentLen := w.totalBytes
	if w.lastByte == '\n' && contentLen > 0 {
		contentLen--
	}
	return contentLen > MaxBytes
}

func (w *progressWriter) startSpill(p []byte) {
	w.spilled = true
	f, err := os.CreateTemp("", "cappi-bash-*.log")
	if err != nil {
		w.tempErr = err
		return
	}
	w.temp = f
	w.tempPath = f.Name()
	w.writeSpill(w.head)
	w.writeSpill(p)
}

func (w *progressWriter) writeSpill(p []byte) {
	if len(p) == 0 || w.tempErr != nil || w.temp == nil {
		return
	}
	if _, err := w.temp.Write(p); err != nil {
		w.tempErr = err
		_ = w.temp.Close()
		w.temp = nil
		if w.tempPath != "" {
			_ = os.Remove(w.tempPath)
			w.tempPath = ""
		}
	}
}

func (w *progressWriter) appendHead(p []byte) {
	if len(w.head) >= maxPreviewBytes {
		return
	}
	remain := maxPreviewBytes - len(w.head)
	if len(p) > remain {
		p = p[:remain]
	}
	w.head = append(w.head, p...)
}

func (w *progressWriter) updateProgress(p []byte) {
	for len(p) > 0 {
		index := bytes.IndexByte(p, '\n')
		segment := p
		hasNewline := index >= 0
		if hasNewline {
			segment = p[:index]
			p = p[index+1:]
		} else {
			p = nil
		}
		w.appendPending(segment)
		if !hasNewline {
			break
		}
		line := strings.TrimSpace(string(w.pending))
		if line != "" {
			w.last = append(w.last, line)
			if len(w.last) > 3 {
				w.last = w.last[len(w.last)-3:]
			}
		}
		w.pending = w.pending[:0]
		w.pendingTruncated = false
	}
}

func (w *progressWriter) appendPending(segment []byte) {
	if len(segment) == 0 || w.pendingTruncated {
		return
	}
	remain := maxProgressLineBytes - len(w.pending)
	if remain <= 0 {
		w.pendingTruncated = true
		return
	}
	if len(segment) > remain {
		w.pending = append(w.pending, segment[:remain]...)
		w.pendingTruncated = true
		return
	}
	w.pending = append(w.pending, segment...)
}

// limitLocked 用流式统计还原 LimitText 的结果，避免保留完整输出。
func (w *progressWriter) limitLocked() Limit {
	if w.totalBytes == 0 {
		return Limit{}
	}
	lines := w.newlines
	if w.lastByte != '\n' {
		lines++
	}
	by := ""
	contentLen := w.totalBytes
	if lines > MaxLines {
		by = "lines"
		contentLen = w.maxLinesEnd
	} else if w.lastByte == '\n' {
		contentLen--
	}
	if contentLen < 0 {
		contentLen = 0
	}
	var content string
	outputLines := 0
	if contentLen > MaxBytes {
		by = "bytes"
		content = truncateBytes(string(w.head), MaxBytes)
		outputLines = len(splitLines(content))
	} else {
		content = string(w.head[:int(contentLen)])
		outputLines = lines
		if outputLines > MaxLines {
			outputLines = MaxLines
		}
	}
	return Limit{Content: content, OutputLines: outputLines, Truncated: by != "", By: by}
}

// finalize 关闭转存文件并返回结果预览；只有确实截断时才把临时文件路径交给调用方。
func (w *progressWriter) finalize() (Limit, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.temp != nil {
		if err := w.temp.Close(); err != nil && w.tempErr == nil {
			w.tempErr = err
		}
		w.temp = nil
	}
	limit := w.limitLocked()
	if !limit.Truncated || w.tempErr != nil || w.tempPath == "" {
		if w.tempPath != "" {
			_ = os.Remove(w.tempPath)
			w.tempPath = ""
		}
		return limit, ""
	}
	path := w.tempPath
	w.tempPath = ""
	return limit, path
}

func (w *progressWriter) discard() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.temp != nil {
		_ = w.temp.Close()
		w.temp = nil
	}
	if w.tempPath != "" {
		_ = os.Remove(w.tempPath)
		w.tempPath = ""
	}
}
