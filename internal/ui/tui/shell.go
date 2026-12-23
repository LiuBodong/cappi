package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

type shellHistoryRecord struct {
	command string
	output  string
	isError bool
}

type shellState struct {
	seq        int
	cancels    map[int]context.CancelFunc
	chans      map[int]chan tea.Msg
	pending    []shellHistoryRecord
	completion shellCompletion
}

type shellProgressMsg struct {
	seq   int
	block *block
	text  string
}

type shellDoneMsg struct {
	seq      int
	block    *block
	command  string
	record   bool
	result   tools.Result
	err      error
	duration time.Duration
}

// shellInputPrefix 解析输入开头的 ! / !! 前缀，返回命令正文起点和是否记入对话历史。
func shellInputPrefix(value string) (bodyStart int, record bool, ok bool) {
	start := len(value) - len(strings.TrimLeft(value, " \t"))
	rest := value[start:]
	switch {
	case strings.HasPrefix(rest, "!!"):
		return start + 2, false, true
	case strings.HasPrefix(rest, "!"):
		return start + 1, true, true
	}
	return 0, false, false
}

func parseShellInput(input string) (command string, record bool, ok bool) {
	start, record, ok := shellInputPrefix(input)
	if !ok {
		return "", false, false
	}
	return strings.TrimSpace(input[start:]), record, true
}

func (m *Model) trySubmitShell() (tea.Cmd, bool) {
	command, record, ok := parseShellInput(m.editor.Value())
	if !ok {
		return nil, false
	}
	if command == "" {
		return nil, true
	}
	if m.status == "summarizing branch" || m.status == "compacting" {
		m.addWarn("后台任务还在运行，请稍候")
		return nil, true
	}
	rawInput := strings.TrimSpace(m.editor.Value())
	m.editor.Reset()
	m.paletteIndex = 0
	m.shell.completion = shellCompletion{}
	cmd := m.startShell(rawInput, command, record)
	m.layout()
	return cmd, true
}

func (m *Model) startShell(rawInput, command string, record bool) tea.Cmd {
	if command == "" {
		return nil
	}
	if record {
		m.history = append(m.history, rawInput)
		if len(m.history) > 100 {
			m.history = m.history[len(m.history)-100:]
		}
		m.historyIndex = -1
	}
	m.shell.seq++
	seq := m.shell.seq
	if m.shell.cancels == nil {
		m.shell.cancels = map[int]context.CancelFunc{}
	}
	if m.shell.chans == nil {
		m.shell.chans = map[int]chan tea.Msg{}
	}
	startedShell := len(m.shell.cancels) > 0

	rawArgs, _ := json.Marshal(map[string]string{"command": command})
	id := fmt.Sprintf("shell-%d", seq)
	blk := &block{
		kind:      blockTool,
		toolID:    id,
		toolName:  "bash",
		toolArgs:  truncate(strings.Join(strings.Fields(command), " "), 72),
		toolRaw:   rawArgs,
		toolStart: time.Now(),
	}
	m.addFinal(blk)

	ctx, cancel := context.WithCancel(context.Background())
	m.shell.cancels[seq] = cancel
	ch := make(chan tea.Msg, 32)
	m.shell.chans[seq] = ch

	cwd := m.cfg.Cwd
	go func() {
		start := time.Now()
		call := ai.ToolCall{ID: id, Name: "bash", Arguments: rawArgs}
		result, err := tools.NewBash(cwd).Run(ctx, call, func(partial tools.Partial) {
			select {
			case ch <- shellProgressMsg{seq: seq, block: blk, text: partial.Text}:
			default:
			}
		})
		ch <- shellDoneMsg{
			seq:      seq,
			block:    blk,
			command:  command,
			record:   record,
			result:   result,
			err:      err,
			duration: time.Since(start),
		}
	}()

	cmds := []tea.Cmd{m.waitShell(seq)}
	if !m.running && !startedShell {
		cmds = append(cmds, animTick(m.runSeq))
	}
	return tea.Batch(cmds...)
}

func (m *Model) waitShell(seq int) tea.Cmd {
	ch := m.shell.chans[seq]
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func (m *Model) handleShellDone(msg shellDoneMsg) {
	if cancel, ok := m.shell.cancels[msg.seq]; ok {
		cancel()
		delete(m.shell.cancels, msg.seq)
	}
	delete(m.shell.chans, msg.seq)

	canceled := errors.Is(msg.err, context.Canceled)
	output := resultText(msg.result)
	isError := msg.err != nil || msg.result.IsError
	if msg.err != nil {
		if canceled {
			output = canceledText
		} else if output == "" {
			output = msg.err.Error()
		} else {
			output += "\n" + msg.err.Error()
		}
	}
	if blk := msg.block; blk != nil {
		blk.toolDone = true
		blk.toolDur = msg.duration
		blk.toolDetail = toolDetailText("bash", msg.result.Details)
		blk.toolErr = isError
		blk.toolOutput = output
		blk.toolProgress = ""
	}
	m.rebuildHistory()
	if msg.record && !canceled {
		m.recordShellHistory(msg.command, output, isError)
	}
}

func (m *Model) recordShellHistory(command, output string, isError bool) {
	if m.cfg.Agent == nil {
		return
	}
	err := m.cfg.Agent.AppendUserBash(command, output, isError)
	if err == nil {
		return
	}
	if errors.Is(err, agent.ErrBusy) {
		m.shell.pending = append(m.shell.pending, shellHistoryRecord{command: command, output: output, isError: isError})
		return
	}
	m.addError("shell history: " + err.Error())
}

func (m *Model) flushShellHistory() {
	if len(m.shell.pending) == 0 || m.running || m.cfg.Agent == nil {
		return
	}
	for len(m.shell.pending) > 0 {
		rec := m.shell.pending[0]
		err := m.cfg.Agent.AppendUserBash(rec.command, rec.output, rec.isError)
		if errors.Is(err, agent.ErrBusy) {
			return
		}
		if err != nil {
			m.addError("shell history: " + err.Error())
		}
		m.shell.pending = m.shell.pending[1:]
	}
}

func (m *Model) hasRunningShell() bool {
	return len(m.shell.cancels) > 0
}

func (m *Model) cancelShell() {
	for _, cancel := range m.shell.cancels {
		cancel()
	}
}
