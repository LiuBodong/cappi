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

	"cappi/internal/ai"
)

const progressInterval = 100 * time.Millisecond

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

	writer := &progressWriter{out: out}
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

	output := writer.String()
	limit := LimitText(output)
	text := limit.Content
	if limit.Truncated {
		path, writeErr := writeTempOutput(output)
		if writeErr == nil {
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

// progressWriter 把输出转发给工具进度回调，同时保留完整输出用于结果。
type progressWriter struct {
	mu       sync.Mutex
	full     bytes.Buffer
	pending  strings.Builder
	last     []string
	lastEmit time.Time
	out      func(Partial)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.full.Write(p)
	w.pending.Write(p)
	data := w.pending.String()
	for {
		index := strings.IndexByte(data, '\n')
		if index < 0 {
			break
		}
		line := strings.TrimSpace(data[:index])
		data = data[index+1:]
		if line != "" {
			w.last = append(w.last, line)
			if len(w.last) > 3 {
				w.last = w.last[len(w.last)-3:]
			}
		}
	}
	w.pending.Reset()
	w.pending.WriteString(data)
	if w.out != nil && len(w.last) > 0 && time.Since(w.lastEmit) >= progressInterval {
		w.lastEmit = time.Now()
		w.out(Partial{Text: strings.Join(w.last, "\n")})
	}
	return len(p), nil
}

func (w *progressWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.full.String()
}

func writeTempOutput(text string) (string, error) {
	f, err := os.CreateTemp("", "cappi-bash-*.log")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		return "", err
	}
	return f.Name(), nil
}
