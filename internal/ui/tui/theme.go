package tui

import "charm.land/lipgloss/v2"

// Theme 是 pi 风格的终端配色，深色为默认。
type Theme struct {
	Dark bool

	Text   lipgloss.Style
	Muted  lipgloss.Style
	Dim    lipgloss.Style
	Accent lipgloss.Style
	Blue   lipgloss.Style
	Green  lipgloss.Style
	Red    lipgloss.Style
	Yellow lipgloss.Style
	Bold   lipgloss.Style

	UserBg        lipgloss.Style
	ToolPendingBg lipgloss.Style
	ToolSuccessBg lipgloss.Style
	ToolErrorBg   lipgloss.Style
	SelectedBg    lipgloss.Style

	Header    lipgloss.Style
	StatusBar lipgloss.Style
	Border    lipgloss.Style
}

func themeFor(dark bool) Theme {
	if dark {
		return Theme{
			Dark:   true,
			Text:   lipgloss.NewStyle().Foreground(lipgloss.Color("#d8d9e0")),
			Muted:  lipgloss.NewStyle().Foreground(lipgloss.Color("#9ea3b2")),
			Dim:    lipgloss.NewStyle().Foreground(lipgloss.Color("#6f7482")),
			Accent: lipgloss.NewStyle().Foreground(lipgloss.Color("#c69ae8")),
			Blue:   lipgloss.NewStyle().Foreground(lipgloss.Color("#7db8e8")),
			Green:  lipgloss.NewStyle().Foreground(lipgloss.Color("#7ed0a8")),
			Red:    lipgloss.NewStyle().Foreground(lipgloss.Color("#e88c7d")),
			Yellow: lipgloss.NewStyle().Foreground(lipgloss.Color("#d6df7e")),
			Bold:   lipgloss.NewStyle().Bold(true),

			UserBg:        lipgloss.NewStyle().Background(lipgloss.Color("#2c3a5c")),
			ToolPendingBg: lipgloss.NewStyle().Background(lipgloss.Color("#33353f")),
			ToolSuccessBg: lipgloss.NewStyle().Background(lipgloss.Color("#21453a")),
			ToolErrorBg:   lipgloss.NewStyle().Background(lipgloss.Color("#46292a")),
			SelectedBg:    lipgloss.NewStyle().Background(lipgloss.Color("#2c3a5c")),

			Header:    lipgloss.NewStyle().Foreground(lipgloss.Color("#c69ae8")).Bold(true),
			StatusBar: lipgloss.NewStyle().Foreground(lipgloss.Color("#9ea3b2")),
			Border:    lipgloss.NewStyle().Foreground(lipgloss.Color("#565b6b")),
		}
	}
	return Theme{
		Dark:   false,
		Text:   lipgloss.NewStyle().Foreground(lipgloss.Color("#2b2d33")),
		Muted:  lipgloss.NewStyle().Foreground(lipgloss.Color("#5c6170")),
		Dim:    lipgloss.NewStyle().Foreground(lipgloss.Color("#8a8f9c")),
		Accent: lipgloss.NewStyle().Foreground(lipgloss.Color("#8a4dab")),
		Blue:   lipgloss.NewStyle().Foreground(lipgloss.Color("#2b5fa8")),
		Green:  lipgloss.NewStyle().Foreground(lipgloss.Color("#1f7a54")),
		Red:    lipgloss.NewStyle().Foreground(lipgloss.Color("#b3402f")),
		Yellow: lipgloss.NewStyle().Foreground(lipgloss.Color("#8a7a12")),
		Bold:   lipgloss.NewStyle().Bold(true),

		UserBg:        lipgloss.NewStyle().Background(lipgloss.Color("#dbe4f5")),
		ToolPendingBg: lipgloss.NewStyle().Background(lipgloss.Color("#e8e9ee")),
		ToolSuccessBg: lipgloss.NewStyle().Background(lipgloss.Color("#d8efe2")),
		ToolErrorBg:   lipgloss.NewStyle().Background(lipgloss.Color("#f3ddd9")),
		SelectedBg:    lipgloss.NewStyle().Background(lipgloss.Color("#dbe4f5")),

		Header:    lipgloss.NewStyle().Foreground(lipgloss.Color("#8a4dab")).Bold(true),
		StatusBar: lipgloss.NewStyle().Foreground(lipgloss.Color("#5c6170")),
		Border:    lipgloss.NewStyle().Foreground(lipgloss.Color("#a6aab6")),
	}
}
