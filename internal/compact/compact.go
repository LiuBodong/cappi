package compact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
)

type Options struct {
	ContextWindow    int
	ReserveTokens    int
	KeepRecentTokens int
	TriggerRatio     float64
	UsageInput       int
	UsageMessages    int
	Note             string
}

type Result struct {
	Compacted    bool
	NoGain       bool
	TokensBefore int
	TokensAfter  int
	Summary      string
}

type Session interface {
	PathEntries() []session.Entry
	AppendCompaction(summary, firstKeptEntryID string, tokensBefore int, details map[string]any) error
	Context() []ai.Message
}

func Maybe(ctx context.Context, provider ai.Provider, sess Session, opts Options) (Result, error) {
	if opts.ContextWindow <= 0 {
		return Result{}, nil
	}
	tokens := estimateContext(sess.Context(), opts.UsageInput, opts.UsageMessages)
	if tokens <= TriggerThreshold(opts.ContextWindow, opts.ReserveTokens, opts.TriggerRatio) {
		return Result{TokensBefore: tokens}, nil
	}
	return Compact(ctx, provider, sess, opts)
}

// TriggerThreshold 返回自动压缩的触发阈值：上下文窗口的 TriggerRatio 比例
// 与「窗口 - ReserveTokens」两者取小，先到为准。
func TriggerThreshold(contextWindow, reserveTokens int, ratio float64) int {
	if contextWindow <= 0 {
		return 0
	}
	threshold := contextWindow - reserveTokens
	if ratio > 0 && ratio < 1 {
		if limit := int(float64(contextWindow) * ratio); limit < threshold {
			threshold = limit
		}
	}
	if threshold < 0 {
		threshold = 0
	}
	return threshold
}

func Compact(ctx context.Context, provider ai.Provider, sess Session, opts Options) (Result, error) {
	entries, previousSummary := contextEntries(sess.PathEntries())
	tokensBefore := estimateContext(sess.Context(), opts.UsageInput, opts.UsageMessages)
	cut := findCut(entries, opts.KeepRecentTokens)
	if cut <= 0 || cut >= len(entries) {
		return Result{TokensBefore: tokensBefore}, nil
	}

	before := messagesOf(entries[:cut])
	kept := entries[cut:]
	summary, err := summarize(ctx, provider, previousSummary, before, opts.Note)
	if err != nil {
		return Result{}, err
	}
	tokensAfter := estimateText(summaryText(summary)) + estimateEntries(kept)
	if tokensAfter >= tokensBefore {
		return Result{NoGain: true, TokensBefore: tokensBefore, TokensAfter: tokensAfter}, nil
	}

	readFiles, modifiedFiles := collectFiles(before)
	details := map[string]any{}
	if len(readFiles) > 0 {
		details["readFiles"] = readFiles
	}
	if len(modifiedFiles) > 0 {
		details["modifiedFiles"] = modifiedFiles
	}
	if err := sess.AppendCompaction(summary, entries[cut].ID, tokensBefore, details); err != nil {
		return Result{}, err
	}
	return Result{
		Compacted:    true,
		TokensBefore: tokensBefore,
		TokensAfter:  tokensAfter,
		Summary:      summary,
	}, nil
}

func contextEntries(entries []session.Entry) ([]session.Entry, string) {
	last := -1
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Type == session.EntryCompaction {
			last = i
			break
		}
	}
	start := 0
	previous := ""
	if last >= 0 {
		previous = entries[last].Summary
		start = last + 1
		for i := 0; i < last; i++ {
			if entries[i].ID == entries[last].FirstKeptEntryID {
				start = i
				break
			}
		}
	}
	var kept []session.Entry
	for _, entry := range entries[start:] {
		if entry.Type == session.EntryMessage && entry.Message != nil {
			kept = append(kept, entry)
		}
	}
	return kept, previous
}

func findCut(entries []session.Entry, keepRecent int) int {
	if len(entries) == 0 {
		return -1
	}
	if keepRecent < 0 {
		keepRecent = 0
	}
	acc := 0
	cut := len(entries)
	for i := len(entries) - 1; i >= 0; i-- {
		acc += estimateMessage(*entries[i].Message)
		if acc >= keepRecent {
			cut = i
			break
		}
	}
	if cut >= len(entries) {
		return -1
	}
	for cut > 0 {
		role := entries[cut].Message.Role
		if role == ai.RoleUser || role == ai.RoleAssistant {
			break
		}
		cut--
	}
	if cut <= 0 {
		return -1
	}
	return cut
}

func messagesOf(entries []session.Entry) []ai.Message {
	msgs := make([]ai.Message, 0, len(entries))
	for _, entry := range entries {
		if entry.Type == session.EntryMessage && entry.Message != nil {
			msgs = append(msgs, *entry.Message)
		}
	}
	return msgs
}

func summarize(ctx context.Context, provider ai.Provider, previous string, msgs []ai.Message, note string) (string, error) {
	var b strings.Builder
	if previous != "" {
		fmt.Fprintf(&b, "[Previous summary]:\n%s\n\n", previous)
	}
	b.WriteString(serialize(msgs))
	b.WriteString("\n\n")
	b.WriteString(summaryTemplate)
	if note != "" {
		b.WriteString("\n\nAdditional focus: ")
		b.WriteString(note)
	}

	msg, err := provider.Chat(ctx, ai.Request{
		System:    summarySystem,
		Messages:  []ai.Message{ai.UserMessage(b.String())},
		MaxTokens: 4096,
	}, nil)
	if err != nil {
		return "", err
	}
	if msg.StopReason == ai.StopLength {
		return "", errors.New("summary was truncated by the token limit")
	}
	summary := strings.TrimSpace(msg.Text())
	if summary == "" {
		return "", errors.New("summary is empty")
	}
	return summary, nil
}

// SummarizeEntries 用相同的摘要提示词压缩一组条目，供分支摘要复用。
func SummarizeEntries(ctx context.Context, provider ai.Provider, entries []session.Entry, note string) (string, error) {
	return summarize(ctx, provider, "", messagesOf(entries), note)
}

func serialize(msgs []ai.Message) string {
	var b strings.Builder
	for _, msg := range msgs {
		switch msg.Role {
		case ai.RoleUser:
			fmt.Fprintf(&b, "[User]: %s\n", msg.Text())
		case ai.RoleAssistant:
			if text := msg.Text(); text != "" {
				fmt.Fprintf(&b, "[Assistant]: %s\n", text)
			}
			if calls := msg.ToolCalls(); len(calls) > 0 {
				parts := make([]string, 0, len(calls))
				for _, call := range calls {
					parts = append(parts, fmt.Sprintf("%s(%s)", call.Name, string(call.Arguments)))
				}
				fmt.Fprintf(&b, "[Assistant tool calls]: %s\n", strings.Join(parts, "; "))
			}
		case ai.RoleTool:
			text := truncateRunes(msg.Text(), 2000)
			for _, image := range msg.Images() {
				text += " [image: " + image.MIMEType + "]"
			}
			fmt.Fprintf(&b, "[Tool result]: %s\n", text)
		}
	}
	return b.String()
}

func collectFiles(msgs []ai.Message) ([]string, []string) {
	readSet := map[string]bool{}
	modifiedSet := map[string]bool{}
	for _, msg := range msgs {
		for _, call := range msg.ToolCalls() {
			var args struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(call.Arguments, &args) != nil || args.Path == "" {
				continue
			}
			switch call.Name {
			case "read":
				readSet[args.Path] = true
			case "write", "edit":
				modifiedSet[args.Path] = true
			}
		}
	}
	return sortedKeys(readSet), sortedKeys(modifiedSet)
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// EstimateContext 估算一组消息的 token 数；传入上一次请求的真实用量时，
// 用它校准前 usageMessages 条消息，剩下的再按内容估算。
func EstimateContext(msgs []ai.Message, usageInput, usageMessages int) int {
	return estimateContext(msgs, usageInput, usageMessages)
}

func estimateContext(msgs []ai.Message, usageInput, usageMessages int) int {
	if usageInput > 0 && usageMessages > 0 && usageMessages <= len(msgs) {
		return usageInput + estimateMessages(msgs[usageMessages:])
	}
	return estimateMessages(msgs)
}

func estimateMessages(msgs []ai.Message) int {
	total := 0
	for _, msg := range msgs {
		total += estimateMessage(msg)
	}
	return total
}

func estimateEntries(entries []session.Entry) int {
	total := 0
	for _, entry := range entries {
		if entry.Type == session.EntryMessage && entry.Message != nil {
			total += estimateMessage(*entry.Message)
		}
	}
	return total
}

func estimateMessage(msg ai.Message) int {
	total := 0
	for _, block := range msg.Content {
		switch block.Type {
		case ai.BlockText:
			total += estimateText(block.Text)
		case ai.BlockToolCall:
			if block.ToolCall != nil {
				total += estimateText(block.ToolCall.Name) + estimateText(string(block.ToolCall.Arguments))
			}
		case ai.BlockImage:
			total += 1200
		}
	}
	return total
}

func estimateText(s string) int {
	if s == "" {
		return 0
	}
	ascii := 0
	other := 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	return (ascii+3)/4 + other
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

func summaryText(summary string) string {
	return "<conversation_summary>\n" + summary + "\n</conversation_summary>"
}

const summarySystem = "You summarize a coding session so another assistant can continue the work.\nBe concrete. Preserve decisions, file paths, commands, and open problems.\nDo not invent facts. Do not continue the conversation."

const summaryTemplate = `Write the summary in this exact markdown structure:

## Goal
[what the user wants]

## Constraints & Preferences
- [requirements]

## Progress
### Done
- [x] [done]

### In Progress
- [ ] [in progress]

### Blocked
- [blockers]

## Key Decisions
- **[decision]**: [reason]

## Next Steps
1. [next]

## Critical Context
- [data needed to continue]

<read-files>
path/to/file
</read-files>

<modified-files>
path/to/changed
</modified-files>`
