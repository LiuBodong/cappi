package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/config"
	"github.com/LiuBodong/cappi/internal/mcp"
	"github.com/LiuBodong/cappi/internal/prompt"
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
		before := m.editor.Value()
		var cmd tea.Cmd
		m.editor, cmd = m.editor.Update(msg)
		if m.editor.Value() != before {
			m.paletteIndex = 0
			m.shell.completion = shellCompletion{}
		}
		// 粘贴会改变输入框行数，必须重新布局，否则下方区域会被挤出屏幕。
		m.layout()
		return m, cmd

	case tea.MouseWheelMsg:
		return m, m.handleMouseWheel(msg)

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
