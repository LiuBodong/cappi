package tui

import (
	"strings"

	"charm.land/glamour/v2"
)

// renderMarkdown 把助手回复渲染成带样式的终端文本，失败时回退原文。
func renderMarkdown(text string, width int, dark bool) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if width < 20 {
		width = 20
	}
	style := "dark"
	if !dark {
		style = "light"
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle(style),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return text
	}
	out, err := renderer.Render(text)
	if err != nil {
		return text
	}
	return strings.TrimRight(out, "\n")
}
