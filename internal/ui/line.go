package ui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/mcp"
	"github.com/LiuBodong/cappi/internal/session"
)

type ModelChoice struct {
	Selector string
	ID       string
	Name     string
}

type Config struct {
	Version       string
	Model         string
	Cwd           string
	Home          string
	MCP           *mcp.Runtime
	SetMCPEnabled func(string, bool) error
	Models        []ModelChoice
	SwitchModel   func(selector string) (string, error)
	Agent         *agent.Agent
}

type Line struct {
	cfg          Config
	in           io.Reader
	out          io.Writer
	color        bool
	raw          bool
	reader       *bufio.Reader
	rawReader    *bufio.Reader
	interrupts   int
	resumeList   []session.Info
	modelList    []ModelChoice
	thinkingOpen bool
	renderer     *Renderer
}

func Run(ctx context.Context, cfg Config, initial string) error {
	raw := isTerminal(os.Stdin) && isTerminal(os.Stdout)
	line := &Line{cfg: cfg, in: os.Stdin, out: os.Stdout, color: isTerminal(os.Stdout), raw: raw}
	return line.run(ctx, initial)
}

func (l *Line) run(ctx context.Context, initial string) error {
	l.cfg.Agent.SetEmit(l.handleEvent)
	l.renderer = NewRenderer(l.out, l.color)
	fmt.Fprintf(l.out, "cappi %s\nmodel  %s\nthink  %s\nsession %s\ncwd    %s\n\n",
		l.cfg.Version, l.cfg.Model, l.cfg.Agent.ThinkingLevel(), l.cfg.Agent.SessionLabel(), l.cfg.Cwd)

	if initial = strings.TrimSpace(initial); initial != "" {
		fmt.Fprintf(l.out, "> %s\n", initial)
		l.turn(ctx, initial)
	}

	l.reader = bufio.NewReader(l.in)
	for {
		var text string
		var readErr error
		if l.raw {
			text, readErr = l.readRawLine()
		} else {
			fmt.Fprint(l.out, "> ")
			text, readErr = l.reader.ReadString('\n')
		}

		if errors.Is(readErr, errInterrupt) {
			l.interrupts++
			if l.interrupts >= 2 {
				return nil
			}
			fmt.Fprintln(l.out, "press Ctrl+C again to exit")
			continue
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		l.interrupts = 0

		input := strings.TrimSpace(text)
		if len(l.resumeList) > 0 {
			l.handleResumeChoice(input)
			if errors.Is(readErr, io.EOF) {
				fmt.Fprintln(l.out)
				return nil
			}
			continue
		}
		if len(l.modelList) > 0 {
			l.handleModelChoice(input)
			if errors.Is(readErr, io.EOF) {
				fmt.Fprintln(l.out)
				return nil
			}
			continue
		}
		if input != "" {
			switch strings.Fields(input)[0] {
			case "/quit", "/exit":
				return nil
			case "/help":
				fmt.Fprintln(l.out, "commands: /new  /model  /think  /session  /sessions  /resume  /tree  /fork  /compact  /mcp  /help  /quit")
				fmt.Fprintln(l.out)
			case "/new":
				if err := l.cfg.Agent.Reset(); err != nil {
					fmt.Fprintf(l.out, "✗ %v\n", err)
				} else {
					fmt.Fprintln(l.out, "new conversation")
				}
				fmt.Fprintln(l.out)
			case "/mcp":
				fields := strings.Fields(input)
				switch {
				case len(fields) == 1 || (len(fields) == 2 && fields[1] == "list"):
					fmt.Fprintln(l.out, l.cfg.MCP.Status())
					if len(l.cfg.MCP.Servers()) > 0 {
						fmt.Fprintln(l.out, "/mcp enable <server> | /mcp disable <server>")
					}
				case len(fields) == 3 && (fields[1] == "enable" || fields[1] == "disable") && l.cfg.SetMCPEnabled != nil:
					if err := l.cfg.SetMCPEnabled(fields[2], fields[1] == "enable"); err != nil {
						fmt.Fprintln(l.out, err)
					} else {
						fmt.Fprintln(l.out, fields[1]+"d", fields[2])
					}
				default:
					fmt.Fprintln(l.out, "usage: /mcp [list | enable <server> | disable <server>]")
				}
			case "/session":
				l.handleSession()
			case "/sessions":
				l.handleSessions()
			case "/resume":
				l.handleResume(input)
			case "/tree":
				l.handleTree()
			case "/fork":
				l.handleFork(input)
			case "/model":
				l.handleModel(input)
			case "/compact":
				l.handleCompact(ctx, input)
			case "/think":
				l.handleThink(input)
			default:
				l.turn(ctx, input)
			}
		}

		if errors.Is(readErr, io.EOF) {
			fmt.Fprintln(l.out)
			return nil
		}
	}
}

func (l *Line) turn(ctx context.Context, input string) {
	fmt.Fprintln(l.out)
	l.renderer.Reset()

	turnCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	_, err := l.cfg.Agent.Run(turnCtx, input)
	l.closeThinking()
	l.renderer.Flush()
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(l.out, "interrupted")
		} else {
			fmt.Fprintf(l.out, "✗ %v\n", err)
		}
		fmt.Fprintln(l.out)
		return
	}

	fmt.Fprintln(l.out)
}

func (l *Line) handleEvent(event agent.Event) {
	switch e := event.(type) {
	case agent.MessageUpdate:
		switch e.Delta.Kind {
		case ai.DeltaText:
			l.closeThinking()
			l.renderer.Write(e.Delta.Text)
		case ai.DeltaThinking:
			if l.cfg.Agent.ThinkingLevel() == "off" {
				return
			}
			if !l.thinkingOpen {
				l.thinkingOpen = true
				if l.color {
					fmt.Fprint(l.out, "\x1b[2m")
				}
				fmt.Fprint(l.out, "… ")
			}
			fmt.Fprint(l.out, e.Delta.Text)
		}
	case agent.ToolStart:
		l.closeThinking()
		l.renderer.Flush()
		if summary := toolSummary(e.Call); summary != "" {
			fmt.Fprintf(l.out, "● %s  %s\n", e.Call.Name, summary)
		} else {
			fmt.Fprintf(l.out, "● %s\n", e.Call.Name)
		}
	case agent.ToolEnd:
		l.printToolEnd(e)
	case agent.Notice:
		l.closeThinking()
		l.renderer.Flush()
		fmt.Fprintf(l.out, "! %s\n", e.Text)
	}
}

func (l *Line) listSessions() ([]session.Info, error) {
	if l.cfg.Home == "" {
		return nil, nil
	}
	return session.List(l.cfg.Home, l.cfg.Cwd)
}

func (l *Line) printSessionList(infos []session.Info) {
	current := l.cfg.Agent.SessionID()
	for i, info := range infos {
		marker := " "
		if info.ID == current {
			marker = "*"
		}
		fmt.Fprintf(l.out, "%s %2d. %s  %d messages  %s\n",
			marker, i+1, info.ID, info.Messages, info.Modified.Local().Format("2006-01-02 15:04"))
	}
}

func (l *Line) handleTree() {
	entries, leaf := l.cfg.Agent.Tree()
	if len(entries) == 0 {
		fmt.Fprintln(l.out, "empty session")
		fmt.Fprintln(l.out)
		return
	}

	children := map[string][]session.Entry{}
	var roots []session.Entry
	for _, entry := range entries {
		if entry.ParentID == nil {
			roots = append(roots, entry)
		} else {
			children[*entry.ParentID] = append(children[*entry.ParentID], entry)
		}
	}

	var walk func(session.Entry, int)
	walk = func(entry session.Entry, depth int) {
		marker := " "
		if entry.ID == leaf {
			marker = "*"
		}
		fmt.Fprintf(l.out, "%s%s %s  %s\n",
			strings.Repeat("  ", depth), marker, entry.ID, entryLabel(entry))
		for _, child := range children[entry.ID] {
			walk(child, depth+1)
		}
	}
	for _, root := range roots {
		walk(root, 0)
	}
	fmt.Fprintln(l.out)
}

func (l *Line) handleFork(input string) {
	fields := strings.Fields(input)
	if len(fields) < 2 {
		fmt.Fprintln(l.out, "usage: /fork <entry-id>")
		fmt.Fprintln(l.out)
		return
	}
	id := fields[1]
	res, err := l.cfg.Agent.Rewind(context.Background(), agent.RewindRequest{EntryID: id, RestoreFiles: false})
	if err != nil {
		fmt.Fprintf(l.out, "✗ %v\n", err)
		fmt.Fprintln(l.out)
		return
	}
	fmt.Fprintf(l.out, "forked at %s (%d messages)\n", id, len(l.cfg.Agent.Messages()))
	if res.NoticeAdded {
		fmt.Fprintln(l.out, "注意：文件未随对话回退，当前磁盘差异已写入模型上下文。")
	}
	fmt.Fprintln(l.out)
}

func entryLabel(entry session.Entry) string {
	switch entry.Type {
	case session.EntryMessage:
		if entry.Message == nil {
			return "message"
		}
		role := string(entry.Message.Role)
		if text := entry.Message.Text(); text != "" {
			return role + ": " + truncate(firstLine(text), 60)
		}
		if calls := entry.Message.ToolCalls(); len(calls) > 0 {
			return role + ": [tool calls]"
		}
		if len(entry.Message.Images()) > 0 {
			return role + ": [image]"
		}
		return role
	case session.EntryCompaction:
		return "[compaction] " + truncate(firstLine(entry.Summary), 60)
	case session.EntryModelChange:
		return "[model] " + entry.Provider + "/" + entry.Model
	default:
		return string(entry.Type)
	}
}

func (l *Line) handleModel(input string) {
	if len(l.cfg.Models) == 0 {
		fmt.Fprintln(l.out, "no models")
		fmt.Fprintln(l.out)
		return
	}
	fields := strings.Fields(input)
	if len(fields) > 1 {
		l.switchModel(fields[1])
		return
	}
	l.modelList = l.cfg.Models
	l.printModelList()
	fmt.Fprintln(l.out, "select 1-N or provider/model:")
	fmt.Fprintln(l.out)
}

func (l *Line) printModelList() {
	for i, choice := range l.cfg.Models {
		marker := " "
		if choice.ID == l.cfg.Model {
			marker = "*"
		}
		name := choice.Name
		if name == "" {
			name = choice.ID
		}
		fmt.Fprintf(l.out, "%s %2d. %s  %s\n", marker, i+1, choice.Selector, name)
	}
}

func (l *Line) handleModelChoice(input string) {
	choices := l.modelList
	l.modelList = nil
	if input == "" {
		fmt.Fprintln(l.out, "cancelled")
		fmt.Fprintln(l.out)
		return
	}
	if n, err := strconv.Atoi(input); err == nil {
		if n < 1 || n > len(choices) {
			fmt.Fprintln(l.out, "invalid selection")
			fmt.Fprintln(l.out)
			return
		}
		choice := choices[n-1]
		if choice.ID == l.cfg.Model {
			fmt.Fprintln(l.out, "already on this model")
			fmt.Fprintln(l.out)
			return
		}
		l.switchModel(choice.Selector)
		return
	}
	l.switchModel(input)
}

func (l *Line) switchModel(selector string) {
	if l.cfg.SwitchModel == nil {
		fmt.Fprintln(l.out, "model switching unavailable")
		fmt.Fprintln(l.out)
		return
	}
	label, err := l.cfg.SwitchModel(selector)
	if err != nil {
		fmt.Fprintf(l.out, "✗ %v\n", err)
		fmt.Fprintln(l.out)
		return
	}
	l.cfg.Model = label
	fmt.Fprintf(l.out, "model %s\n", label)
	fmt.Fprintf(l.out, "think %s\n", l.cfg.Agent.ThinkingLevel())
	fmt.Fprintln(l.out)
}

func (l *Line) handleSessions() {
	infos, err := l.listSessions()
	if err != nil {
		fmt.Fprintf(l.out, "✗ %v\n", err)
		fmt.Fprintln(l.out)
		return
	}
	if len(infos) == 0 {
		fmt.Fprintln(l.out, "no sessions")
		fmt.Fprintln(l.out)
		return
	}
	l.printSessionList(infos)
	fmt.Fprintln(l.out)
}

func (l *Line) handleResume(input string) {
	infos, err := l.listSessions()
	if err != nil {
		fmt.Fprintf(l.out, "✗ %v\n", err)
		fmt.Fprintln(l.out)
		return
	}
	if len(infos) == 0 {
		fmt.Fprintln(l.out, "no sessions")
		fmt.Fprintln(l.out)
		return
	}

	l.resumeList = infos
	fields := strings.Fields(input)
	if len(fields) > 1 {
		l.handleResumeChoice(fields[1])
		return
	}
	l.printSessionList(infos)
	fmt.Fprintln(l.out, "select 1-N (empty to cancel):")
	fmt.Fprintln(l.out)
}

func (l *Line) handleResumeChoice(input string) {
	infos := l.resumeList
	l.resumeList = nil
	if input == "" {
		fmt.Fprintln(l.out, "cancelled")
		fmt.Fprintln(l.out)
		return
	}

	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(infos) {
		fmt.Fprintln(l.out, "invalid selection")
		fmt.Fprintln(l.out)
		return
	}
	info := infos[n-1]
	if info.ID == l.cfg.Agent.SessionID() {
		fmt.Fprintln(l.out, "already on this session")
		fmt.Fprintln(l.out)
		return
	}

	sess, err := session.Open(info.Path, l.cfg.Cwd)
	if err != nil {
		fmt.Fprintf(l.out, "✗ %v\n", err)
		fmt.Fprintln(l.out)
		return
	}
	l.cfg.Agent.AttachSession(sess)
	fmt.Fprintf(l.out, "resumed %s (%d messages)\n", info.ID, info.Messages)
	fmt.Fprintln(l.out)
}

func (l *Line) handleCompact(ctx context.Context, input string) {
	note := strings.TrimSpace(strings.TrimPrefix(input, "/compact"))
	compactCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	result, err := l.cfg.Agent.Compact(compactCtx, note)
	if err != nil {
		fmt.Fprintf(l.out, "✗ %v\n", err)
		fmt.Fprintln(l.out)
		return
	}
	if !result.Compacted {
		fmt.Fprintln(l.out, "nothing to compact")
		fmt.Fprintln(l.out)
		return
	}
	fmt.Fprintf(l.out, "compacted: %d -> %d tokens\n", result.TokensBefore, result.TokensAfter)
	fmt.Fprintln(l.out)
}

func (l *Line) handleSession() {
	label, path, messages := l.cfg.Agent.SessionInfo()
	fmt.Fprintf(l.out, "session  %s\n", label)
	if path != "" {
		fmt.Fprintf(l.out, "path     %s\n", path)
	}
	fmt.Fprintf(l.out, "messages %d\n", messages)
	usage := l.cfg.Agent.Usage()
	if usage.Input == 0 && usage.Output == 0 && usage.Total == 0 {
		fmt.Fprintln(l.out, "tokens   unavailable")
	} else {
		fmt.Fprintf(l.out, "tokens   input %d  output %d  cache %d  total %d\n",
			usage.Input, usage.Output, usage.CacheRead, usage.Total)
	}
	fmt.Fprintln(l.out)
}

func (l *Line) handleThink(input string) {
	fields := strings.Fields(input)
	if len(fields) == 1 {
		fmt.Fprintf(l.out, "thinking: %s (available: %s)\n",
			l.cfg.Agent.ThinkingLevel(), strings.Join(l.cfg.Agent.AvailableThinkingLevels(), ", "))
		fmt.Fprintln(l.out)
		return
	}

	level := fields[1]
	if err := l.cfg.Agent.SetThinkingLevel(level); err != nil {
		fmt.Fprintf(l.out, "✗ %v\n", err)
		fmt.Fprintln(l.out)
		return
	}
	l.closeThinking()
	fmt.Fprintf(l.out, "thinking: %s\n", level)
	fmt.Fprintln(l.out)
}

func (l *Line) closeThinking() {
	if !l.thinkingOpen {
		return
	}
	if l.color {
		fmt.Fprint(l.out, "\x1b[0m")
	}
	fmt.Fprintln(l.out)
	l.thinkingOpen = false
}

func (l *Line) printToolEnd(event agent.ToolEnd) {
	duration := formatDuration(event.Duration)
	if event.Err != nil || event.Result.IsError {
		message := event.Err
		if message == nil {
			message = errors.New(textOf(event.Result.Content))
		}
		fmt.Fprintf(l.out, "✗ %s  %s\n", event.Call.Name, duration)
		fmt.Fprintf(l.out, "  %s\n", firstLine(message.Error()))
		return
	}
	if detail := toolDetail(event.Result.Details); detail != "" {
		fmt.Fprintf(l.out, "✓ %s  %s  %s\n", event.Call.Name, duration, detail)
		return
	}
	fmt.Fprintf(l.out, "✓ %s  %s\n", event.Call.Name, duration)
}

func toolSummary(call ai.ToolCall) string {
	var args struct {
		Path    string `json:"path"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return ""
	}
	if args.Path != "" {
		return args.Path
	}
	if args.Command != "" {
		return truncate(strings.Join(strings.Fields(args.Command), " "), 72)
	}
	return ""
}

func toolDetail(details map[string]any) string {
	if details == nil {
		return ""
	}
	if image, ok := details["image"].(string); ok {
		return "[image " + image + "]"
	}
	if lines, ok := details["lines"].(int); ok {
		return fmt.Sprintf("%d lines", lines)
	}
	if replacements, ok := details["replacements"].(int); ok {
		return fmt.Sprintf("%d replacements", replacements)
	}
	return ""
}

func textOf(content []ai.Block) string {
	var b strings.Builder
	for _, block := range content {
		if block.Type == ai.BlockText {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func formatDuration(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}
