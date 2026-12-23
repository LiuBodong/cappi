package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/config"
)

type settingRowKind int

const (
	settingHeading settingRowKind = iota
	settingToggle
	settingChoice
)

type settingRow struct {
	kind    settingRowKind
	label   string
	desc    string
	getBool func() bool
	setBool func(bool)
	// onToggle 用于保存在 tui.json 之外的开关（如 config.json 的 checkpoint.enabled）；
	// 非空时由它自行持久化与报错，不再调用 saveSettings 写 tui.json。
	onToggle func(bool)
	getStr   func() string
	setStr   func(string)
	options  []string
}

type settingPage struct {
	title string
	rows  []settingRow
}

type settingsPanel struct {
	page    int
	indexes []int
}

func (m *Model) openSettings() {
	m.settings = &settingsPanel{indexes: make([]int, 4)}
	m.picker = nil
	m.layout()
}

func (m *Model) closeSettings() {
	m.settings = nil
	m.layout()
}

func (m *Model) settingPages() []settingPage {
	ui := &m.ui
	boolRow := func(label, desc string, get func() bool, set func(bool)) settingRow {
		return settingRow{kind: settingToggle, label: label, desc: desc, getBool: get, setBool: set}
	}
	choiceRow := func(label, desc string, get func() string, set func(string), options ...string) settingRow {
		return settingRow{kind: settingChoice, label: label, desc: desc, getStr: get, setStr: set, options: options}
	}
	segment := func(label string, get func() bool, set func(bool)) settingRow {
		return boolRow(label, "", get, set)
	}

	general := settingPage{title: "常规", rows: []settingRow{
		{kind: settingHeading, label: "界面"},
		boolRow("顶部信息栏", "显示 cappi 欢迎面板", func() bool { return ui.Header }, func(v bool) { ui.Header = v }),
		boolRow("内嵌底栏", "把两行底栏嵌进输入框上下边框", func() bool { return ui.InlineFooter }, func(v bool) { ui.InlineFooter = v }),
		choiceRow("光标样式", "需要终端支持光标形状", func() string { return ui.CursorStyle }, func(v string) { ui.CursorStyle = v }, "block", "bar", "underline"),
		{kind: settingHeading, label: "消息与工具"},
		boolRow("隐藏思考", "只显示思考尾部预览", func() bool { return ui.HideThinking }, func(v bool) { ui.HideThinking = v }),
		choiceRow("思考预览行数", "0 关闭，1 或 2 行", func() string { return fmt.Sprint(ui.ThinkingPeek.Lines) }, func(v string) {
			fmt.Sscanf(v, "%d", &ui.ThinkingPeek.Lines)
		}, "0", "1", "2"),
		choiceRow("工具视图", "compact 紧凑两行 / native 卡片", func() string { return ui.ToolView.Mode }, func(v string) { ui.ToolView.Mode = v }, "compact", "native"),
		boolRow("渲染公式", "LaTeX 排成 Unicode，关闭后显示源码", func() bool { return ui.RenderMath }, func(v bool) { ui.RenderMath = v }),
		boolRow("提示词包含模型名称", "在系统提示词中加入当前模型信息块", func() bool { return ui.ModelNameInPrompt }, func(v bool) { ui.ModelNameInPrompt = v }),
		{kind: settingHeading, label: "回退与文件"},
		{
			kind:    settingToggle,
			label:   "自动记录文件快照",
			desc:    "写入 config.json 并立即生效：在 git 仓库记录工作区快照，回退对话时可选择还原文件",
			getBool: func() bool { return m.checkpointEnabled },
			setBool: func(v bool) { m.checkpointEnabled = v },
			onToggle: func(next bool) {
				if m.cfg.SetCheckpointEnabled != nil {
					if err := m.cfg.SetCheckpointEnabled(next); err != nil {
						m.addError("文件快照设置保存失败: " + err.Error())
						return
					}
				}
				m.checkpointEnabled = next
			},
		},
	}}

	appearance := settingPage{title: "外观", rows: []settingRow{
		{kind: settingHeading, label: "图标"},
		choiceRow("图标模式", "auto 按终端环境自动选择", func() string { return ui.Icons.Mode }, func(v string) { ui.Icons.Mode = v }, "auto", "nerd", "unicode", "ascii"),
		{kind: settingHeading, label: "路径"},
		choiceRow("路径格式", "auto 自适应 / basename 仅目录名 / full 完整路径", func() string { return ui.FooterCwdFormat }, func(v string) { ui.FooterCwdFormat = v }, "auto", "basename", "full"),
	}}

	footer := settingPage{title: "底栏", rows: []settingRow{
		{kind: settingHeading, label: "位置与 Git"},
		segment("工作目录", func() bool { return ui.FooterSegments.Cwd }, func(v bool) { ui.FooterSegments.Cwd = v }),
		segment("主机名", func() bool { return ui.FooterSegments.Hostname }, func(v bool) { ui.FooterSegments.Hostname = v }),
		segment("会话名", func() bool { return ui.FooterSegments.SessionName }, func(v bool) { ui.FooterSegments.SessionName = v }),
		segment("Git 分支", func() bool { return ui.FooterSegments.GitBranch }, func(v bool) { ui.FooterSegments.GitBranch = v }),
		segment("Git 状态", func() bool { return ui.FooterSegments.GitStatus }, func(v bool) { ui.FooterSegments.GitStatus = v }),
		segment("Git 标签", func() bool { return ui.FooterSegments.GitCommit }, func(v bool) { ui.FooterSegments.GitCommit = v }),
		{kind: settingHeading, label: "运行环境与用量"},
		segment("运行时", func() bool { return ui.FooterSegments.Runtime }, func(v bool) { ui.FooterSegments.Runtime = v }),
		segment("上下文", func() bool { return ui.FooterSegments.Context }, func(v bool) { ui.FooterSegments.Context = v }),
		segment("上下文进度条", func() bool { return ui.FooterSegments.ContextBar }, func(v bool) { ui.FooterSegments.ContextBar = v }),
		segment("Token 统计", func() bool { return ui.FooterSegments.Tokens }, func(v bool) { ui.FooterSegments.Tokens = v }),
		segment("成本", func() bool { return ui.FooterSegments.Cost }, func(v bool) { ui.FooterSegments.Cost = v }),
		segment("实时速度", func() bool { return ui.FooterSegments.LiveTPS }, func(v bool) { ui.FooterSegments.LiveTPS = v }),
		{kind: settingHeading, label: "其他"},
		segment("扩展状态行", func() bool { return ui.FooterSegments.ExtensionStatuses }, func(v bool) { ui.FooterSegments.ExtensionStatuses = v }),
		segment("扩展片段", func() bool { return ui.FooterSegments.ExtensionSegments }, func(v bool) { ui.FooterSegments.ExtensionSegments = v }),
		segment("Provider 首字母大写", func() bool { return ui.FooterSegments.CapitalizeProviderName }, func(v bool) { ui.FooterSegments.CapitalizeProviderName = v }),
		segment("Nerd 图标后加空格", func() bool { return ui.FooterSegments.NerdIconSpacing }, func(v bool) { ui.FooterSegments.NerdIconSpacing = v }),
	}}

	telemetry := settingPage{title: "遥测", rows: []settingRow{
		{kind: settingHeading, label: "启用"},
		boolRow("回合遥测", "回合结束后追加一行统计", func() bool { return ui.Telemetry.Enabled }, func(v bool) { ui.Telemetry.Enabled = v }),
		{kind: settingHeading, label: "指标"},
		segment("每秒 token", func() bool { return ui.Telemetry.TPS }, func(v bool) { ui.Telemetry.TPS = v }),
		segment("首字延迟", func() bool { return ui.Telemetry.TTFT }, func(v bool) { ui.Telemetry.TTFT = v }),
		segment("总耗时", func() bool { return ui.Telemetry.Duration }, func(v bool) { ui.Telemetry.Duration = v }),
		segment("Token 数", func() bool { return ui.Telemetry.Tokens }, func(v bool) { ui.Telemetry.Tokens = v }),
		segment("流式停顿", func() bool { return ui.Telemetry.Stalls }, func(v bool) { ui.Telemetry.Stalls = v }),
		segment("成本", func() bool { return ui.Telemetry.Cost }, func(v bool) { ui.Telemetry.Cost = v }),
	}}

	return []settingPage{general, appearance, footer, telemetry}
}

func (m *Model) settingsRows() []settingRow {
	pages := m.settingPages()
	if m.settings.page >= len(pages) {
		m.settings.page = 0
	}
	return pages[m.settings.page].rows
}

func selectableIndexes(rows []settingRow) []int {
	var out []int
	for i, row := range rows {
		if row.kind != settingHeading {
			out = append(out, i)
		}
	}
	return out
}

func (m *Model) clampSettingsIndex() {
	rows := m.settingsRows()
	selectable := selectableIndexes(rows)
	if len(selectable) == 0 {
		m.settings.indexes[m.settings.page] = 0
		return
	}
	idx := m.settings.indexes[m.settings.page]
	if idx >= len(selectable) {
		idx = len(selectable) - 1
	}
	if idx < 0 {
		idx = 0
	}
	m.settings.indexes[m.settings.page] = idx
}

func (m *Model) currentSetting() *settingRow {
	rows := m.settingsRows()
	selectable := selectableIndexes(rows)
	if len(selectable) == 0 {
		return nil
	}
	m.clampSettingsIndex()
	return &rows[selectable[m.settings.indexes[m.settings.page]]]
}

func (m *Model) handleSettingsKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch key {
	case "esc", "ctrl+c", "q":
		m.closeSettings()
		return nil
	case "tab", "right", "l":
		m.settings.page = (m.settings.page + 1) % 4
		m.clampSettingsIndex()
		return nil
	case "shift+tab", "left", "h":
		m.settings.page = (m.settings.page + 3) % 4
		m.clampSettingsIndex()
		return nil
	case "up", "k", "pgup":
		if m.settings.indexes[m.settings.page] > 0 {
			m.settings.indexes[m.settings.page]--
		}
		return nil
	case "down", "j", "pgdown":
		m.settings.indexes[m.settings.page]++
		m.clampSettingsIndex()
		return nil
	case "enter", " ":
		row := m.currentSetting()
		if row == nil {
			return nil
		}
		switch row.kind {
		case settingToggle:
			if row.onToggle != nil {
				row.onToggle(!row.getBool())
				return nil
			}
			row.setBool(!row.getBool())
		case settingChoice:
			current := row.getStr()
			next := row.options[0]
			for i, option := range row.options {
				if option == current {
					next = row.options[(i+1)%len(row.options)]
					break
				}
			}
			row.setStr(next)
		}
		m.saveSettings()
		return nil
	}
	if text := msg.Key().Text; text == "+" || text == "-" {
		row := m.currentSetting()
		if row != nil && row.kind == settingChoice {
			current := row.getStr()
			for i, option := range row.options {
				if option == current && text == "+" {
					row.setStr(row.options[(i+1)%len(row.options)])
				} else if option == current && text == "-" {
					row.setStr(row.options[(i+len(row.options)-1)%len(row.options)])
				}
			}
			m.saveSettings()
		}
	}
	return nil
}

func (m *Model) saveSettings() {
	m.glyphs = resolveGlyphs(m.ui.Icons.Mode)
	m.hideThinking = m.ui.HideThinking
	// 思考块的渲染结果里带标记图标和预览行数，设置变了要丢掉缓存。
	m.invalidateThinkingRenders()
	m.layout()
	m.rebuildHistory()
	if m.cfg.Home == "" {
		return
	}
	if err := config.SaveTUI(m.cfg.Home, m.ui); err != nil {
		m.addError("settings: " + err.Error())
	}
	if m.cfg.OnSettingsChange != nil {
		m.cfg.OnSettingsChange(m.ui)
	}
}

func (m *Model) settingsView(height int) []string {
	pages := m.settingPages()
	rows := m.settingsRows()
	m.clampSettingsIndex()

	tabs := make([]string, len(pages))
	for i, page := range pages {
		if i == m.settings.page {
			tabs[i] = m.theme.SelectedBg.Inherit(m.theme.Text).Padding(0, 1).Render(page.title)
		} else {
			tabs[i] = m.theme.Dim.Render(" " + page.title + " ")
		}
	}
	var lines []string
	lines = append(lines, m.theme.Accent.Bold(true).Render("设置")+"  "+strings.Join(tabs, " "))
	lines = append(lines, m.theme.Dim.Render("Tab/←→ 翻页 · ↑↓ 选择 · Enter/Space 切换 · Esc 关闭"))

	selectable := selectableIndexes(rows)
	selectedRow := -1
	if len(selectable) > 0 {
		selectedRow = selectable[m.settings.indexes[m.settings.page]]
	}
	selectedLine := -1
	for i, row := range rows {
		switch row.kind {
		case settingHeading:
			lines = append(lines, "")
			lines = append(lines, m.theme.Dim.Bold(true).Render(row.label))
			continue
		}
		var marker, value string
		if row.kind == settingToggle {
			if row.getBool() {
				marker = m.theme.Green.Render("[x]")
			} else {
				marker = m.theme.Dim.Render("[ ]")
			}
		} else {
			value = " < " + row.getStr() + " >"
		}
		label := row.label + value
		indent := len(selectionPrefix(false))
		if marker != "" {
			indent += 4
		}
		if i == selectedRow {
			selectedLine = len(lines)
			line := selectionPrefix(true) + marker
			if marker != "" {
				line += " "
			}
			line += label
			lines = append(lines, m.theme.SelectedBg.Inherit(m.theme.Text).Width(m.contentWidth()).Render(line))
		} else {
			line := selectionPrefix(false) + marker
			if marker != "" {
				line += " "
			}
			line += m.theme.Text.Render(label)
			lines = append(lines, line)
		}
		if row.desc != "" && i == selectedRow {
			lines = append(lines, m.theme.Dim.Render(strings.Repeat(" ", indent)+row.desc))
		}
	}
	if len(lines) > height && height > 3 {
		start := 0
		if selectedLine >= height {
			start = selectedLine - height + 1
		}
		if start+height > len(lines) {
			start = len(lines) - height
		}
		if start < 0 {
			start = 0
		}
		lines = lines[start : start+height]
	}
	return lines
}
