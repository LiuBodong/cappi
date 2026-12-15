package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"cappi/internal/agent"
	"cappi/internal/ai"
	"cappi/internal/config"
	"cappi/internal/mcp"
	"cappi/internal/prompt"
	"cappi/internal/tools"
)

// doubleEscapeWindow 是“空输入时双击 Esc 打开对话树”的判定窗口。
const doubleEscapeWindow = 500 * time.Millisecond

const quitConfirmWindow = time.Second

type ModelChoice struct {
	Selector string
	ID       string
	Name     string
}

// ModelInfo 是切换模型后需要同步到 TUI 的元数据。
type ModelInfo struct {
	Label          string
	Provider       string
	Cost           config.ModelCost
	ContextWindow  int
	SupportsImages bool
}

// ReloadResult 是 /reload 从磁盘重新加载的全部状态。
type ReloadResult struct {
	Skills        []prompt.Skill
	Agents        []prompt.ProjectInstructions
	Models        []ModelChoice
	Model         *ModelInfo
	UI            config.TUIConfig
	Keymap        *Keymap
	BranchSummary config.BranchSummary
	MCP           *mcp.Runtime
	Warnings      []string
}

type Config struct {
	Version            string
	Model              string
	Provider           string
	Cwd                string
	Home               string
	UserHome           string
	ContextWindow      int
	SupportsImages     bool
	Cost               config.ModelCost
	UI                 config.TUIConfig
	BranchSummary      config.BranchSummary
	Models             []ModelChoice
	SwitchModel        func(selector string) (ModelInfo, error)
	SetDefaultModel    func(selector string) error
	SetDefaultThinking func(level string) error
	Agent              *agent.Agent
	Skills             []prompt.Skill
	Agents             []prompt.ProjectInstructions
	Diagnostics        []string
	MCP                *mcp.Runtime
	SetMCPEnabled      func(string, bool) error
	Reload             func() ReloadResult
	OnSettingsChange   func(config.TUIConfig)
}

type Model struct {
	cfg    Config
	theme  Theme
	ui     config.TUIConfig
	glyphs IconGlyphs
	keymap *Keymap

	width, height int

	viewport pager
	editor   textarea.Model
	spinner  spinner.Model

	blocks        []*block
	current       *block
	historyBuf    string
	historyLines  []string
	visualHistory []string
	visualWidth   int
	ranges        []blockRange

	paletteIndex int
	picker       *picker
	tree         *treePanel
	settings     *settingsPanel
	prompt       *promptState
	search       searchState
	selection    selectionState
	editorSel    editorSelectionState
	lastClickAt  time.Time
	lastClickX   int
	lastClickY   int
	expanded     bool
	hideThinking bool
	queue        agent.QueueState

	running          bool
	cancel           context.CancelFunc
	events           chan tea.Msg
	runSeq           int
	lastStreamAt     time.Time
	lastStreamRender time.Time
	status           string

	lastAssistant  string
	pendingInitial string

	history          []string
	historyIndex     int
	shell            shellState
	sessionSort      string
	sessionNamedOnly bool
	pendingImages    []ai.Image
	toasts           []toast
	lastEscape       time.Time
	quitConfirmUntil time.Time

	project     projectState
	lastGitSync time.Time

	phase      string
	runStart   time.Time
	firstTurn  time.Time
	turnStart  time.Time
	genTotal   time.Duration
	firstDelta time.Time
	lastDelta  time.Time
	stalls     int
	stallDur   time.Duration
	samples    []deltaSample
	usageStart ai.Usage
	runDur     time.Duration
}

type deltaSample struct {
	at     time.Time
	tokens float64
}

type agentEventMsg struct {
	event agent.Event
	run   int
}

// agentEventsMsg 把一次订阅期间积压的事件打包，避免每个 delta 都占一次消息循环。
type agentEventsMsg struct {
	msgs []tea.Msg
}

type turnDoneMsg struct {
	err error
	run int
}

// animTickMsg 驱动运行中块的闪烁标记和 Running 计时。
type animTickMsg struct{ run int }

func animTick(run int) tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg {
		return animTickMsg{run: run}
	})
}

type projectStateMsg struct{ state projectState }

type rowAttempt struct {
	left  string
	right string
}

func Run(ctx context.Context, cfg Config, initial string) error {
	if cfg.Agent == nil {
		return errors.New("tui: agent is required")
	}
	m := newModel(cfg)
	m.pendingInitial = strings.TrimSpace(initial)
	program := tea.NewProgram(m,
		tea.WithContext(ctx),
		tea.WithInput(os.Stdin),
		tea.WithOutput(os.Stdout),
	)
	_, err := program.Run()
	return err
}

func newModel(cfg Config) *Model {
	if cfg.UI.CursorStyle == "" {
		cfg.UI = config.DefaultTUIConfig()
	}
	keymap, keymapWarnings := LoadKeymap(cfg.Home)
	cfg.Diagnostics = append(cfg.Diagnostics, keymapWarnings...)

	m := &Model{cfg: cfg, ui: cfg.UI, keymap: keymap}
	m.glyphs = resolveGlyphs(cfg.UI.Icons.Mode)
	m.hideThinking = cfg.UI.HideThinking
	m.theme = themeFor(true)
	m.historyIndex = -1
	m.sessionSort = "modified"

	m.viewport = newPager()

	editor := textarea.New()
	editor.ShowLineNumbers = false
	editor.DynamicHeight = true
	editor.MinHeight = 1
	editor.MaxHeight = 8
	// 用终端真实光标，settings 里的 block/bar/underline 才有意义；
	// 位置在 View 里按编辑器面板的偏移换算。
	editor.SetVirtualCursor(false)
	editor.Focus()
	editor.KeyMap.InsertNewline.SetKeys("ctrl+j")
	m.editor = editor
	m.applyEditorTheme()

	m.spinner = spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(m.theme.Accent))

	m.addStartupInfo()
	if len(cfg.Agent.Messages()) > 0 {
		m.reseed()
	}
	return m
}

func (m *Model) applyEditorTheme() {
	// 提示符保持纯文本，颜色交给 Prompt 样式；textarea 用不带 ANSI 的文本计算提示符宽度。
	m.editor.Prompt = "› "
	styles := textarea.DefaultStyles(m.theme.Dark)
	// 默认样式会给光标行铺一层整行背景（深色 0 / 浅色 255），
	// 在终端里看起来就是一个黑灰色输入框，这里清掉并改用主题前景色。
	styles.Focused.CursorLine = lipgloss.NewStyle()
	styles.Blurred.CursorLine = lipgloss.NewStyle()
	styles.Focused.Text = m.theme.Text
	styles.Focused.Prompt = m.theme.Accent
	styles.Blurred.Prompt = m.theme.Accent
	styles.Focused.Selection = lipgloss.NewStyle().Reverse(true)
	styles.Blurred.Selection = lipgloss.NewStyle().Reverse(true)
	styles.Focused.Placeholder = m.theme.Dim
	styles.Focused.EndOfBuffer = lipgloss.NewStyle()
	styles.Blurred.Text = m.theme.Muted
	styles.Blurred.EndOfBuffer = lipgloss.NewStyle()
	styles.Cursor.Color = lipgloss.Color("#d8d9e0")
	if !m.theme.Dark {
		styles.Cursor.Color = lipgloss.Color("#2b2d33")
	}
	styles.Cursor.Shape = cursorShape(m.ui.CursorStyle)
	m.editor.SetStyles(styles)
	m.editor.SetWidth(m.contentWidth())
}

func cursorShape(style string) tea.CursorShape {
	switch style {
	case "bar":
		return tea.CursorBar
	case "underline":
		return tea.CursorUnderline
	default:
		return tea.CursorBlock
	}
}

func (m *Model) contentWidth() int {
	width := m.width
	if width <= 0 {
		width = 80
	}
	if width-4 < 8 {
		return 8
	}
	return width - 4
}

func (m *Model) addStartupInfo() {
	m.addFinal(&block{kind: blockWelcome})
	for _, warning := range m.cfg.Diagnostics {
		m.addFinal(&block{kind: blockNotice, text: warning})
	}
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		textarea.Blink,
		m.spinner.Tick,
		toastTick(),
		func() tea.Msg { return tea.RequestBackgroundColor() },
		m.refreshProject(true),
	)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.layout()
		if m.pendingInitial != "" {
			initial := m.pendingInitial
			m.pendingInitial = ""
			return m, m.submit(initial, "")
		}
		return m, nil

	case tea.BackgroundColorMsg:
		m.theme = themeFor(msg.IsDark())
		m.applyEditorTheme()
		m.spinner.Style = m.theme.Accent
		m.layout()
		m.rebuildHistory()
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.PasteMsg:
		m.quitConfirmUntil = time.Time{}
		// 继续交给下方的 editor.Update 处理粘贴。

	case tea.MouseWheelMsg:
		m.quitConfirmUntil = time.Time{}
		if m.settings != nil {
			return m, nil
		}
		if m.selection.active && !m.selection.dragging {
			m.selection = selectionState{}
			m.refreshViewport()
		}
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd

	case tea.MouseClickMsg:
		m.quitConfirmUntil = time.Time{}
		return m, m.handleMouseClick(msg)

	case tea.MouseMotionMsg:
		return m, m.handleMouseMotion(msg)

	case tea.MouseReleaseMsg:
		return m, m.handleMouseRelease(msg)

	case externalEditorMsg:
		m.handleExternalEditor(msg)
		return m, nil

	case clipboardImageMsg:
		m.handleClipboardImage(msg)
		return m, nil

	case agentEventMsg:
		// 上一次运行迟到的收尾事件不能作用到当前运行上。
		if msg.run != m.runSeq {
			return m, nil
		}
		extra := m.handleAgentEvent(msg.event)
		if extra != nil {
			return m, tea.Batch(m.waitEvent(), extra)
		}
		return m, m.waitEvent()

	case agentEventsMsg:
		return m, m.applyRunMsgs(msg.msgs)

	case projectStateMsg:
		m.project = msg.state
		return m, nil

	case turnDoneMsg:
		// 迟到的 turnDone 不能清掉新一轮的 running/cancel，否则 Esc 会失效。
		if msg.run != m.runSeq {
			return m, nil
		}
		m.applyTurnDone(msg)
		return m, m.refreshProject(true)

	case forkSummaryDoneMsg:
		m.status = ""
		if msg.err != nil {
			m.addError("fork: " + msg.err.Error())
			return m, nil
		}
		m.blocks = nil
		m.current = nil
		m.historyBuf = ""
		m.lastAssistant = ""
		m.reseed()
		if msg.before {
			m.editor.SetValue(msg.editor)
			m.addSuccess("已回退到该消息之前，可直接编辑并重新发送")
		} else {
			m.addSuccess(fmt.Sprintf("forked at %s (branch summary written)", msg.entry))
		}
		return m, nil

	case compactDoneMsg:
		m.status = ""
		if msg.err != nil {
			m.addError("compact: " + msg.err.Error())
			return m, nil
		}
		if !msg.result.Compacted {
			m.addWarn("nothing to compact")
			return m, nil
		}
		m.addSuccess(fmt.Sprintf("compacted: %d -> %d tokens", msg.result.TokensBefore, msg.result.TokensAfter))
		return m, nil

	case toastTickMsg:
		m.pruneToasts()
		return m, toastTick()

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.running {
			// 思考停顿（没有新 token）时也要让行首的旋转指示继续转。
			if m.current != nil && m.current.kind == blockThinking && !m.current.final {
				m.refreshCurrentIfChanged()
			}
			return m, cmd
		}
		return m, nil

	case animTickMsg:
		if msg.run != m.runSeq {
			return m, nil
		}
		if !m.running && !m.hasRunningShell() {
			return m, nil
		}
		if m.toolRunning() {
			m.rebuildHistory()
		} else {
			m.refreshViewport()
		}
		return m, animTick(msg.run)

	case shellProgressMsg:
		if msg.block != nil && !msg.block.toolDone {
			msg.block.toolProgress = msg.text
			m.rebuildHistory()
		}
		return m, m.waitShell(msg.seq)

	case shellDoneMsg:
		m.handleShellDone(msg)
		return m, m.refreshProject(true)
	}

	var cmd tea.Cmd
	m.editor, cmd = m.editor.Update(msg)
	return m, cmd
}

// trackEscape 记录一次 Esc。canDouble 表示当前没有需要取消的内容；
// 返回 true 表示在窗口内命中第二次 Esc。
func (m *Model) trackEscape(now time.Time, canDouble bool) bool {
	if !canDouble {
		m.lastEscape = time.Time{}
		return false
	}
	if !m.lastEscape.IsZero() && now.Sub(m.lastEscape) < doubleEscapeWindow {
		m.lastEscape = time.Time{}
		return true
	}
	m.lastEscape = now
	return false
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		if msg.IsRepeat {
			return m, nil
		}
		now := time.Now()
		if now.Before(m.quitConfirmUntil) {
			return m, tea.Quit
		}
		m.quitConfirmUntil = now.Add(quitConfirmWindow)
		m.lastEscape = time.Time{}
	} else {
		m.quitConfirmUntil = time.Time{}
	}

	if m.tree != nil {
		return m, m.tree.handleKey(m, msg)
	}
	items := m.paletteItems()
	paletteOpen := len(items) > 0

	doubleEsc := false
	if key == "esc" {
		action, bound := m.keymap.Action(key)
		canDouble := bound && action == ActionCancel &&
			m.settings == nil && !m.search.active && m.prompt == nil && m.picker == nil && m.tree == nil &&
			!paletteOpen && !m.running &&
			strings.TrimSpace(m.editor.Value()) == "" && len(m.pendingImages) == 0
		doubleEsc = m.trackEscape(time.Now(), canDouble)
	}

	if m.settings != nil {
		return m, m.handleSettingsKey(msg)
	}
	if m.search.active {
		return m, m.handleSearchKey(msg)
	}
	if m.prompt != nil {
		return m, m.handlePromptKey(msg)
	}
	if m.picker != nil {
		cmd := m.picker.handleKey(m, msg)
		m.layout()
		return m, cmd
	}
	if m.shell.completion.active {
		switch key {
		case "up":
			m.moveShellCompletion(-1)
			return m, nil
		case "down":
			m.moveShellCompletion(1)
			return m, nil
		case "esc":
			m.closeShellCompletion()
			return m, nil
		}
		if action, bound := m.keymap.Action(key); bound && (action == ActionCompletion || action == ActionSend) {
			m.applyShellCompletion()
			return m, nil
		}
		m.closeShellCompletion()
	}

	if doubleEsc {
		m.paletteIndex = 0
		return m, m.openTree()
	}

	if key == "ctrl+c" {
		if m.running {
			m.interrupt()
			return m, nil
		}
		if m.hasRunningShell() {
			m.cancelShell()
			return m, nil
		}
		if len(m.pendingImages) > 0 {
			m.pendingImages = nil
			m.layout()
			return m, nil
		}
		if m.editor.Value() != "" {
			m.editor.Reset()
			m.paletteIndex = 0
			m.layout()
		}
		return m, nil
	}

	// 命令面板打开时，上下键优先导航面板。
	if paletteOpen {
		switch key {
		case "up":
			if m.paletteIndex > 0 {
				m.paletteIndex--
			}
			return m, nil
		case "down":
			if m.paletteIndex < len(items)-1 {
				m.paletteIndex++
			}
			return m, nil
		}
	}

	action, bound := m.keymap.Action(key)
	if bound {
		switch action {
		case ActionSend:
			if paletteOpen {
				item := items[clampInt(m.paletteIndex, 0, len(items)-1)]
				m.editor.Reset()
				m.paletteIndex = 0
				cmd := m.executeInput(item.value)
				m.layout()
				return m, cmd
			}
			if cmd, ok := m.trySubmitShell(); ok {
				return m, cmd
			}
			if m.running {
				return m, m.queueInput("")
			}
			value := strings.TrimSpace(m.editor.Value())
			if value == "" {
				if len(m.pendingImages) == 0 {
					return m, nil
				}
				m.editor.Reset()
				cmd := m.submitDisplay("", "", "")
				m.layout()
				return m, cmd
			}
			m.editor.Reset()
			cmd := m.executeInput(value)
			m.layout()
			return m, cmd
		case ActionNewline:
			if !paletteOpen {
				m.editor.InsertString("\n")
				m.layout()
				return m, nil
			}
		case ActionCompletion:
			if paletteOpen {
				item := items[clampInt(m.paletteIndex, 0, len(items)-1)]
				m.editor.SetValue(item.value)
				if !item.arg {
					m.editor.InsertString(" ")
				}
				m.paletteIndex = 0
				m.layout()
				return m, nil
			}
			m.completeShell()
			return m, nil
		case ActionCancel:
			if paletteOpen {
				m.editor.SetValue("")
				m.paletteIndex = 0
				m.layout()
				return m, nil
			}
			if m.running {
				m.interrupt()
				return m, nil
			}
			if m.hasRunningShell() {
				m.cancelShell()
				return m, nil
			}
			m.editor.Reset()
			m.pendingImages = nil
			m.layout()
			return m, nil
		case ActionHistoryPrev:
			// 多行输入时优先移动光标，到第一行再翻历史。
			if m.editor.LineCount() > 1 && m.editor.Line() > 0 {
				break
			}
			m.recallHistory(-1)
			return m, nil
		case ActionHistoryNext:
			if m.editor.LineCount() > 1 && m.editor.Line() < m.editor.LineCount()-1 {
				break
			}
			m.recallHistory(1)
			return m, nil
		case ActionPageUp, ActionPageDown:
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(msg)
			return m, cmd
		case ActionExpandTools:
			m.expanded = !m.expanded
			m.rebuildHistory()
			return m, nil
		case ActionModelPicker:
			return m, m.cmdModel("")
		case ActionModelNext:
			return m, m.cycleModel(1)
		case ActionModelPrev:
			return m, m.cycleModel(-1)
		case ActionThinkingCycle:
			return m, m.cycleThinking()
		case ActionThinkingToggle:
			m.hideThinking = !m.hideThinking
			// 与设置面板保持同步，下次保存任何设置时按当前状态写盘。
			m.ui.HideThinking = m.hideThinking
			m.rebuildHistory()
			return m, nil
		case ActionExternalEditor:
			return m, m.externalEditor()
		case ActionCopyLast:
			return m, m.cmdCopy("")
		case ActionPasteImage:
			return m, m.pasteImage()
		case ActionFollowUp:
			if cmd, ok := m.trySubmitShell(); ok {
				return m, cmd
			}
			if m.running {
				return m, m.queueInput("follow-up")
			}
			return m, nil
		case ActionDequeue:
			m.dequeue()
			return m, nil
		case ActionQuit:
			if strings.TrimSpace(m.editor.Value()) == "" && !m.running {
				return m, tea.Quit
			}
		case ActionSuspend:
			return m, func() tea.Msg { return tea.Suspend() }
		case ActionSearch:
			m.openSearch()
			return m, nil
		case ActionPrevUser:
			m.jumpUser(-1)
			return m, nil
		case ActionNextUser:
			m.jumpUser(1)
			return m, nil
		}
	}

	before := m.editor.Value()
	var cmd tea.Cmd
	m.editor, cmd = m.editor.Update(msg)
	if m.editor.Value() != before {
		m.paletteIndex = 0
		m.shell.completion = shellCompletion{}
		m.layout()
	}
	return m, cmd
}

func (m *Model) recallHistory(direction int) {
	if len(m.history) == 0 {
		return
	}
	if m.historyIndex == -1 {
		if direction < 0 {
			m.historyIndex = len(m.history) - 1
		} else {
			return
		}
	} else {
		m.historyIndex += direction
		if m.historyIndex >= len(m.history) {
			m.historyIndex = -1
			m.editor.Reset()
			m.layout()
			return
		}
		if m.historyIndex < 0 {
			m.historyIndex = 0
		}
	}
	m.editor.SetValue(m.history[m.historyIndex])
	m.editor.MoveToEnd()
	m.layout()
}

func (m *Model) executeInput(input string) tea.Cmd {
	if strings.HasPrefix(strings.TrimSpace(input), "/") {
		name, args := splitCommand(input)
		for _, cmd := range m.commands() {
			if cmd.name == name {
				return cmd.run(m, args)
			}
		}
	}
	return m.submit(input, "")
}

func splitCommand(input string) (name, args string) {
	body := strings.TrimPrefix(strings.TrimSpace(input), "/")
	if i := strings.IndexAny(body, " \t"); i >= 0 {
		return body[:i], strings.TrimSpace(body[i+1:])
	}
	return body, ""
}

func (m *Model) submit(text, skill string) tea.Cmd {
	return m.submitDisplay(text, text, skill)
}

func (m *Model) submitDisplay(text, display, skill string) tea.Cmd {
	if m.status == "summarizing branch" || m.status == "compacting" {
		m.addWarn("后台任务还在运行，请稍候")
		return nil
	}
	m.selection = selectionState{}
	m.finishCurrent()
	display = m.userDisplay(display)
	m.addFinal(&block{kind: blockUser, text: display, skill: skill})
	m.history = append(m.history, display)
	if len(m.history) > 100 {
		m.history = m.history[len(m.history)-100:]
	}
	m.historyIndex = -1
	m.lastAssistant = ""
	m.running = true
	m.status = "working"
	m.phase = "waiting"
	m.runStart = time.Now()
	m.firstTurn = time.Time{}
	m.turnStart = time.Time{}
	m.genTotal = 0
	m.firstDelta = time.Time{}
	m.lastDelta = time.Time{}
	m.stalls = 0
	m.stallDur = 0
	m.samples = nil
	m.usageStart = m.cfg.Agent.Usage()

	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.runSeq++
	run := m.runSeq

	ch := make(chan tea.Msg, 1024)
	m.events = ch
	ag := m.cfg.Agent
	// 事件通道压满时 emit 不能被卡住，否则模型还在输出、ctx 取消也拦不住它。
	ag.Emit = func(event agent.Event) {
		select {
		case ch <- agentEventMsg{event: event, run: run}:
		case <-ctx.Done():
		}
	}
	message := m.outgoingMessage(text)
	go func() {
		_, err := ag.RunMessage(ctx, message)
		select {
		case ch <- turnDoneMsg{err: err, run: run}:
		case <-ctx.Done():
		}
		close(ch)
	}()
	return tea.Batch(m.waitEvent(), m.spinner.Tick, animTick(run))
}

// toolRunning 判断是否有正在执行的工具块（需要周期刷新计时和闪烁标记）。
func (m *Model) toolRunning() bool {
	for _, b := range m.blocks {
		if b.kind == blockTool && !b.toolDone {
			return true
		}
	}
	return false
}

func imageLabel(count int) string {
	if count == 1 {
		return "图片"
	}
	return fmt.Sprintf("%d 张图片", count)
}

// userDisplay 在气泡开头标出图片，格式是 <图片>文字。
func (m *Model) userDisplay(text string) string {
	if len(m.pendingImages) == 0 {
		return text
	}
	return "<" + imageLabel(len(m.pendingImages)) + ">" + text
}

// outgoingMessage 合并 @图片路径 与剪贴板图片，发送后清空待发送列表。
func (m *Model) outgoingMessage(text string) ai.Message {
	message := m.userMessage(text)
	if strings.TrimSpace(text) == "" {
		message.Content = nil
	}
	for _, image := range m.pendingImages {
		img := image
		message.Content = append(message.Content, ai.Block{Type: ai.BlockImage, Image: &img})
	}
	m.pendingImages = nil
	return message
}

// userMessage 把 @图片路径 解析成用户消息里的图片块；其他 @文件保持原样交给 read 工具。
func (m *Model) userMessage(text string) ai.Message {
	message := ai.UserMessage(text)
	if !m.cfg.SupportsImages {
		return message
	}
	seen := map[string]bool{}
	for _, field := range strings.Fields(text) {
		if !strings.HasPrefix(field, "@") || len(field) < 2 {
			continue
		}
		path := strings.Trim(field[1:], "\"'")
		if seen[path] {
			continue
		}
		image, err := tools.LoadImage(m.cfg.Cwd, path)
		if err != nil {
			continue
		}
		seen[path] = true
		message.Content = append(message.Content, ai.Block{Type: ai.BlockImage, Image: &image})
	}
	return message
}

// eventBatchLimit 限制单次消息里携带的事件数，避免一批过大又卡住界面。
const eventBatchLimit = 256

func (m *Model) waitEvent() tea.Cmd {
	ch := m.events
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		batch := []tea.Msg{msg}
		// 模型高速输出思考时，通道里会积压上千条 delta；一次取完，
		// 按键才有机会立刻插进消息循环。
		for len(batch) < eventBatchLimit {
			select {
			case next, ok := <-ch:
				if !ok {
					return agentEventsMsg{msgs: batch}
				}
				batch = append(batch, next)
			default:
				return agentEventsMsg{msgs: batch}
			}
		}
		return agentEventsMsg{msgs: batch}
	}
}

// applyRunMsgs 处理一批运行事件，只在当前回合仍活着时续订事件通道。
func (m *Model) applyRunMsgs(msgs []tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	consumed := false
	for _, item := range msgs {
		switch msg := item.(type) {
		case agentEventMsg:
			if msg.run != m.runSeq {
				continue
			}
			consumed = true
			if extra := m.handleAgentEvent(msg.event); extra != nil {
				cmds = append(cmds, extra)
			}
		case turnDoneMsg:
			if msg.run != m.runSeq {
				continue
			}
			m.applyTurnDone(msg)
			cmds = append(cmds, m.refreshProject(true))
		}
	}
	// 一批只对应一次订阅；残留的旧批次不续订，避免和新一轮的订阅抢事件。
	if consumed && m.running && m.events != nil {
		cmds = append(cmds, m.waitEvent())
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m *Model) applyTurnDone(msg turnDoneMsg) {
	m.finishCurrent()
	if msg.err != nil {
		reason := msg.err.Error()
		if errors.Is(msg.err, context.Canceled) {
			reason = canceledText
		}
		m.finishPendingTools(reason)
	}
	m.running = false
	m.cancel = nil
	m.status = ""
	m.phase = ""
	m.runDur = time.Since(m.runStart)
	m.status = "done"
	m.queue = m.cfg.Agent.QueueState()
	m.flushShellHistory()
	if msg.err != nil {
		m.status = ""
		if errors.Is(msg.err, context.Canceled) {
			m.addInterrupt()
		} else {
			m.addError(msg.err.Error())
		}
	} else if m.ui.Telemetry.Enabled {
		if line := m.telemetryLine(); line != "" {
			m.addFinal(&block{kind: blockTelemetry, text: line})
		}
	}
}

func (m *Model) interrupt() {
	if m.cancel != nil {
		m.cancel()
	}
	if !m.running {
		return
	}
	// 事件通道里可能还压着上千条 thinking delta，等 turnDone 排到队尾才收尾
	// 会让 Esc 看起来没生效。这里立刻结束本回合，并让所有在途事件过期。
	m.runSeq++
	m.events = nil
	m.finishCurrent()
	m.finishPendingTools(canceledText)
	m.running = false
	m.cancel = nil
	m.status = ""
	m.phase = ""
	m.runDur = time.Since(m.runStart)
	// D1：中断丢弃 follow-up；agent 的队列更新事件已随旧代次过期，这里直接同步显示。
	m.queue = m.cfg.Agent.QueueState()
	m.queue.FollowUp = 0
	m.flushShellHistory()
	m.addInterrupt()
}

func (m *Model) handleAgentEvent(event agent.Event) tea.Cmd {
	switch e := event.(type) {
	case agent.TurnStart:
		m.turnStart = time.Now()
		if m.firstTurn.IsZero() {
			m.firstTurn = m.turnStart
		}
	case agent.MessageUpdate:
		m.noteDelta(e.Delta)
		switch e.Delta.Kind {
		case ai.DeltaThinking:
			m.appendThinking(e.Delta.Text)
		case ai.DeltaText:
			m.appendAssistant(e.Delta.Text)
		}
	case agent.MessageEnd:
		if !m.turnStart.IsZero() {
			m.genTotal += time.Since(m.turnStart)
		}
		if text := e.Message.Text(); text != "" {
			m.lastAssistant = text
		}
		m.finishCurrent()
		m.phase = "waiting"
	case agent.ToolStart:
		m.finishCurrent()
		m.phase = "tool " + e.Call.Name
		m.addFinal(&block{
			kind:      blockTool,
			toolID:    e.Call.ID,
			toolName:  e.Call.Name,
			toolArgs:  toolSummary(e.Call),
			toolStats: toolCallStats(e.Call),
			toolRaw:   e.Call.Arguments,
			toolStart: time.Now(),
		})
	case agent.ToolEnd:
		m.finishCurrent()
		m.endTool(e)
		m.phase = "waiting"
		return m.refreshProject(false)
	case agent.Notice:
		m.addWarn(e.Text)
	case agent.QueueUpdate:
		m.queue = e.State
	case agent.UserPrompt:
		text := strings.TrimSpace(e.Message.Text())
		if text == "" && len(e.Message.Images()) > 0 {
			text = "<" + imageLabel(len(e.Message.Images())) + ">"
		}
		if text != "" {
			m.finishCurrent()
			m.addFinal(&block{kind: blockUser, text: text})
			m.history = append(m.history, text)
		}
	case agent.ToolProgress:
		if blk := m.toolBlock(e.CallID); blk != nil {
			blk.toolProgress = e.Text
			m.refreshViewport()
		}
	case agent.AgentEnd:
		m.finishCurrent()
	}
	return nil
}

func (m *Model) toolBlock(id string) *block {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		blk := m.blocks[i]
		if blk.kind == blockTool && blk.toolID == id && !blk.toolDone {
			return blk
		}
	}
	return nil
}

func (m *Model) noteDelta(delta ai.Delta) {
	now := time.Now()
	if m.firstDelta.IsZero() {
		m.firstDelta = now
	}
	if !m.lastDelta.IsZero() {
		if gap := now.Sub(m.lastDelta); gap >= time.Second {
			m.stalls++
			m.stallDur += gap
		}
	}
	m.lastDelta = now
	if tokens := estimateTokens(delta.Text); tokens > 0 {
		m.samples = append(m.samples, deltaSample{at: now, tokens: tokens})
	}
	cutoff := now.Add(-2 * time.Second)
	for len(m.samples) > 0 && m.samples[0].at.Before(cutoff) {
		m.samples = m.samples[1:]
	}
	switch delta.Kind {
	case ai.DeltaThinking:
		m.phase = "thinking"
	case ai.DeltaText:
		m.phase = "writing"
	}
}

// estimateTokens 粗略估算流式增量的 token 数：CJK 按字、其他按 4 字符。
func estimateTokens(text string) float64 {
	if text == "" {
		return 0
	}
	var cjk, other int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r),
			unicode.Is(unicode.Hiragana, r),
			unicode.Is(unicode.Katakana, r),
			unicode.Is(unicode.Hangul, r):
			cjk++
		default:
			other++
		}
	}
	return float64(cjk) + float64(other)/4
}

func (m *Model) liveTPS() float64 {
	if len(m.samples) == 0 {
		return 0
	}
	cutoff := time.Now().Add(-2 * time.Second)
	total := 0.0
	for _, sample := range m.samples {
		if sample.at.After(cutoff) {
			total += sample.tokens
		}
	}
	return total / 2
}

func (m *Model) telemetryLine() string {
	t := m.ui.Telemetry
	usageAfter := m.cfg.Agent.Usage()
	delta := ai.Usage{
		Input:     usageAfter.Input - m.usageStart.Input,
		Output:    usageAfter.Output - m.usageStart.Output,
		CacheRead: usageAfter.CacheRead - m.usageStart.CacheRead,
	}
	if delta.Input < 0 {
		delta.Input = 0
	}
	if delta.Output < 0 {
		delta.Output = 0
	}
	if delta.CacheRead < 0 {
		delta.CacheRead = 0
	}
	if delta.Input == 0 && delta.Output == 0 && m.genTotal == 0 {
		return ""
	}
	var parts []string
	if t.Duration {
		parts = append(parts, formatDuration(time.Since(m.runStart)))
	}
	if t.Tokens && (delta.Input > 0 || delta.Output > 0) {
		parts = append(parts, fmt.Sprintf("%s%s %s%s", m.glyphs.Input, formatTokens(delta.Input), m.glyphs.Output, formatTokens(delta.Output)))
	}
	if t.TPS && delta.Output > 0 && m.genTotal >= time.Second {
		parts = append(parts, m.glyphs.Speed+fmt.Sprintf(" %.0f tok/s", float64(delta.Output)/m.genTotal.Seconds()))
	}
	if t.TTFT && !m.firstTurn.IsZero() && !m.firstDelta.IsZero() {
		parts = append(parts, m.glyphs.Latency+" ttft "+formatDuration(m.firstDelta.Sub(m.firstTurn)))
	}
	if t.Stalls && m.stalls > 0 {
		parts = append(parts, fmt.Sprintf("%s stall %dx/%s", m.glyphs.Stall, m.stalls, formatDuration(m.stallDur)))
	}
	if t.Cost {
		if cost := m.costValue(delta); cost > 0 {
			parts = append(parts, m.glyphs.Cost+" "+formatCost(cost))
		}
	}
	return strings.Join(parts, " · ")
}

func (m *Model) refreshProject(force bool) tea.Cmd {
	if !force && time.Since(m.lastGitSync) < 500*time.Millisecond {
		return nil
	}
	m.lastGitSync = time.Now()
	cwd := m.cfg.Cwd
	return func() tea.Msg {
		return projectStateMsg{state: loadProjectState(cwd)}
	}
}

func (m *Model) appendAssistant(text string) {
	if text == "" {
		return
	}
	if m.current == nil || m.current.kind != blockAssistant {
		m.finishCurrent()
		m.current = &block{kind: blockAssistant}
		m.blocks = append(m.blocks, m.current)
	}
	m.current.text += text
	m.refreshStreamViewport()
}

func (m *Model) appendThinking(text string) {
	if text == "" {
		return
	}
	if m.current == nil || m.current.kind != blockThinking {
		m.finishCurrent()
		m.current = &block{kind: blockThinking}
		m.blocks = append(m.blocks, m.current)
	}
	m.current.text += text
	m.refreshStreamViewport()
}

// refreshStreamViewport 限制流式期间的整屏重排频率。100 轮之后转写区很大，
// 每个 token 都 SetContent 一次会让 UI 明显发卡，Esc 也只能排队等渲染。
func (m *Model) refreshStreamViewport() {
	const interval = 50 * time.Millisecond
	if time.Since(m.lastStreamAt) < interval {
		return
	}
	if m.current == nil {
		m.refreshViewport()
		return
	}
	m.renderBlock(m.current)
	if m.current.renderedAt.Equal(m.lastStreamRender) {
		return
	}
	m.lastStreamAt = time.Now()
	m.lastStreamRender = m.current.renderedAt
	m.refreshViewport()
}

// refreshCurrentIfChanged 在当前块的渲染结果实际更新后刷新视口；
// 缓存命中时跳过整屏重排。
func (m *Model) refreshCurrentIfChanged() {
	if m.current == nil {
		return
	}
	m.renderBlock(m.current)
	if m.current.renderedAt.Equal(m.lastStreamRender) {
		return
	}
	m.lastStreamRender = m.current.renderedAt
	m.refreshViewport()
}

func (m *Model) finishCurrent() {
	b := m.current
	if b == nil {
		return
	}
	m.current = nil
	m.lastStreamRender = time.Time{}
	b.final = true
	if b.kind == blockAssistant {
		width := m.contentWidth()
		rendered := renderMarkdownWith(b.text, width, m.theme.Dark, true, m.ui.RenderMath)
		b.rendered = rendered.text
		b.copies = rendered.copies
		b.renderedWidth = width
		b.renderedBytes = len(b.text)
		b.renderedDark = m.theme.Dark
		b.renderedLatex = m.ui.RenderMath
		b.renderedAt = time.Now()
	}
	if b.kind == blockThinking {
		// 标题里的 spinner 要换成 ✓，丢掉流式期间的缓存。
		b.rendered = ""
	}
	m.rebuildHistory()
}

// finishPendingTools 收尾还没收到 ToolEnd 的工具块。取消或回合异常结束时
// 这些块不会再有后续事件，不收尾就会一直按运行中闪烁并累计计时。
func (m *Model) finishPendingTools(reason string) {
	for _, blk := range m.blocks {
		if blk.kind != blockTool || blk.toolDone {
			continue
		}
		blk.toolDone = true
		blk.toolErr = true
		blk.toolProgress = ""
		if !blk.toolStart.IsZero() {
			blk.toolDur = time.Since(blk.toolStart)
		}
		if blk.toolOutput == "" {
			blk.toolOutput = reason
		}
	}
}

func (m *Model) endTool(e agent.ToolEnd) {
	var target *block
	for i := len(m.blocks) - 1; i >= 0; i-- {
		blk := m.blocks[i]
		if blk.kind == blockTool && blk.toolID == e.Call.ID && !blk.toolDone {
			target = blk
			break
		}
	}
	if target == nil {
		target = &block{
			kind:      blockTool,
			toolID:    e.Call.ID,
			toolName:  e.Call.Name,
			toolArgs:  toolSummary(e.Call),
			toolStats: toolCallStats(e.Call),
			toolRaw:   e.Call.Arguments,
			toolStart: time.Now().Add(-e.Duration),
		}
		m.blocks = append(m.blocks, target)
	}
	target.toolDone = true
	target.toolDur = e.Duration
	target.toolDetail = toolDetailText(e.Call.Name, e.Result.Details)
	target.toolErr = e.Err != nil || e.Result.IsError
	output := resultText(e.Result)
	if e.Err != nil {
		if output == "" {
			output = e.Err.Error()
		} else {
			output += "\n" + e.Err.Error()
		}
	}
	target.toolOutput = output
	m.rebuildHistory()
}

func (m *Model) addFinal(b *block) {
	b.final = true
	if b.kind == blockAssistant && b.rendered == "" {
		width := m.contentWidth()
		rendered := renderMarkdownWith(b.text, width, m.theme.Dark, true, m.ui.RenderMath)
		b.rendered = rendered.text
		b.copies = rendered.copies
		b.renderedWidth = width
		b.renderedBytes = len(b.text)
		b.renderedDark = m.theme.Dark
		b.renderedLatex = m.ui.RenderMath
		b.renderedAt = time.Now()
	}
	m.blocks = append(m.blocks, b)
	m.rebuildHistory()
}

func (m *Model) addInfo(text string) {
	m.addFinal(&block{kind: blockInfo, rendered: text})
}

func (m *Model) addNotice(text string) {
	m.addToast(text, toastInfo)
}

// addInterrupt 在转写区留下一条可见的取消记录，同时给一条即时浮层提示。
func (m *Model) addInterrupt() {
	m.addFinal(&block{kind: blockNotice, text: interruptText})
	m.addNotice(interruptText)
}

func (m *Model) addError(text string) {
	m.addFinal(&block{kind: blockError, text: text})
	m.addToast(text, toastError)
}

func (m *Model) reseed() {
	messages := m.cfg.Agent.Messages()
	const maxMessages = 20
	if len(messages) > maxMessages {
		messages = messages[len(messages)-maxMessages:]
	}
	for _, msg := range messages {
		switch msg.Role {
		case ai.RoleUser:
			text := msg.Text()
			if strings.TrimSpace(text) == "" {
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(text), "<conversation_summary>") {
				m.addNotice("history: compacted summary")
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(text), interruptTag) {
				m.addFinal(&block{kind: blockNotice, text: interruptText})
				continue
			}
			m.addFinal(&block{kind: blockUser, text: text})
		case ai.RoleAssistant:
			if text := msg.Text(); text != "" {
				m.addFinal(&block{kind: blockAssistant, text: text})
			}
			for _, call := range msg.ToolCalls() {
				m.addFinal(&block{
					kind:      blockTool,
					toolID:    call.ID,
					toolName:  call.Name,
					toolArgs:  toolSummary(call),
					toolStats: toolCallStats(call),
					toolRaw:   call.Arguments,
					toolDone:  true,
				})
			}
		case ai.RoleTool:
			for i := len(m.blocks) - 1; i >= 0; i-- {
				blk := m.blocks[i]
				if blk.kind == blockTool && blk.toolID == msg.ToolCallID {
					blk.toolOutput = msg.Text()
					blk.toolErr = msg.IsError
					break
				}
			}
		}
	}
	m.rebuildHistory()
}

func (m *Model) rebuildHistory() {
	var b strings.Builder
	if len(m.historyBuf) > 0 {
		b.Grow(len(m.historyBuf) + 256)
	}
	m.ranges = make([]blockRange, 0, len(m.blocks))
	visual := 0
	lineStart := 0
	width := m.viewportWrapWidth()
	visualLines := make([]string, 0, len(m.visualHistory)+16)
	for _, blk := range m.blocks {
		if blk == m.current {
			continue
		}
		rendered := m.renderBlock(blk)
		if rendered == "" {
			continue
		}
		blk.lineStart = lineStart
		lineStart += strings.Count(rendered, "\n") + 1
		b.WriteString(rendered)
		b.WriteString("\n")
		wrapped := wrappedBlockLines(blk, rendered, width)
		visualLines = append(visualLines, wrapped...)
		m.ranges = append(m.ranges, blockRange{
			start: visual,
			end:   visual + len(wrapped),
			kind:  blk.kind,
			block: blk,
		})
		// 块之间没有空行：每个块写入后只补了一个换行符。
		visual += len(wrapped)
	}
	m.historyBuf = b.String()
	m.historyLines = strings.Split(m.historyBuf, "\n")
	m.visualHistory = trimTrailingEmptyLines(visualLines)
	m.visualWidth = width
	m.recomputeSearch()
	m.refreshViewport()
}

// visualHeight 计算一段渲染文本在 viewport 软换行下占用的行数。
func (m *Model) visualHeight(text string) int {
	width := m.viewport.Width()
	if width <= 0 {
		width = m.contentWidth()
	}
	if width <= 0 {
		return strings.Count(text, "\n") + 1
	}
	total := 0
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			total++
			continue
		}
		lines := int(math.Ceil(float64(ansi.StringWidth(line)) / float64(width)))
		if lines < 1 {
			lines = 1
		}
		total += lines
	}
	return total
}

// visualOffsetForLine 把内容行号换算成 viewport 的视觉行偏移。
func (m *Model) visualOffsetForLine(target int) int {
	lines := m.contentLines()
	offset := 0
	for i := 0; i < target && i < len(lines); i++ {
		if lines[i] == "" {
			offset++
			continue
		}
		width := m.viewport.Width()
		if width <= 0 {
			width = m.contentWidth()
		}
		height := int(math.Ceil(float64(ansi.StringWidth(lines[i])) / float64(width)))
		if height < 1 {
			height = 1
		}
		offset += height
	}
	return offset
}

func (m *Model) refreshViewport() {
	atBottom := m.viewport.AtBottom()
	width := m.viewportWrapWidth()
	var lines []string
	if !m.search.active && !m.selection.active && m.visualWidth == width {
		lines = m.visualHistory
		if m.current != nil {
			if rendered := m.renderBlock(m.current); rendered != "" {
				lines = append(lines[:len(lines):len(lines)], wrappedBlockLines(m.current, rendered, width)...)
				lines = trimTrailingEmptyLines(lines)
			}
		}
	} else {
		lines = m.contentLines()
		if m.search.active {
			lines = m.decorateSearch(lines)
		}
		if m.selection.active {
			lines = m.decorateSelection(lines)
		}
		lines = wrapVisualLines(lines, width)
	}
	m.viewport.SetContentLines(lines)
	if atBottom {
		m.viewport.GotoBottom()
	}
}

// viewportWrapWidth 返回转写区预换行使用的显示宽度。
func (m *Model) viewportWrapWidth() int {
	if width := m.viewport.Width(); width > 0 {
		return width
	}
	return m.contentWidth()
}

// wrapRenderedLines 把一个块渲染结果按显示宽度拆成视觉行。
func wrapRenderedLines(rendered string, width int) []string {
	return wrapVisualLines(strings.Split(rendered, "\n"), width)
}

// wrappedBlockLines 缓存块的换行结果，只有渲染内容或宽度变化时才重新扫描行宽。
func wrappedBlockLines(blk *block, rendered string, width int) []string {
	if blk.wrapped != nil && blk.wrapWidth == width && blk.wrapSrc == rendered {
		return blk.wrapped
	}
	wrapped := wrapRenderedLines(rendered, width)
	blk.wrapSrc = rendered
	blk.wrapWidth = width
	blk.wrapped = wrapped
	return wrapped
}

func wrapVisualLines(lines []string, width int) []string {
	if width <= 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		lineWidth := ansi.StringWidth(line)
		if lineWidth <= width {
			out = append(out, line)
			continue
		}
		for cut := 0; cut < lineWidth; cut += width {
			out = append(out, ansi.Cut(line, cut, cut+width))
		}
	}
	return out
}

func trimTrailingEmptyLines(lines []string) []string {
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (m *Model) layout() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	if m.editor.Width() != m.contentWidth() {
		m.editor.SetWidth(m.contentWidth())
	}
	editorHeight := m.editor.Height()
	if editorHeight < 1 {
		editorHeight = 1
	}
	paletteHeight := 0
	if m.picker != nil {
		paletteHeight = strings.Count(m.picker.view(m), "\n") + 1
	} else if view := m.shellCompletionView(); view != "" {
		paletteHeight = strings.Count(view, "\n") + 1
	} else if view := m.paletteView(); view != "" {
		paletteHeight = strings.Count(view, "\n") + 1
	}
	extra := 0
	if m.search.active {
		extra = 1
	}
	if m.prompt != nil {
		extra++
	}
	if len(m.pendingImages) > 0 {
		extra++
	}
	frameHeight := 2 + editorHeight + paletteHeight + extra
	footerRows := 2
	if m.ui.InlineFooter {
		footerRows = 0
	}
	headerRows := 1
	if !m.ui.Header {
		headerRows = 0
	}
	viewportHeight := m.height - headerRows - frameHeight - footerRows
	if viewportHeight < 3 {
		viewportHeight = 3
	}
	oldWidth, oldHeight := m.viewport.Width(), m.viewport.Height()
	atBottom := m.viewport.AtBottom()
	m.viewport.SetWidth(m.width)
	m.viewport.SetHeight(viewportHeight)
	// 只有宽度变化会改变换行和 Markdown 排版，才需要重建整段转写。
	if oldWidth != m.width {
		m.rebuildHistory()
		return
	}
	if oldHeight != viewportHeight && atBottom {
		m.viewport.GotoBottom()
	}
}

func (m *Model) View() tea.View {
	var view tea.View
	view.AltScreen = true
	view.WindowTitle = "cappi"
	view.MouseMode = tea.MouseModeCellMotion

	var body strings.Builder
	if m.tree != nil {
		// 树面板占满整屏，和 pi 的 Session Tree 一样不保留应用头。
		height := m.height
		if height < 8 {
			height = 8
		}
		lines := m.treeView(height)
		for i := 0; i < height; i++ {
			if i < len(lines) {
				body.WriteString(lines[i])
			}
			body.WriteString("\n")
		}
		view.SetContent(m.overlayToasts(body.String()))
		return view
	}
	if m.settings != nil {
		if m.ui.Header {
			body.WriteString(m.headerView())
			body.WriteString("\n")
		}
		height := m.height - 1
		if !m.ui.Header {
			height = m.height
		}
		lines := m.settingsView(height)
		for i := 0; i < height; i++ {
			if i > 0 {
				body.WriteString("\n")
			}
			if i < len(lines) {
				body.WriteString(lines[i])
			}
		}
		view.SetContent(m.overlayToasts(body.String()))
		return view
	}

	if m.ui.Header {
		body.WriteString(m.headerView())
		body.WriteString("\n")
	}
	body.WriteString(m.viewport.View())
	body.WriteString("\n")
	prefix := body.String()
	panelLines, editorLine := m.editorPanel()
	for _, line := range panelLines {
		body.WriteString(line)
		body.WriteString("\n")
	}
	if cursor := m.editorCursor(strings.Count(prefix, "\n"), editorLine); cursor != nil {
		view.Cursor = cursor
	}
	if !m.ui.InlineFooter {
		row1, row2 := m.footerView()
		body.WriteString(row1)
		body.WriteString("\n")
		body.WriteString(row2)
	}
	view.SetContent(m.overlayToasts(body.String()))
	return view
}

func (m *Model) headerView() string {
	title := m.theme.Header.Render("cappi " + m.cfg.Version)
	hint := m.theme.Dim.Render("  / 查看命令 · ctrl+j 换行 · esc 中断")
	if m.width > 0 && lipgloss.Width(title)+lipgloss.Width(hint) > m.width {
		return title
	}
	return title + hint
}

func (m *Model) pendingImageView() string {
	count := len(m.pendingImages)
	label := fmt.Sprintf("[image %d]", count)
	return m.theme.Accent.Render(label) + m.theme.Dim.Render("  ctrl+v 继续粘贴 · esc 清除")
}

// editorCursor 把 textarea 的内部光标坐标换算到整屏，并套上 settings 里的形状。
// 选择器、提示输入和搜索占用键盘时不显示，避免光标停在不可输入的输入框里。
func (m *Model) editorCursor(prefixLines, editorLine int) *tea.Cursor {
	if m.picker != nil || m.prompt != nil || m.search.active {
		return nil
	}
	cursor := m.editor.Cursor()
	if cursor == nil {
		return nil
	}
	// 面板内容行以 "│ " 开头。
	cursor.Position.X += 2
	cursor.Position.Y += prefixLines + editorLine
	cursor.Shape = cursorShape(m.ui.CursorStyle)
	return cursor
}

// editorAboveContent 返回输入框上方出现在同一面板里的行。
func (m *Model) editorAboveContent() []string {
	var content []string
	if m.search.active {
		content = append(content, m.searchView())
	}
	if m.prompt != nil {
		content = append(content, m.promptView())
	}
	if len(m.pendingImages) > 0 {
		content = append(content, m.pendingImageView())
	}
	if m.picker != nil {
		content = append(content, strings.Split(m.picker.view(m), "\n")...)
	} else if view := m.shellCompletionView(); view != "" {
		content = append(content, strings.Split(view, "\n")...)
	} else if view := m.paletteView(); view != "" {
		content = append(content, strings.Split(view, "\n")...)
	}
	return content
}

// editorPanel 返回面板行，以及编辑器首行在面板行里的下标（含顶边框）。
func (m *Model) editorPanel() ([]string, int) {
	width := m.width
	if width <= 0 {
		width = 80
	}
	content := m.editorAboveContent()
	editorLine := len(content)
	content = append(content, strings.Split(m.editor.View(), "\n")...)
	title := ""
	hint := "enter 发送 · ctrl+j 换行 · ctrl+o 工具展开/收起 · ctrl+t 思考展开/收起 · / 命令 · esc 中断"
	if m.running {
		hint = "enter 排队 steering · alt+enter follow-up · ctrl+o 工具 · ctrl+t 思考 · esc 中断"
	}
	if lipgloss.Width(hint) > width-6 {
		hint = "enter 发送 · ctrl+o 工具 · ctrl+t 思考 · / 命令"
	}
	if lipgloss.Width(hint) > width-6 {
		hint = "enter 发送 · / 命令"
	}
	if width-4 < 28 {
		hint = ""
	}
	if m.ui.InlineFooter {
		return inlinePanel(m.footerRow1(max(8, width-2)), m.footerRow2(max(8, width-2)), content, width, m.theme.Border), editorLine + 1
	}
	return panel(title, hint, content, width, m.theme.Border), editorLine + 1
}

func (m *Model) footerView() (string, string) {
	width := m.width
	if width <= 0 {
		return "", ""
	}
	return m.footerRow1(width), m.footerRow2(width)
}

func (m *Model) footerRow1(width int) string {
	seg := m.ui.FooterSegments
	host := ""
	if seg.Hostname {
		host = m.hostnameSegment()
	}
	gitFull, gitShort := "", ""
	if seg.GitBranch || seg.GitStatus || seg.GitCommit {
		gitFull = gitLabel(m.theme, m.glyphs, m.gitSegment(false))
		gitShort = gitLabel(m.theme, m.glyphs, m.gitSegment(true))
	}
	contextFull, contextShort := "", ""
	if seg.Context {
		contextFull = m.contextSegment(false)
		contextShort = m.contextSegment(true)
	}

	attempts := []rowAttempt{
		{joinSegments(host, m.primarySegment(false), gitFull), contextFull},
		{joinSegments(host, m.primarySegment(true), gitFull), contextShort},
		{joinSegments(host, m.primarySegment(true), gitShort), contextFull},
		{joinSegments(m.primarySegment(true), gitShort), contextShort},
		{joinSegments(m.primarySegment(true)), contextShort},
		{joinSegments(m.primarySegment(true)), ""},
	}
	return fitRow(width, attempts)
}

func (m *Model) footerRow2(width int) string {
	seg := m.ui.FooterSegments
	tokensFull, tokensShort, tokensMini := m.tokenSegments()

	session := ""
	if seg.SessionName {
		if label := m.cfg.Agent.SessionLabel(); label != "" && label != "none" {
			session = m.theme.Accent.Render(m.glyphs.Session + " " + label)
		}
	}
	runtime := ""
	if seg.Runtime && m.project.Runtime != "" {
		runtime = m.theme.Dim.Render(m.runtimeLabel())
	}
	model := ""
	if m.cfg.Model != "" && m.cfg.Model != "none" {
		model = m.theme.Muted.Render(m.glyphs.Model + " " + m.modelLabel())
	}
	think := ""
	if level := m.cfg.Agent.ThinkingLevel(); level != "" {
		think = m.theme.Dim.Render(m.glyphs.Thinking + " " + level)
	}
	cost := ""
	costShort := ""
	if seg.Cost {
		cost, costShort = m.costSegments()
	}

	fullRight := joinSegments(tokensFull, cost)
	shortRight := joinSegments(tokensShort, cost)
	miniRight := joinSegments(tokensMini, costShort)
	if !seg.Tokens {
		fullRight, shortRight, miniRight = cost, cost, costShort
	}

	attempts := []rowAttempt{
		{joinSegments(session, runtime, model, think), fullRight},
		{joinSegments(runtime, model, think), fullRight},
		{joinSegments(model, think), fullRight},
		{joinSegments(model, think), shortRight},
		{joinSegments(model), shortRight},
		{joinSegments(model), miniRight},
		{joinSegments(model), ""},
	}
	return fitRow(width, attempts)
}

func (m *Model) modelLabel() string {
	if m.cfg.Provider == "" || m.cfg.Provider == "config" {
		return m.cfg.Model
	}
	provider := m.cfg.Provider
	if m.ui.FooterSegments.CapitalizeProviderName {
		if runes := []rune(provider); len(runes) > 0 {
			provider = strings.ToUpper(string(runes[0])) + string(runes[1:])
		}
	}
	return provider + "/" + m.cfg.Model
}

func (m *Model) hostnameSegment() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return ""
	}
	if index := strings.IndexByte(host, '.'); index >= 0 {
		host = host[:index]
	}
	return m.theme.Dim.Render(m.glyphs.Host + " " + host)
}

func (m *Model) runtimeLabel() string {
	name := m.project.RuntimeName
	if name == "" {
		return m.project.Runtime
	}
	symbol := runtimeSymbol(name, m.ui.Icons.Mode)
	if resolveIconMode(m.ui.Icons.Mode) == "nerd" {
		space := " "
		if m.ui.FooterSegments.NerdIconSpacing {
			space = "  "
		}
		return symbol + space + m.project.Runtime
	}
	return m.project.Runtime
}

func (m *Model) primarySegment(compact bool) string {
	if m.running {
		label := m.phase
		if label == "" {
			label = "working"
		}
		out := m.theme.Accent.Render(m.glyphs.Working) + " " + m.spinner.View() + " " + m.theme.Muted.Render(label)
		if elapsed := time.Since(m.runStart); elapsed >= time.Second {
			out += m.theme.Dim.Render(" " + formatDuration(elapsed))
		}
		if queue := m.queueSegment(); queue != "" {
			out += m.theme.Yellow.Render(" · " + queue)
		}
		if m.ui.FooterSegments.LiveTPS {
			if tps := m.liveTPS(); tps >= 1 {
				out += m.theme.Dim.Render(fmt.Sprintf(" · ~%.0f tok/s", tps))
			}
		}
		return out
	}
	if m.status == "done" && m.runDur > 0 {
		return m.theme.Green.Render(m.glyphs.Done+" done") + m.theme.Dim.Render(" "+formatDuration(m.runDur))
	}
	if m.status != "" {
		return m.spinner.View() + " " + m.theme.Muted.Render(m.status)
	}
	label := ""
	if m.ui.FooterSegments.Cwd {
		label = m.cwdLabel(compact)
	}
	if queue := m.queueSegment(); queue != "" {
		if label != "" {
			label += m.theme.Dim.Render(" · ")
		}
		label += m.theme.Yellow.Render(queue)
	}
	return label
}

func (m *Model) queueSegment() string {
	var parts []string
	if m.queue.Steering > 0 {
		parts = append(parts, fmt.Sprintf("steer %d", m.queue.Steering))
	}
	if m.queue.FollowUp > 0 {
		parts = append(parts, fmt.Sprintf("follow-up %d", m.queue.FollowUp))
	}
	return strings.Join(parts, " · ")
}

func (m *Model) cwdLabel(compact bool) string {
	path := m.cfg.Cwd
	switch m.ui.FooterCwdFormat {
	case "basename":
		if base := filepath.Base(path); base != "" && base != "." && base != string(filepath.Separator) {
			path = base
		}
	case "full":
		path = m.displayFullPath(max(16, m.width/2))
	default:
		if compact {
			userHome := m.cfg.UserHome
			if userHome == "" {
				userHome = m.cfg.Home
			}
			if userHome != "" && strings.HasPrefix(path, userHome) {
				path = "~" + strings.TrimPrefix(path, userHome)
			}
			if base := filepath.Base(path); base != "" && base != "." && base != string(filepath.Separator) {
				path = base
			}
		} else {
			path = m.displayPath(max(16, m.width/2))
		}
	}
	return m.theme.Muted.Render(m.glyphs.Cwd + " " + path)
}

func (m *Model) gitSegment(short bool) string {
	git := m.project.Git
	seg := m.ui.FooterSegments
	if git == nil {
		return ""
	}
	name := git.Branch
	if git.Detached || name == "" {
		name = "HEAD"
		if hash := shortHash(git.Head); hash != "" {
			name += " " + hash
		}
	}
	if short {
		if (seg.GitStatus && git.dirty()) || (seg.GitCommit && git.Tag != "") {
			name += "*"
		}
		return name
	}
	parts := []string{name}
	if seg.GitCommit && git.Tag != "" {
		parts = append(parts, git.Tag)
	}
	if seg.GitStatus {
		var counts []string
		if git.Staged > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Staged, git.Staged))
		}
		if git.Modified > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Modified, git.Modified))
		}
		if git.Deleted > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Deleted, git.Deleted))
		}
		if git.Renamed > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Renamed, git.Renamed))
		}
		if git.Untracked > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Untracked, git.Untracked))
		}
		if git.Conflicts > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Conflicted, git.Conflicts))
		}
		if git.Stash > 0 {
			counts = append(counts, fmt.Sprintf("%s%d", m.glyphs.Stashed, git.Stash))
		}
		if len(counts) > 0 {
			parts = append(parts, strings.Join(counts, " "))
		}
		if git.Ahead > 0 || git.Behind > 0 {
			parts = append(parts, fmt.Sprintf("%s%d%s%d", m.glyphs.Ahead, git.Ahead, m.glyphs.Behind, git.Behind))
		}
	}
	return strings.Join(parts, " ")
}

func shortHash(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

func (m *Model) contextSegment(short bool) string {
	used := m.cfg.Agent.ContextTokens()
	window := m.cfg.ContextWindow
	if window <= 0 {
		if used <= 0 {
			return ""
		}
		return m.theme.Dim.Render(m.glyphs.Context + " " + formatTokens(used))
	}
	pct := float64(used) / float64(window)
	if pct > 1 {
		pct = 1
	}
	style := contextBarStyle(m.theme, pct)
	percent := contextPercentText(used, pct)
	if short {
		return style.Render(percent)
	}
	if !m.ui.FooterSegments.ContextBar {
		return m.theme.Dim.Render(m.glyphs.Context+" ") + style.Render(percent) +
			m.theme.Dim.Render(fmt.Sprintf(" · %s/%s", formatTokens(used), formatTokens(window)))
	}
	const barWidth = 8
	filled, empty := contextBar(int(pct*barWidth+0.5), barWidth)
	// 轨道用同色但更淡的样式，这样整条 bar 的色相都会随占用变化，
	// 未填满时也能看出当前处在 accent / 黄 / 红哪个区间。
	track := style.Faint(true)
	return style.Render(filled) + track.Render(empty) + " " +
		style.Render(percent) +
		m.theme.Dim.Render(fmt.Sprintf(" · %s/%s", formatTokens(used), formatTokens(window)))
}

// contextBar 把进度拆成实心填充和浅色轨道；▰/▱ 在不少字体里只有细轮廓，
// 换成 █/░ 后填充和剩余部分在视觉上才分得开。
func contextBar(filled, width int) (string, string) {
	filled = max(0, min(filled, width))
	return strings.Repeat("█", filled), strings.Repeat("░", width-filled)
}

// contextPercentText 避免把很小的占用四舍五入成 0%：
// 有 token 但不足 1% 时显示 <1%，10% 以下保留一位小数。
func contextPercentText(used int, pct float64) string {
	value := pct * 100
	switch {
	case used <= 0:
		return "0%"
	case value < 0.1:
		return "<0.1%"
	case value < 1:
		return fmt.Sprintf("%.1f%%", value)
	default:
		return fmt.Sprintf("%.0f%%", value)
	}
}

// contextBarStyle 按上下文占用做连续渐变：0% 绿 → 70% 黄 → 90% 红。
func contextBarStyle(theme Theme, pct float64) lipgloss.Style {
	switch {
	case pct <= 0:
		return theme.Green
	case pct < 0.7:
		return mixStyle(theme.Green, theme.Yellow, pct/0.7)
	case pct < 0.9:
		return mixStyle(theme.Yellow, theme.Red, (pct-0.7)/0.2)
	default:
		return theme.Red
	}
}

// mixStyle 在两个纯前景色样式之间按 t 线性插值。
func mixStyle(from, to lipgloss.Style, t float64) lipgloss.Style {
	fr, fg, fb := styleRGB(from)
	tr, tg, tb := styleRGB(to)
	mix := func(a, b float64) int {
		v := a + (b-a)*t
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return int(v + 0.5)
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", mix(fr, tr), mix(fg, tg), mix(fb, tb))))
}

func styleRGB(style lipgloss.Style) (float64, float64, float64) {
	c := style.GetForeground()
	if c == nil {
		return 255, 255, 255
	}
	r, g, b, _ := c.RGBA()
	return float64(r) / 257, float64(g) / 257, float64(b) / 257
}

func (m *Model) tokenSegments() (full, short, mini string) {
	usage := m.cfg.Agent.Usage()
	if usage.Input == 0 && usage.Output == 0 {
		return "", "", ""
	}
	in := formatTokens(usage.Input)
	out := formatTokens(usage.Output)
	short = m.theme.Dim.Render(fmt.Sprintf("%s%s %s%s", m.glyphs.Input, in, m.glyphs.Output, out))
	full = short
	if usage.CacheRead > 0 && usage.Input > 0 {
		uncached := usage.Input - usage.CacheRead
		if uncached < 0 {
			uncached = 0
		}
		rate := float64(usage.CacheRead) / float64(usage.Input) * 100
		hitStyle := m.theme.Green
		switch {
		case rate < 30:
			hitStyle = m.theme.Red
		case rate < 70:
			hitStyle = m.theme.Yellow
		}
		full = m.theme.Dim.Render(fmt.Sprintf("%s%s (%s %.0f%% · U %s R %s) %s%s",
			m.glyphs.Input, in, hitStyle.Render(m.glyphs.CacheHit), rate,
			formatTokens(uncached), formatTokens(usage.CacheRead), m.glyphs.Output, out))
	}
	mini = m.theme.Dim.Render(m.glyphs.Input + in)
	return full, short, mini
}

func (m *Model) costSegments() (full, short string) {
	usage := m.cfg.Agent.Usage()
	cost := m.costValue(usage)
	if cost <= 0 {
		return "", ""
	}
	formatted := formatCost(cost)
	return m.theme.Dim.Render(m.glyphs.Cost + " " + formatted), m.theme.Dim.Render(formatted)
}

func (m *Model) costValue(usage ai.Usage) float64 {
	price := m.cfg.Cost
	if price.Input == 0 && price.Output == 0 && price.CacheRead == 0 {
		return 0
	}
	uncached := usage.Input - usage.CacheRead
	if uncached < 0 {
		uncached = 0
	}
	return float64(uncached)/1e6*price.Input +
		float64(usage.CacheRead)/1e6*price.CacheRead +
		float64(usage.Output)/1e6*price.Output
}

func formatCost(value float64) string {
	if value < 0.01 {
		return "<$0.01"
	}
	if value < 1 {
		return fmt.Sprintf("$%.2f", value)
	}
	return fmt.Sprintf("$%.2f", value)
}

func joinSegments(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "  ")
}

func gitLabel(theme Theme, glyphs IconGlyphs, git string) string {
	if git == "" {
		return ""
	}
	return theme.Dim.Render(glyphs.Git + " " + git)
}

func fitRow(width int, attempts []rowAttempt) string {
	for _, attempt := range attempts {
		leftWidth := lipgloss.Width(attempt.left)
		rightWidth := lipgloss.Width(attempt.right)
		if leftWidth == 0 && rightWidth == 0 {
			continue
		}
		if leftWidth+rightWidth+2 <= width {
			return joinRow(width, attempt.left, attempt.right)
		}
	}
	last := attempts[len(attempts)-1]
	left := last.left
	if lipgloss.Width(left) > width {
		left = lipgloss.NewStyle().MaxWidth(width).Render(left)
	}
	return joinRow(width, left, "")
}

func joinRow(width int, left, right string) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func formatTokens(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 10000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	case n < 1000000:
		return fmt.Sprintf("%.0fk", float64(n)/1000)
	case n < 10000000:
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	default:
		return fmt.Sprintf("%.0fM", float64(n)/1000000)
	}
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
