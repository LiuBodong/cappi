package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// panel 画一个圆角框，title 嵌在上边框，hint 右对齐嵌在下边框。
func panel(title, hint string, lines []string, width int, border lipgloss.Style) []string {
	if width < 8 {
		width = 8
	}
	inner := width - 4

	top := "╭"
	if title != "" {
		titleWidth := lipgloss.Width(title)
		if dashes := width - 5 - titleWidth; dashes >= 1 {
			top += "─ " + title + " " + strings.Repeat("─", dashes)
		} else {
			top += strings.Repeat("─", width-2)
		}
	} else {
		top += strings.Repeat("─", width-2)
	}
	top += "╮"

	bottom := "╰"
	if hint != "" {
		hintWidth := lipgloss.Width(hint)
		if dashes := width - 2 - hintWidth - 2; dashes >= 1 {
			bottom += strings.Repeat("─", dashes) + " " + hint + " "
		} else {
			bottom += strings.Repeat("─", width-2)
		}
	} else {
		bottom += strings.Repeat("─", width-2)
	}
	bottom += "╯"

	out := make([]string, 0, len(lines)+2)
	out = append(out, border.Render(top))
	for _, line := range lines {
		out = append(out, border.Render("│ ")+padWidth(line, inner)+border.Render(" │"))
	}
	out = append(out, border.Render(bottom))
	return out
}

// inlinePanel 把底栏两行画进输入框上下边框。
func inlinePanel(top, bottom string, lines []string, width int, border lipgloss.Style) []string {
	if width < 8 {
		width = 8
	}
	inner := width - 4
	out := make([]string, 0, len(lines)+2)
	out = append(out, border.Render("╭")+top+border.Render("╮"))
	for _, line := range lines {
		out = append(out, border.Render("│ ")+padWidth(line, inner)+border.Render(" │"))
	}
	out = append(out, border.Render("╰")+bottom+border.Render("╯"))
	return out
}

func padWidth(line string, width int) string {
	if lipgloss.Width(line) > width {
		line = lipgloss.NewStyle().MaxWidth(width).Render(line)
	}
	if pad := width - lipgloss.Width(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	return line
}
