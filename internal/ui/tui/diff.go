package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/quick"
)

type diffLine struct {
	kind byte // ' ', '-', '+'
	text string
}

// diffPreviewMaxLines 是紧凑模式下 diff 预览的行数上限。
const diffPreviewMaxLines = 16

// diffPreviewLines 解析 edit/write 调用的参数并生成逐行 diff。
func diffPreviewLines(b *block) ([]diffLine, string) {
	if b.toolName != "edit" && b.toolName != "write" {
		return nil, ""
	}
	if len(b.toolRaw) == 0 {
		return nil, ""
	}
	var path string
	var lines []diffLine
	if b.toolName == "write" {
		var args struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if json.Unmarshal(b.toolRaw, &args) != nil {
			return nil, ""
		}
		path = args.Path
		for _, line := range splitContentLines(args.Content) {
			lines = append(lines, diffLine{kind: '+', text: line})
		}
	} else {
		var args struct {
			Path  string `json:"path"`
			Edits []struct {
				OldText string `json:"oldText"`
				NewText string `json:"newText"`
			} `json:"edits"`
		}
		if json.Unmarshal(b.toolRaw, &args) != nil {
			return nil, ""
		}
		path = args.Path
		for _, edit := range args.Edits {
			lines = append(lines, diffLines(edit.OldText, edit.NewText)...)
		}
	}
	return lines, path
}

func (m *Model) renderDiffPreview(b *block, width int) string {
	lines, path := diffPreviewLines(b)
	if len(lines) == 0 {
		return ""
	}

	limit := diffPreviewMaxLines
	if m.expanded || b.expanded {
		limit = 200
	}
	var out strings.Builder
	shown := 0
	for _, line := range lines {
		if shown >= limit {
			break
		}
		prefix := "    "
		style := m.theme.Dim
		switch line.kind {
		case '+':
			prefix = "  + "
			style = m.theme.Green
		case '-':
			prefix = "  - "
			style = m.theme.Red
		}
		text := truncate(line.text, max(8, width-8))
		if line.kind == '+' && path != "" {
			text = highlightCode(text, path, m.theme.Dark)
		}
		out.WriteString("\n")
		out.WriteString(style.Render(prefix) + text)
		shown++
	}
	if len(lines) > shown {
		out.WriteString("\n")
		out.WriteString(m.theme.Dim.Render(fmt.Sprintf("    … %d more diff lines · 点击或 ctrl+o 可展开", len(lines)-shown)))
	}
	return out.String()
}

func splitContentLines(text string) []string {
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// diffLines 用 LCS 做行级 diff；超长输入退化为整块替换。
func diffLines(oldText, newText string) []diffLine {
	oldLines := splitContentLines(oldText)
	newLines := splitContentLines(newText)
	if len(oldLines)*len(newLines) > 250000 {
		var out []diffLine
		for _, line := range oldLines {
			out = append(out, diffLine{kind: '-', text: line})
		}
		for _, line := range newLines {
			out = append(out, diffLine{kind: '+', text: line})
		}
		return out
	}

	n, m := len(oldLines), len(newLines)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []diffLine
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldLines[i] == newLines[j]:
			out = append(out, diffLine{kind: ' ', text: oldLines[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			out = append(out, diffLine{kind: '-', text: oldLines[i]})
			i++
		default:
			out = append(out, diffLine{kind: '+', text: newLines[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, diffLine{kind: '-', text: oldLines[i]})
	}
	for ; j < m; j++ {
		out = append(out, diffLine{kind: '+', text: newLines[j]})
	}
	return compactDiff(out)
}

// compactDiff 折叠连续未修改行，只保留变更附近的内容。
func compactDiff(lines []diffLine) []diffLine {
	if len(lines) <= 24 {
		return lines
	}
	var out []diffLine
	for i, line := range lines {
		if line.kind != ' ' {
			out = append(out, line)
			continue
		}
		if (i > 0 && lines[i-1].kind != ' ') || (i+1 < len(lines) && lines[i+1].kind != ' ') {
			out = append(out, line)
		}
	}
	return out
}

// highlightCode 用 chroma 给单行代码上色；找不到 lexer 时返回原文。
func highlightCode(line, path string, dark bool) string {
	lexer := lexers.Match(path)
	if lexer == nil {
		return line
	}
	style := "monokai"
	if !dark {
		style = "github"
	}
	var buf bytes.Buffer
	if err := quick.Highlight(&buf, line+"\n", lexer.Config().Name, "terminal16m", style); err != nil {
		return line
	}
	return strings.TrimRight(buf.String(), "\n")
}
