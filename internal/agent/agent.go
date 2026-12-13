package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"cappi/internal/ai"
	"cappi/internal/compact"
	"cappi/internal/session"
	"cappi/internal/tools"
)

type Session interface {
	AppendMessage(ai.Message) error
	AppendModelChange(provider, model string) error
	AppendSessionInfo(name string) error
	Context() []ai.Message
	Entries() []session.Entry
	PathEntries() []session.Entry
	Fork(entryID string) error
	LeafID() string
	AppendCompaction(summary, firstKeptEntryID string, tokensBefore int, details map[string]any) error
	AppendBranchSummary(summary string, details map[string]any) error
	ID() string
	Label() string
	Name() string
	Path() string
	MessageCount() int
	New() error
	Close() error
}

type Compaction struct {
	Enabled          bool
	ContextWindow    int
	ReserveTokens    int
	KeepRecentTokens int
}

type CompactResult struct {
	Compacted    bool
	TokensBefore int
	TokensAfter  int
}

type Retry struct {
	Attempts int
	Base     time.Duration
	Max      time.Duration
}

type ModelConfig struct {
	Provider         string
	ID               string
	MaxTokens        int
	ContextWindow    int
	ThinkingLevelMap map[string]*string
}

type Agent struct {
	provider       ai.Provider
	registry       *tools.Registry
	system         string
	maxTokens      int
	maxTurns       int
	history        []ai.Message
	sess           Session
	thinkingLevel  string
	thinkingLevels map[string]string

	compactEnabled   bool
	autoCompact      bool
	contextWindow    int
	reserveTokens    int
	keepRecentTokens int
	compactNoGain    int
	lastInput        int
	lastRequestLen   int

	retryAttempts int
	retryBase     time.Duration
	retryMax      time.Duration

	queueMu      sync.Mutex
	queue        []queueItem
	queueSeq     uint64
	steeringMode QueueMode
	followUpMode QueueMode

	// Emit 接收运行事件。工具进度来自并行工具 goroutine，实现必须保证并发安全。
	Emit func(Event)

	// usage / lastInput 由底栏在 TUI goroutine 读取，写入发生在 agent goroutine，
	// 因此统一用 statsMu 保护。
	statsMu sync.Mutex
	usage   ai.Usage
}

func New(provider ai.Provider, registry *tools.Registry, system string, maxTokens, maxTurns int) *Agent {
	if maxTurns <= 0 {
		maxTurns = 100
	}
	return &Agent{
		provider:      provider,
		registry:      registry,
		system:        system,
		maxTokens:     maxTokens,
		maxTurns:      maxTurns,
		thinkingLevel: "off",
		retryAttempts: 3,
		retryBase:     2 * time.Second,
		retryMax:      60 * time.Second,
		steeringMode:  QueueModeAll,
		followUpMode:  QueueModeAll,
	}
}

func (a *Agent) ConfigureRetry(cfg Retry) {
	a.retryAttempts = cfg.Attempts
	a.retryBase = cfg.Base
	a.retryMax = cfg.Max
	if a.retryAttempts <= 0 {
		a.retryAttempts = 3
	}
	if a.retryBase <= 0 {
		a.retryBase = 2 * time.Second
	}
	if a.retryMax <= 0 {
		a.retryMax = 60 * time.Second
	}
}

// ConfigureThinking 把 config 里的等级和模型的 thinkingLevelMap 装进 agent。
// 等级不可用时退回默认值；没有 map 时默认 "on"（显示模型自带的思考）。
func (a *Agent) ConfigureThinking(level string, levelMap map[string]*string) {
	a.thinkingLevels = make(map[string]string, len(levelMap))
	for name, value := range levelMap {
		if value != nil {
			a.thinkingLevels[name] = *value
		}
	}
	if !a.thinkingAvailable(level) {
		level = defaultThinkingLevel(a.thinkingLevels)
	}
	a.thinkingLevel = level
}

func (a *Agent) ThinkingLevel() string {
	return a.thinkingLevel
}

func (a *Agent) AvailableThinkingLevels() []string {
	levels := []string{"off"}
	for _, name := range thinkingOrder {
		if _, ok := a.thinkingLevels[name]; ok {
			levels = append(levels, name)
		}
	}
	if len(a.thinkingLevels) == 0 {
		levels = append(levels, "on")
	}
	return levels
}

func (a *Agent) SetThinkingLevel(level string) error {
	if !a.thinkingAvailable(level) {
		return fmt.Errorf("thinking level %q is not available; choose %s", level, strings.Join(a.AvailableThinkingLevels(), ", "))
	}
	a.thinkingLevel = level
	return nil
}

var thinkingOrder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

func (a *Agent) thinkingAvailable(level string) bool {
	if level == "off" {
		return true
	}
	if _, ok := a.thinkingLevels[level]; ok {
		return true
	}
	return len(a.thinkingLevels) == 0 && level == "on"
}

func defaultThinkingLevel(levels map[string]string) string {
	for _, name := range []string{"low", "medium", "high", "xhigh", "minimal", "max"} {
		if _, ok := levels[name]; ok {
			return name
		}
	}
	if len(levels) == 0 {
		return "on"
	}
	return "off"
}

func (a *Agent) reasoningEffort() string {
	if a.thinkingLevel == "" {
		return ""
	}
	return a.thinkingLevels[a.thinkingLevel]
}

func (a *Agent) ConfigureCompaction(cfg Compaction) {
	a.compactEnabled = cfg.Enabled
	a.autoCompact = cfg.Enabled
	a.contextWindow = cfg.ContextWindow
	a.reserveTokens = cfg.ReserveTokens
	a.keepRecentTokens = cfg.KeepRecentTokens
	if a.contextWindow <= 0 {
		a.contextWindow = 128000
	}
	if a.reserveTokens <= 0 {
		a.reserveTokens = 16384
	}
	if a.keepRecentTokens <= 0 {
		a.keepRecentTokens = 20000
	}
}

func (a *Agent) AttachSession(sess Session) {
	a.clearQueue()
	if a.sess != nil && (sess == nil || a.sess.ID() != sess.ID()) {
		_ = a.sess.Close()
	}
	a.sess = sess
	if sess != nil {
		a.history = sess.Context()
	} else {
		a.history = nil
	}
	a.refreshUsage()
	a.setLastInput(0)
	a.lastRequestLen = 0
	for i := len(a.history) - 1; i >= 0; i-- {
		msg := a.history[i]
		if msg.Role == ai.RoleAssistant && msg.Usage.Input > 0 {
			a.setLastInput(msg.Usage.Input)
			a.lastRequestLen = i
			break
		}
	}
	a.compactNoGain = 0
	a.autoCompact = a.compactEnabled
}

func (a *Agent) SetSystemPrompt(system string) {
	a.system = system
}

func (a *Agent) SessionLabel() string {
	if a.sess == nil {
		return "none"
	}
	if name := a.sess.Name(); name != "" {
		return name
	}
	return a.sess.Label()
}

func (a *Agent) SetSessionName(name string) error {
	if a.sess == nil {
		return errors.New("no session")
	}
	return a.sess.AppendSessionInfo(name)
}

func (a *Agent) SessionName() string {
	if a.sess == nil {
		return ""
	}
	return a.sess.Name()
}

func (a *Agent) SessionID() string {
	if a.sess == nil {
		return "none"
	}
	return a.sess.ID()
}

func (a *Agent) SessionPath() string {
	if a.sess == nil {
		return ""
	}
	return a.sess.Path()
}

func (a *Agent) Close() error {
	if a.sess != nil {
		return a.sess.Close()
	}
	return nil
}

func (a *Agent) SetModel(provider ai.Provider, model ModelConfig, thinkingLevel string) error {
	a.provider = provider
	a.maxTokens = model.MaxTokens
	a.contextWindow = model.ContextWindow
	a.ConfigureThinking(thinkingLevel, model.ThinkingLevelMap)
	a.setLastInput(0)
	a.lastRequestLen = 0
	if a.sess != nil {
		return a.sess.AppendModelChange(model.Provider, model.ID)
	}
	return nil
}

func (a *Agent) Fork(entryID string) error {
	if a.sess == nil {
		return fmt.Errorf("no session")
	}
	if err := a.sess.Fork(entryID); err != nil {
		return err
	}
	a.history = a.sess.Context()
	a.setLastInput(0)
	a.lastRequestLen = 0
	return nil
}

// ForkSummary 把即将离开的分支压缩成 branch_summary 条目，再切到目标条目。
func (a *Agent) ForkSummary(ctx context.Context, entryID, note string) (string, error) {
	if a.sess == nil {
		return "", fmt.Errorf("no session")
	}
	current := a.sess.PathEntries()
	summary, err := compact.SummarizeEntries(ctx, a.provider, current, note)
	if err != nil {
		return "", err
	}
	if err := a.sess.Fork(entryID); err != nil {
		return "", err
	}
	if summary != "" {
		if err := a.sess.AppendBranchSummary(summary, map[string]any{"forkedFrom": entryID}); err != nil {
			return "", err
		}
	}
	a.history = a.sess.Context()
	a.setLastInput(0)
	a.lastRequestLen = 0
	return summary, nil
}

func (a *Agent) Tree() ([]session.Entry, string) {
	if a.sess == nil {
		return nil, ""
	}
	return a.sess.Entries(), a.sess.LeafID()
}

// Usage 返回本会话累计用量。计数在消息落盘时增量维护，
// 底栏每帧读取也不会有额外开销。
func (a *Agent) Usage() ai.Usage {
	a.statsMu.Lock()
	defer a.statsMu.Unlock()
	return a.usage
}

func (a *Agent) setLastInput(n int) {
	a.statsMu.Lock()
	a.lastInput = n
	a.statsMu.Unlock()
}

func (a *Agent) addUsage(msg ai.Message) {
	if a.sess == nil || msg.Role != ai.RoleAssistant {
		return
	}
	a.statsMu.Lock()
	defer a.statsMu.Unlock()
	a.usage.Input += msg.Usage.Input
	a.usage.Output += msg.Usage.Output
	a.usage.CacheRead += msg.Usage.CacheRead
	a.usage.Total += msg.Usage.Total
}

func (a *Agent) refreshUsage() {
	var total ai.Usage
	if a.sess != nil {
		for _, entry := range a.sess.Entries() {
			if entry.Type != session.EntryMessage || entry.Message == nil || entry.Message.Role != ai.RoleAssistant {
				continue
			}
			total.Input += entry.Message.Usage.Input
			total.Output += entry.Message.Usage.Output
			total.CacheRead += entry.Message.Usage.CacheRead
			total.Total += entry.Message.Usage.Total
		}
	}
	a.statsMu.Lock()
	a.usage = total
	a.statsMu.Unlock()
}

// LastInputTokens 返回最近一次请求的输入 token 数（当前上下文大小）。
func (a *Agent) LastInputTokens() int {
	a.statsMu.Lock()
	defer a.statsMu.Unlock()
	return a.lastInput
}

func (a *Agent) SessionInfo() (label, path string, messages int) {
	if a.sess == nil {
		return "none", "", 0
	}
	return a.SessionLabel(), a.sess.Path(), a.sess.MessageCount()
}

func (a *Agent) Reset() error {
	a.clearQueue()
	a.history = nil
	a.setLastInput(0)
	a.lastRequestLen = 0
	a.compactNoGain = 0
	a.autoCompact = a.compactEnabled
	if a.sess != nil {
		if err := a.sess.New(); err != nil {
			return err
		}
	}
	a.refreshUsage()
	return nil
}

func (a *Agent) Compact(ctx context.Context, note string) (CompactResult, error) {
	if a.sess == nil {
		return CompactResult{}, fmt.Errorf("no session")
	}
	result, err := compact.Compact(ctx, a.provider, a.sess, compact.Options{
		ContextWindow:    a.contextWindow,
		ReserveTokens:    a.reserveTokens,
		KeepRecentTokens: a.keepRecentTokens,
		UsageInput:       a.lastInput,
		UsageMessages:    a.lastRequestLen,
		Note:             note,
	})
	if err != nil {
		return CompactResult{}, err
	}
	if result.Compacted {
		a.history = a.sess.Context()
		a.setLastInput(0)
		a.lastRequestLen = 0
	}
	return CompactResult{
		Compacted:    result.Compacted,
		TokensBefore: result.TokensBefore,
		TokensAfter:  result.TokensAfter,
	}, nil
}

func (a *Agent) Messages() []ai.Message {
	return append([]ai.Message(nil), a.history...)
}

func (a *Agent) emit(event Event) {
	if a.Emit != nil {
		a.Emit(event)
	}
}

func (a *Agent) Run(ctx context.Context, prompt string) (ai.Message, error) {
	return a.RunMessage(ctx, ai.UserMessage(prompt))
}

// RunMessage 接受带图片等附加块的完整用户消息。
func (a *Agent) RunMessage(ctx context.Context, user ai.Message) (final ai.Message, err error) {
	a.emit(AgentStart{})
	defer func() {
		if ctx.Err() != nil {
			// D1：中断后保留 steering 便于重试，丢弃 follow-up 避免自动续跑。
			a.ClearFollowUps()
		}
		a.emit(AgentEnd{Messages: a.history, Err: err})
	}()

	a.history = append(a.history, user)
	if err := a.persist(user); err != nil {
		return ai.Message{}, err
	}

	if a.registry != nil {
		a.registry.OnProgress = func(callID string, partial tools.Partial) {
			a.emit(ToolProgress{CallID: callID, Text: partial.Text})
		}
	}

	compacted := false
	for turn := 0; turn < a.maxTurns; turn++ {
		if err := a.injectSteering(); err != nil {
			return ai.Message{}, err
		}
		if err := a.maybeCompact(ctx); err != nil {
			a.emit(Notice{Text: "compaction failed: " + err.Error()})
		}
		a.emit(TurnStart{})

		req := ai.Request{
			System:          a.system,
			Messages:        a.history,
			Tools:           a.registry.Declarations(),
			MaxTokens:       a.maxTokens,
			ReasoningEffort: a.reasoningEffort(),
		}
		a.emit(MessageStart{Message: ai.Message{Role: ai.RoleAssistant}})
		a.lastRequestLen = len(a.history)
		reply, chatErr := a.chat(ctx, req)
		if chatErr != nil && !compacted && ai.IsContextOverflow(chatErr) && a.sess != nil {
			a.emit(Notice{Text: "context overflow: compacting and retrying"})
			if result, err := a.Compact(ctx, "context overflow"); err == nil && result.Compacted {
				compacted = true
				continue
			}
		}
		if chatErr != nil {
			a.setLastInput(0)
			a.lastRequestLen = 0
			return ai.Message{}, chatErr
		}
		a.setLastInput(reply.Usage.Input)

		a.history = append(a.history, reply)
		if err := a.persist(reply); err != nil {
			return ai.Message{}, err
		}
		a.addUsage(reply)
		a.emit(MessageEnd{Message: reply})

		calls := reply.ToolCalls()
		if len(calls) == 0 {
			if reply.StopReason == ai.StopLength {
				a.emit(Notice{Text: "output was truncated by the token limit"})
			}
			a.emit(TurnEnd{Message: reply})
			more, err := a.injectFollowUps()
			if err != nil {
				return ai.Message{}, err
			}
			if more {
				compacted = false
				continue
			}
			return reply, nil
		}

		if reply.StopReason == ai.StopLength {
			results := a.registry.RejectTruncated(calls)
			messages, err := a.appendResults(results)
			if err != nil {
				return ai.Message{}, err
			}
			for _, result := range results {
				a.emit(ToolEnd{Call: result.Call, Result: result.Result, Err: result.Err})
			}
			a.emit(TurnEnd{Message: reply, ToolResults: messages})
			continue
		}

		for _, call := range calls {
			a.emit(ToolStart{Call: call})
		}
		results := a.registry.RunBatch(ctx, calls)
		messages, err := a.appendResults(results)
		if err != nil {
			return ai.Message{}, err
		}
		for _, result := range results {
			a.emit(ToolEnd{
				Call:     result.Call,
				Result:   result.Result,
				Err:      result.Err,
				Duration: result.Duration,
			})
		}
		a.emit(TurnEnd{Message: reply, ToolResults: messages})

		if ctx.Err() != nil {
			return ai.Message{}, ctx.Err()
		}
	}

	return ai.Message{}, fmt.Errorf("reached max turns (%d)", a.maxTurns)
}

func (a *Agent) chat(ctx context.Context, req ai.Request) (ai.Message, error) {
	attempts := a.retryAttempts
	if attempts <= 0 {
		attempts = 3
	}
	for attempt := 1; ; attempt++ {
		emitted := false
		msg, err := a.provider.Chat(ctx, req, func(delta ai.Delta) {
			emitted = true
			a.emit(MessageUpdate{Delta: delta})
		})
		if err == nil {
			return msg, nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ai.Message{}, err
		}
		if emitted || !ai.Retryable(err) || attempt >= attempts {
			return ai.Message{}, err
		}
		wait := ai.RetryAfter(err)
		if wait <= 0 {
			wait = a.retryBase * time.Duration(1<<uint(attempt-1))
		}
		if wait > a.retryMax {
			wait = a.retryMax
		}
		a.emit(Notice{Text: fmt.Sprintf("retry %d/%d in %s: %v", attempt, attempts, wait.Round(time.Millisecond), err)})
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ai.Message{}, ctx.Err()
		}
	}
}

func (a *Agent) maybeCompact(ctx context.Context) error {
	if !a.compactEnabled || !a.autoCompact || a.sess == nil {
		return nil
	}
	result, err := compact.Maybe(ctx, a.provider, a.sess, compact.Options{
		ContextWindow:    a.contextWindow,
		ReserveTokens:    a.reserveTokens,
		KeepRecentTokens: a.keepRecentTokens,
		UsageInput:       a.lastInput,
		UsageMessages:    a.lastRequestLen,
	})
	if err != nil {
		return err
	}
	if result.Compacted {
		a.history = a.sess.Context()
		a.setLastInput(0)
		a.lastRequestLen = 0
		a.compactNoGain = 0
		a.emit(Notice{Text: fmt.Sprintf("compacted context: %d -> %d tokens", result.TokensBefore, result.TokensAfter)})
		if result.TokensAfter > a.contextWindow-a.reserveTokens {
			a.emit(Notice{Text: "context still exceeds the window after compaction; consider /new or a larger context model"})
		}
		return nil
	}
	if result.NoGain {
		a.compactNoGain++
		if a.compactNoGain >= 2 {
			a.autoCompact = false
			a.emit(Notice{Text: "automatic compaction disabled: summary did not reduce context"})
		}
	}
	return nil
}

func (a *Agent) appendResults(results []tools.CallResult) ([]ai.Message, error) {
	messages := make([]ai.Message, 0, len(results))
	for _, result := range results {
		a.history = append(a.history, result.Message)
		if err := a.persist(result.Message); err != nil {
			return nil, err
		}
		messages = append(messages, result.Message)
	}
	return messages, nil
}

func (a *Agent) persist(msg ai.Message) error {
	if a.sess == nil {
		return nil
	}
	return a.sess.AppendMessage(msg)
}
