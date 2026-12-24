package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/checkpoint"
	"github.com/LiuBodong/cappi/internal/compact"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

type Session interface {
	AppendMessage(ai.Message) error
	AppendModelChange(provider, model string) error
	AppendFileCheckpoint(targetID string, details map[string]any) error
	AppendSessionInfo(name string) error
	AppendLabel(targetID, label string) error
	Context() []ai.Message
	Entries() []session.Entry
	PathEntries() []session.Entry
	Fork(entryID string) error
	ResetLeaf()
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
	TriggerRatio     float64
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
	Provider       string
	ID             string
	MaxTokens      int
	ContextWindow  int
	ThinkingLevels map[string]json.RawMessage
}

type Agent struct {
	provider       ai.Provider
	registry       *tools.Registry
	systemMu       sync.RWMutex
	system         string
	maxTokens      int
	maxTurns       int
	history        []ai.Message
	sess           Session
	thinkingLevel  string
	thinkingLevels map[string]json.RawMessage

	compactEnabled   bool
	autoCompact      bool
	contextWindow    int
	reserveTokens    int
	keepRecentTokens int
	compactRatio     float64
	compactNoGain    int
	lastInput        int
	lastRequestLen   int
	contextTokens    int

	retryAttempts int
	retryBase     time.Duration
	retryMax      time.Duration

	queueMu      sync.Mutex
	queue        []queueItem
	queueSeq     uint64
	steeringMode QueueMode
	followUpMode QueueMode

	// runMu 串行化整个回合：取消后的收尾（写中断消息）必须早于下一轮开始。
	runMu sync.Mutex

	// Emit 接收运行事件。工具进度来自并行工具 goroutine，实现必须保证并发安全。
	// 使用 SetEmit 更新；RunMessage 会在开始时快照回调，避免旧运行的事件
	// 被发送到新运行的 UI 通道。
	Emit func(Event)

	emitMu  sync.RWMutex
	runEmit func(Event)

	// usage / lastInput 由底栏在 TUI goroutine 读取，写入发生在 agent goroutine，
	// 因此统一用 statsMu 保护。
	statsMu sync.Mutex
	usage   ai.Usage

	// 工作区文件快照：默认关闭（避免测试等调用方在真实 git 仓库写内部 ref），
	// 由主程序通过 ConfigureWorkspace 开启。
	cwd               string
	checkpointEnabled bool
	ckptStore         *checkpoint.Store
	ckptStoreKey      string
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
	a.runMu.Lock()
	defer a.runMu.Unlock()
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

// ConfigureThinking 把 config 里的等级和模型的思考等级映射装进 agent。
// 等级不可用时退回默认值；没有映射时默认 "on"（显示模型自带的思考）。
// 只有存在非空映射的等级才算可用，避免选择 "off" 后不发字段却显示已关闭。
func (a *Agent) ConfigureThinking(level string, levels map[string]json.RawMessage) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.configureThinkingLocked(level, levels)
}

func (a *Agent) configureThinkingLocked(level string, levels map[string]json.RawMessage) {
	a.thinkingLevels = make(map[string]json.RawMessage, len(levels))
	for name, value := range levels {
		if hasThinkingMapping(value) {
			a.thinkingLevels[name] = value
		}
	}
	if !a.thinkingAvailable(level) {
		level = defaultThinkingLevel(a.thinkingLevels)
	}
	a.thinkingLevel = level
}

// hasThinkingMapping 判断某个等级的映射是否有效：空串、null、空原始值都视为未配置，
// 数字/布尔等其他 JSON 值都算有效映射。
func hasThinkingMapping(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s != ""
	}
	return true
}

func (a *Agent) ThinkingLevel() string {
	return a.thinkingLevel
}

func (a *Agent) AvailableThinkingLevels() []string {
	levels := make([]string, 0, len(a.thinkingLevels)+1)
	if _, ok := a.thinkingLevels["off"]; ok {
		levels = append(levels, "off")
	}
	for _, name := range thinkingOrder {
		if _, ok := a.thinkingLevels[name]; ok {
			levels = append(levels, name)
		}
	}
	// "on" 表示不发送思考参数、沿用服务端默认。既要在无映射时兜底展示，
	// 也要在配置里显式映射了 "on" 时展示（例如 MiMo 的 enabled/disabled 开关）。
	if _, ok := a.thinkingLevels["on"]; ok || len(a.thinkingLevels) == 0 {
		levels = append(levels, "on")
	}
	return levels
}

func (a *Agent) SetThinkingLevel(level string) error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if !a.thinkingAvailable(level) {
		return fmt.Errorf("thinking level %q is not available; choose %s", level, strings.Join(a.AvailableThinkingLevels(), ", "))
	}
	a.thinkingLevel = level
	return nil
}

var thinkingOrder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

func (a *Agent) thinkingAvailable(level string) bool {
	if _, ok := a.thinkingLevels[level]; ok {
		return true
	}
	return len(a.thinkingLevels) == 0 && level == "on"
}

func defaultThinkingLevel(levels map[string]json.RawMessage) string {
	for _, name := range []string{"low", "medium", "high", "xhigh", "minimal", "max"} {
		if _, ok := levels[name]; ok {
			return name
		}
	}
	// 没有常规档位时，显式映射了 "on" 就用它（保持模型默认开启思考），
	// 否则才退到 "off" 或完全无映射时的 "on"。
	if _, ok := levels["on"]; ok {
		return "on"
	}
	if _, ok := levels["off"]; !ok {
		return "on"
	}
	return "off"
}

// thinkingLevelName 返回当前要发给模型的思考等级名；没有对应映射时返回空串，
// 由 provider 决定是否以及如何把这个等级转换成实际请求参数。
func (a *Agent) thinkingLevelName() string {
	if a.thinkingLevel == "" {
		return ""
	}
	if _, ok := a.thinkingLevels[a.thinkingLevel]; !ok {
		return ""
	}
	return a.thinkingLevel
}

func (a *Agent) ConfigureCompaction(cfg Compaction) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.compactEnabled = cfg.Enabled
	a.autoCompact = cfg.Enabled
	a.contextWindow = cfg.ContextWindow
	a.reserveTokens = cfg.ReserveTokens
	a.keepRecentTokens = cfg.KeepRecentTokens
	a.compactRatio = cfg.TriggerRatio
	if a.contextWindow <= 0 {
		a.contextWindow = 128000
	}
	if a.reserveTokens <= 0 {
		a.reserveTokens = 16384
	}
	if a.keepRecentTokens <= 0 {
		a.keepRecentTokens = 20000
	}
	if a.compactRatio <= 0 || a.compactRatio >= 1 {
		a.compactRatio = 0.75
	}
}

func (a *Agent) AttachSession(sess Session) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.clearQueue()
	if a.sess != nil && (sess == nil || a.sess.ID() != sess.ID()) {
		_ = a.sess.Close()
	}
	a.sess = sess
	a.ckptStore = nil
	a.ckptStoreKey = ""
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
	a.refreshContextTokens()
}

// UpdateTools changes live tool sessions, declarations and their prompt together.
// It waits for any in-flight turn to finish before applying the update.
func (a *Agent) UpdateTools(update func() (*tools.Registry, string, error)) error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	registry, system, err := update()
	if err == nil {
		a.registry = registry
		a.SetSystemPrompt(system)
	}
	return err
}

func (a *Agent) SetSystemPrompt(system string) {
	a.systemMu.Lock()
	a.system = system
	a.systemMu.Unlock()
}

func (a *Agent) SystemPrompt() string {
	a.systemMu.RLock()
	defer a.systemMu.RUnlock()
	return a.system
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
	a.runMu.Lock()
	defer a.runMu.Unlock()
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

// PathEntries 返回当前活跃分支（从根到 leaf）的条目。
func (a *Agent) PathEntries() []session.Entry {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.sess == nil {
		return nil
	}
	return a.sess.PathEntries()
}

func (a *Agent) Close() error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.sess != nil {
		return a.sess.Close()
	}
	return nil
}

func (a *Agent) SetModel(provider ai.Provider, model ModelConfig, thinkingLevel string) error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.applyModelLocked(provider, model, thinkingLevel)
	// 换模型不改变历史；保留已有的上下文估算，底栏按新窗口重新算百分比。
	if a.sess != nil {
		return a.sess.AppendModelChange(model.Provider, model.ID)
	}
	return nil
}

// ApplyModel 更新模型参数但不写会话事件，供 /reload 按最新配置刷新当前模型。
func (a *Agent) ApplyModel(provider ai.Provider, model ModelConfig, thinkingLevel string) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.applyModelLocked(provider, model, thinkingLevel)
}

func (a *Agent) applyModelLocked(provider ai.Provider, model ModelConfig, thinkingLevel string) {
	a.provider = provider
	a.maxTokens = model.MaxTokens
	a.contextWindow = model.ContextWindow
	a.configureThinkingLocked(thinkingLevel, model.ThinkingLevels)
	a.setLastInput(0)
	a.lastRequestLen = 0
}

// ConfigureTurns 更新单回合最大模型调用次数。
func (a *Agent) ConfigureTurns(maxTurns int) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if maxTurns <= 0 {
		maxTurns = 100
	}
	a.maxTurns = maxTurns
}

func (a *Agent) Fork(entryID string) error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.forkLocked(entryID)
}

func (a *Agent) forkLocked(entryID string) error {
	if a.sess == nil {
		return fmt.Errorf("no session")
	}
	if err := a.sess.Fork(entryID); err != nil {
		return err
	}
	a.history = a.sess.Context()
	a.setLastInput(0)
	a.lastRequestLen = 0
	a.refreshContextTokens()
	return nil
}

// ResetLeaf 把 leaf 移到所有条目之前，下一条消息将成为新的根。
func (a *Agent) ResetLeaf() {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.resetLeafLocked()
}

func (a *Agent) resetLeafLocked() {
	if a.sess == nil {
		return
	}
	a.sess.ResetLeaf()
	a.history = a.sess.Context()
	a.setLastInput(0)
	a.lastRequestLen = 0
	a.refreshContextTokens()
}

// ForkBefore 把 leaf 移到目标条目的父节点；目标为根时移到所有条目之前。
// 用于把用户消息放回输入框：原用户消息不再留在活跃路径里。
func (a *Agent) ForkBefore(entryID string) error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.forkBeforeLocked(entryID)
}

func (a *Agent) forkBeforeLocked(entryID string) error {
	if a.sess == nil {
		return fmt.Errorf("no session")
	}
	for _, entry := range a.sess.Entries() {
		if entry.ID != entryID {
			continue
		}
		if entry.ParentID == nil || *entry.ParentID == "" {
			a.resetLeafLocked()
			return nil
		}
		return a.forkLocked(*entry.ParentID)
	}
	return fmt.Errorf("entry %q not found", entryID)
}

// ForkSummary 把即将离开的分支压缩成 branch_summary 条目，再切到目标条目。
func (a *Agent) ForkSummary(ctx context.Context, entryID, note string) (string, error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.sess == nil {
		return "", fmt.Errorf("no session")
	}
	tail := session.BranchEntriesAfter(a.sess.Entries(), a.sess.LeafID(), entryID)
	summary, err := a.summarizeBranch(ctx, tail, note)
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
	a.refreshContextTokens()
	return summary, nil
}

// ForkBeforeSummary 与 ForkSummary 类似，但把 leaf 移到目标条目的父节点。
// 用于从树里回退到一条用户消息：摘要挂在目标之前，原文随后放回输入框。
func (a *Agent) ForkBeforeSummary(ctx context.Context, entryID, note string) (string, error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.sess == nil {
		return "", fmt.Errorf("no session")
	}
	entries := a.sess.Entries()
	forkPoint := ""
	found := false
	for _, entry := range entries {
		if entry.ID != entryID {
			continue
		}
		found = true
		if entry.ParentID != nil {
			forkPoint = *entry.ParentID
		}
		break
	}
	if !found {
		return "", fmt.Errorf("entry %q not found", entryID)
	}
	tail := session.BranchEntriesAfter(entries, a.sess.LeafID(), forkPoint)
	summary, err := a.summarizeBranch(ctx, tail, note)
	if err != nil {
		return "", err
	}
	if err := a.forkBeforeLocked(entryID); err != nil {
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
	a.refreshContextTokens()
	return summary, nil
}

// summarizeBranch 只对离开的尾部调用模型；没有可总结的内容时直接返回空摘要。
func (a *Agent) summarizeBranch(ctx context.Context, entries []session.Entry, note string) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	return compact.SummarizeEntries(ctx, a.provider, entries, note)
}

// AppendLabel 给指定条目打标签；空标签表示清除。标签是普通树节点，不进入模型上下文。
func (a *Agent) AppendLabel(targetID, label string) error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.sess == nil {
		return fmt.Errorf("no session")
	}
	return a.sess.AppendLabel(targetID, label)
}

func (a *Agent) Tree() ([]session.Entry, string) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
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

// ContextTokens 返回当前上下文大小的估算值。压缩、换模型、回退后没有真实
// 请求用量时按消息内容重算，底栏不会掉回 0%。
func (a *Agent) ContextTokens() int {
	a.statsMu.Lock()
	defer a.statsMu.Unlock()
	return a.contextTokens
}

// refreshContextTokens 在历史变化后重算上下文大小；由 agent goroutine 或
// 空闲时的会话操作调用。
func (a *Agent) refreshContextTokens() {
	a.statsMu.Lock()
	last := a.lastInput
	reqLen := a.lastRequestLen
	a.statsMu.Unlock()
	tokens := compact.EstimateContext(a.history, last, reqLen)
	a.statsMu.Lock()
	a.contextTokens = tokens
	a.statsMu.Unlock()
}

func (a *Agent) SessionInfo() (label, path string, messages int) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.sess == nil {
		return "none", "", 0
	}
	return a.SessionLabel(), a.sess.Path(), a.sess.MessageCount()
}

func (a *Agent) Reset() error {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.clearQueue()
	a.history = nil
	a.setLastInput(0)
	a.lastRequestLen = 0
	a.compactNoGain = 0
	a.autoCompact = a.compactEnabled
	a.refreshContextTokens()
	if a.sess != nil {
		if err := a.sess.New(); err != nil {
			return err
		}
	}
	a.refreshUsage()
	return nil
}

func (a *Agent) Compact(ctx context.Context, note string) (CompactResult, error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.compactLocked(ctx, note)
}

func (a *Agent) compactLocked(ctx context.Context, note string) (CompactResult, error) {
	if a.sess == nil {
		return CompactResult{}, fmt.Errorf("no session")
	}
	result, err := compact.Compact(ctx, a.provider, a.sess, compact.Options{
		ContextWindow:    a.contextWindow,
		ReserveTokens:    a.reserveTokens,
		KeepRecentTokens: a.keepRecentTokens,
		TriggerRatio:     a.compactRatio,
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
		a.refreshContextTokens()
	}
	return CompactResult{
		Compacted:    result.Compacted,
		TokensBefore: result.TokensBefore,
		TokensAfter:  result.TokensAfter,
	}, nil
}

func (a *Agent) Messages() []ai.Message {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return append([]ai.Message(nil), a.history...)
}

// SetEmit 并发安全地设置事件回调。
func (a *Agent) SetEmit(fn func(Event)) {
	a.emitMu.Lock()
	a.Emit = fn
	a.emitMu.Unlock()
}

func (a *Agent) beginRunEmit() {
	a.emitMu.Lock()
	a.runEmit = a.Emit
	a.emitMu.Unlock()
}

func (a *Agent) endRunEmit() {
	a.emitMu.Lock()
	a.runEmit = nil
	a.emitMu.Unlock()
}

func (a *Agent) emit(event Event) {
	a.emitMu.RLock()
	fn := a.runEmit
	if fn == nil {
		fn = a.Emit
	}
	a.emitMu.RUnlock()
	if fn != nil {
		fn(event)
	}
}

func (a *Agent) Run(ctx context.Context, prompt string) (ai.Message, error) {
	return a.RunMessage(ctx, ai.UserMessage(prompt))
}

// interruptNotice 是取消后写进会话的消息。用标签包住，界面重放时显示成
// 一条「用户取消」提示，而不是把它当成用户真的输入了一段文本。
const interruptNotice = "<user_interrupt>用户取消了本次回答，请等待用户的下一条指示。</user_interrupt>"

// RunMessage 接受带图片等附加块的完整用户消息。
func (a *Agent) RunMessage(ctx context.Context, user ai.Message) (final ai.Message, err error) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.beginRunEmit()
	defer a.endRunEmit()
	a.emit(AgentStart{})
	defer func() {
		if ctx.Err() != nil {
			// D1：中断后保留 steering 便于重试，丢弃 follow-up 避免自动续跑。
			a.ClearFollowUps()
			a.recordInterrupt()
		}
		a.emit(AgentEnd{Messages: a.history, Err: err})
	}()

	beforeCommit, beforeErr := a.captureBeforeUser(ctx)
	a.history = append(a.history, user)
	if err := a.persist(user); err != nil {
		return ai.Message{}, err
	}
	if a.sess != nil {
		a.recordUserCheckpoint(a.sess.LeafID(), beforeCommit, beforeErr)
	}
	a.refreshContextTokens()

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
			System:        a.SystemPrompt(),
			Messages:      a.history,
			Tools:         a.registry.Declarations(),
			MaxTokens:     a.maxTokens,
			ThinkingLevel: a.thinkingLevelName(),
		}
		a.emit(MessageStart{Message: ai.Message{Role: ai.RoleAssistant}})
		a.lastRequestLen = len(a.history)
		reply, chatErr := a.chat(ctx, req)
		if chatErr != nil && !compacted && ai.IsContextOverflow(chatErr) && a.sess != nil {
			a.emit(Notice{Text: "context overflow: compacting and retrying"})
			if result, err := a.compactLocked(ctx, "context overflow"); err == nil && result.Compacted {
				compacted = true
				continue
			}
		}
		if chatErr != nil {
			// 请求失败或被取消时上下文并没有变化，保留上一次的输入 token；
			// 清零会让底栏在 Esc 之后掉回 0%，上下文条也失去原来的颜色。
			return ai.Message{}, chatErr
		}
		a.setLastInput(reply.Usage.Input)

		a.history = append(a.history, reply)
		if err := a.persist(reply); err != nil {
			return ai.Message{}, err
		}
		a.refreshContextTokens()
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
		a.recordToolsCheckpoint(ctx)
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

// ErrBusy 表示 agent 正在运行回合，不能并发修改历史。
var ErrBusy = errors.New("agent is running")

// AppendUserBash 把用户在输入框执行的 ! 命令记为一次 bash 工具调用，
// 下一轮请求模型时就能看到命令和输出。
func (a *Agent) AppendUserBash(command, output string, isError bool) error {
	if !a.runMu.TryLock() {
		return ErrBusy
	}
	defer a.runMu.Unlock()
	args, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	call := ai.ToolCall{ID: "user-bash-" + uuid.NewString(), Name: "bash", Arguments: args}
	callMsg := ai.Message{
		Role:       ai.RoleAssistant,
		Content:    []ai.Block{{Type: ai.BlockToolCall, ToolCall: &call}},
		StopReason: ai.StopToolCalls,
		Timestamp:  now,
	}
	resultMsg := ai.Message{
		Role:       ai.RoleTool,
		ToolCallID: call.ID,
		ToolName:   "bash",
		Content:    []ai.Block{{Type: ai.BlockText, Text: output}},
		IsError:    isError,
		Timestamp:  now,
	}
	beforeCommit, beforeErr := a.captureBeforeUser(context.Background())
	if err := a.persist(callMsg); err != nil {
		return err
	}
	if a.sess != nil {
		a.recordUserCheckpoint(a.sess.LeafID(), beforeCommit, beforeErr)
	}
	if err := a.persist(resultMsg); err != nil {
		return err
	}
	a.history = append(a.history, callMsg, resultMsg)
	a.recordToolsCheckpoint(context.Background())
	a.refreshContextTokens()
	return nil
}

// recordInterrupt 把取消动作作为一条用户消息留在会话里，下一轮模型就能看到
// 上一轮是被打断的，而不是自己说完了一半。
func (a *Agent) recordInterrupt() {
	msg := ai.Message{
		Role:      ai.RoleUser,
		Content:   []ai.Block{{Type: ai.BlockText, Text: interruptNotice}},
		Timestamp: time.Now().UnixMilli(),
	}
	a.history = append(a.history, msg)
	if err := a.persist(msg); err != nil {
		a.emit(Notice{Text: "failed to record interrupt: " + err.Error()})
	}
	a.refreshContextTokens()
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
		TriggerRatio:     a.compactRatio,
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
		a.refreshContextTokens()
		a.compactNoGain = 0
		a.emit(Notice{Text: fmt.Sprintf("compacted context: %d -> %d tokens", result.TokensBefore, result.TokensAfter)})
		if threshold := compact.TriggerThreshold(a.contextWindow, a.reserveTokens, a.compactRatio); result.TokensAfter > threshold {
			a.emit(Notice{Text: "context still exceeds the compaction threshold; consider /new or a larger context model"})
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
	a.refreshContextTokens()
	return messages, nil
}

func (a *Agent) persist(msg ai.Message) error {
	if a.sess == nil {
		return nil
	}
	return a.sess.AppendMessage(msg)
}
