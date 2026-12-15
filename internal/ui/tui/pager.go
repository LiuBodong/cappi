package tui

import (
	"strings"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type pagerCacheKey struct {
	version       int
	yOffset       int
	width, height int
}

// pager 是转写区的视口。内容由 refreshViewport 预先按宽度换好行，
// 滚动和渲染成本只跟可见行数有关，不再每帧扫描整段转写。
type pager struct {
	lines         []string
	width, height int
	yOffset       int
	version       int

	cacheKey   pagerCacheKey
	cache      string
	cacheValid bool
}

func newPager() pager { return pager{} }

func (p *pager) Width() int   { return p.width }
func (p *pager) Height() int  { return p.height }
func (p *pager) YOffset() int { return p.yOffset }

func (p *pager) SetWidth(w int) {
	if p.width == w {
		return
	}
	p.width = w
	p.version++
}

func (p *pager) SetHeight(h int) {
	if p.height == h {
		return
	}
	p.height = h
	p.version++
	p.clampOffset()
}

func (p *pager) SetContent(s string) {
	if s == "" {
		p.SetContentLines(nil)
		return
	}
	p.SetContentLines(strings.Split(s, "\n"))
}

func (p *pager) SetContentLines(lines []string) {
	p.lines = lines
	p.version++
	p.clampOffset()
}

func (p *pager) SetYOffset(n int) {
	p.yOffset = clampInt(n, 0, p.maxYOffset())
}

func (p *pager) AtTop() bool    { return p.yOffset <= 0 }
func (p *pager) AtBottom() bool { return p.yOffset >= p.maxYOffset() }

func (p *pager) GotoTop() {
	p.yOffset = 0
}

func (p *pager) GotoBottom() {
	p.yOffset = p.maxYOffset()
}

func (p *pager) PageDown() {
	if p.AtBottom() {
		return
	}
	p.scrollDown(p.height)
}

func (p *pager) PageUp() {
	if p.AtTop() {
		return
	}
	p.scrollUp(p.height)
}

func (p *pager) HalfPageDown() {
	if p.AtBottom() {
		return
	}
	p.scrollDown(p.height / 2)
}

func (p *pager) HalfPageUp() {
	if p.AtTop() {
		return
	}
	p.scrollUp(p.height / 2)
}

func (p *pager) ScrollDown(n int) { p.scrollDown(n) }
func (p *pager) ScrollUp(n int)   { p.scrollUp(n) }

func (p *pager) scrollDown(n int) {
	if n <= 0 || len(p.lines) == 0 || p.AtBottom() {
		return
	}
	p.SetYOffset(p.yOffset + n)
}

func (p *pager) scrollUp(n int) {
	if n <= 0 || len(p.lines) == 0 || p.AtTop() {
		return
	}
	p.SetYOffset(p.yOffset - n)
}

func (p *pager) maxYOffset() int {
	if p.height <= 0 {
		return 0
	}
	return max(0, len(p.lines)-p.height)
}

func (p *pager) clampOffset() {
	if p.yOffset > p.maxYOffset() {
		p.yOffset = p.maxYOffset()
	}
	if p.yOffset < 0 {
		p.yOffset = 0
	}
}

// Update 兼容 bubbles viewport 的调用方式，只处理页码滚动和滚轮。
func (p pager) Update(msg tea.Msg) (pager, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "pgdown", "space", "f":
			p.PageDown()
		case "pgup", "b":
			p.PageUp()
		case "ctrl+d", "d":
			p.HalfPageDown()
		case "ctrl+u", "u":
			p.HalfPageUp()
		case "down", "j":
			p.ScrollDown(1)
		case "up", "k":
			p.ScrollUp(1)
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelDown:
			p.ScrollDown(3)
		case tea.MouseWheelUp:
			p.ScrollUp(3)
		}
	}
	return p, nil
}

func (p *pager) View() string {
	if p.width <= 0 || p.height <= 0 {
		return ""
	}
	key := pagerCacheKey{version: p.version, yOffset: p.yOffset, width: p.width, height: p.height}
	if p.cacheValid && p.cacheKey == key {
		return p.cache
	}
	start := min(max(p.yOffset, 0), len(p.lines))
	end := min(start+p.height, len(p.lines))
	visible := p.lines[start:end]
	p.cache = lipgloss.NewStyle().Width(p.width).Height(p.height).Render(strings.Join(visible, "\n"))
	p.cacheKey = key
	p.cacheValid = true
	return p.cache
}
