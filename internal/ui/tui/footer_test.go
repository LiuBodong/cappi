package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/LiuBodong/cappi/internal/mcp"
	"github.com/LiuBodong/cappi/internal/prompt"
)

func TestFooterRows(t *testing.T) {
	m := testModel(t, Config{
		Model:         "qwen",
		Cwd:           "/data/Code/Go/cappi",
		Home:          "/home/user",
		ContextWindow: 100000,
	})
	m.width = 90
	m.project = projectState{
		Git:     &gitState{Branch: "main", Staged: 1, Modified: 2, Untracked: 3, Ahead: 1, Behind: 2},
		Runtime: "Go 1.26",
	}

	row1 := m.footerRow1(90)
	row2 := m.footerRow2(90)
	for i, row := range []string{row1, row2} {
		if got := lipgloss.Width(row); got != 90 {
			t.Fatalf("row %d width = %d, want 90:\n%s", i+1, got, stripANSI(row))
		}
	}
	plain1 := stripANSI(row1)
	for _, want := range []string{"main", "+1", "!2", "?3", "↑1↓2", "0%"} {
		if !strings.Contains(plain1, want) {
			t.Fatalf("row1 missing %q:\n%s", want, plain1)
		}
	}
	plain2 := stripANSI(row2)
	for _, want := range []string{"Go 1.26", "qwen", "off"} {
		if !strings.Contains(plain2, want) {
			t.Fatalf("row2 missing %q:\n%s", want, plain2)
		}
	}

	narrow := stripANSI(m.footerRow2(24))
	if strings.Contains(narrow, "Go 1.26") {
		t.Fatalf("narrow row2 should drop runtime:\n%s", narrow)
	}
	if got := lipgloss.Width(m.footerRow2(24)); got != 24 {
		t.Fatalf("narrow row2 width = %d:\n%s", got, narrow)
	}
}

func TestWelcomePanel(t *testing.T) {
	m := testModel(t, Config{
		Version: "0.1.0",
		Model:   "qwen",
		Cwd:     "/data/Code/Go/cappi",
		Home:    "/home/user",
		Skills:  []prompt.Skill{{Name: "pdf-tools", Description: "PDF helper."}},
		Agents:  []prompt.ProjectInstructions{{Path: "/data/Code/Go/cappi/AGENTS.md"}},
	})
	m.width = 80

	lines := strings.Split(m.renderWelcome(80), "\n")
	plain := stripANSI(strings.Join(lines, "\n"))
	for _, want := range []string{"cappi 0.1.0", "qwen", "Commands", "/help", "[AGENTS.md]", "[Skills]", "pdf-tools"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("welcome missing %q:\n%s", want, plain)
		}
	}
	for i, line := range lines {
		if got := lipgloss.Width(line); got != 80 {
			t.Fatalf("line %d width = %d:\n%s", i, got, stripANSI(line))
		}
	}
}

func TestWelcomePanelListsAgents(t *testing.T) {
	m := testModel(t, Config{
		Version:  "0.1.0",
		Cwd:      "/data/Code/Go/cappi",
		UserHome: "/home/user",
		Agents: []prompt.ProjectInstructions{
			{Path: "/home/user/.agents/AGENTS.md"},
			{Path: "/home/user/.cappi/AGENTS.md", Truncated: true},
			{Path: "/data/Code/Go/cappi/AGENTS.md"},
			{Path: "/tmp/AGENTS.md"},
			{Path: "/tmp/extra/AGENTS.md"},
		},
	})
	m.width = 80

	plain := stripANSI(m.renderWelcome(80))
	for _, want := range []string{
		"[AGENTS.md]",
		"~/.agents/AGENTS.md",
		"~/.cappi/AGENTS.md (truncated)",
		"/data/Code/Go/cappi/AGENTS.md",
		"/tmp/AGENTS.md",
		"+1 more",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("welcome missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "/tmp/extra/AGENTS.md") {
		t.Fatalf("welcome should cap the agent list:\n%s", plain)
	}
}

func TestWelcomePanelListsSkills(t *testing.T) {
	m := testModel(t, Config{
		Version: "0.1.0",
		Cwd:     "/data/Code/Go/cappi",
		Skills: []prompt.Skill{
			{Name: "pdf-tools", Description: "PDF helper."},
			{Name: "web-search", Description: "Search."},
		},
	})
	m.width = 80

	plain := stripANSI(m.renderWelcome(80))
	lines := strings.Split(plain, "\n")
	foundSkills := false
	skillLines := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "│"))
		trimmed = strings.TrimSpace(strings.TrimSuffix(trimmed, "│"))
		if trimmed == "[Skills]" {
			foundSkills = true
			continue
		}
		if foundSkills && (trimmed == "pdf-tools" || trimmed == "web-search") {
			skillLines++
		}
	}
	if !foundSkills || skillLines != 2 {
		t.Fatalf("skills should be listed one per line:\n%s", plain)
	}
	if strings.Contains(plain, "pdf-tools, web-search") {
		t.Fatalf("skills should not be on one line:\n%s", plain)
	}
}

func TestWelcomePanelListsMCP(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	path := mcp.Path(home, cwd, true)
	disabled := false
	if err := mcp.SaveServer(path, "disabled-one", &mcp.ServerConfig{Command: filepath.Join(cwd, "missing"), Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if err := mcp.SaveServer(path, "failed-one", &mcp.ServerConfig{Command: filepath.Join(cwd, "missing")}); err != nil {
		t.Fatal(err)
	}
	r := mcp.Open(t.Context(), home, cwd, "test", false)
	defer r.Close()
	m := testModel(t, Config{Version: "0.1.0", Cwd: cwd, MCP: r})
	m.width = 80

	plain := stripANSI(m.renderWelcome(80))
	for _, want := range []string{"[MCP]", "disabled-one  disabled", "failed-one  failed"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("welcome missing %q:\n%s", want, plain)
		}
	}
	for i, line := range strings.Split(m.renderWelcome(80), "\n") {
		if got := lipgloss.Width(line); got != 80 {
			t.Fatalf("line %d width = %d:\n%s", i, got, stripANSI(line))
		}
	}
}

func TestFormatTokens(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "0"},
		{999, "999"},
		{1500, "1.5k"},
		{23000, "23k"},
		{250000, "250k"},
		{1200000, "1.2M"},
	}
	for _, tc := range cases {
		if got := formatTokens(tc.in); got != tc.want {
			t.Fatalf("formatTokens(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEstimateTokens(t *testing.T) {
	if got := estimateTokens(""); got != 0 {
		t.Fatalf("empty = %v", got)
	}
	if got := estimateTokens("你好世界"); got != 4 {
		t.Fatalf("cjk = %v, want 4", got)
	}
	if got := estimateTokens("abcd"); got != 1 {
		t.Fatalf("latin = %v, want 1", got)
	}
}

func TestContextBarUsesSolidBlocks(t *testing.T) {
	cases := []struct {
		filled     int
		wantFilled string
		wantEmpty  string
	}{
		{0, "", "░░░░░░░░"},
		{4, "████", "░░░░"},
		{8, "████████", ""},
		{12, "████████", ""},
	}
	for _, tc := range cases {
		filled, empty := contextBar(tc.filled, 8)
		if filled != tc.wantFilled || empty != tc.wantEmpty {
			t.Fatalf("contextBar(%d) = %q + %q, want %q + %q", tc.filled, filled, empty, tc.wantFilled, tc.wantEmpty)
		}
	}
}

func TestContextBarColorThresholds(t *testing.T) {
	theme := themeFor(true)
	cases := []struct {
		pct  float64
		want lipgloss.Style
	}{
		{0, theme.Green},
		{0.7, theme.Yellow},
		{0.9, theme.Red},
		{1, theme.Red},
	}
	for _, tc := range cases {
		if got, want := contextBarStyle(theme, tc.pct).Render("x"), tc.want.Render("x"); got != want {
			t.Fatalf("pct %.2f style = %q, want %q", tc.pct, got, want)
		}
	}
	// 两个锚点之间是插值色，不再等于任何一端的固定色。
	for _, tc := range []struct {
		pct      float64
		from, to lipgloss.Style
	}{
		{0.35, theme.Green, theme.Yellow},
		{0.8, theme.Yellow, theme.Red},
	} {
		got := contextBarStyle(theme, tc.pct).Render("x")
		if got == tc.from.Render("x") || got == tc.to.Render("x") {
			t.Fatalf("pct %.2f should be an interpolated color", tc.pct)
		}
	}
}

func TestContextPercentText(t *testing.T) {
	cases := []struct {
		used int
		pct  float64
		want string
	}{
		{0, 0, "0%"},
		{100, 0.0004, "<0.1%"},
		{1000, 0.005, "0.5%"},
		{5000, 0.05, "5%"},
		{50000, 0.5, "50%"},
	}
	for _, tc := range cases {
		if got := contextPercentText(tc.used, tc.pct); got != tc.want {
			t.Fatalf("used=%d pct=%.4f -> %q, want %q", tc.used, tc.pct, got, tc.want)
		}
	}
}
