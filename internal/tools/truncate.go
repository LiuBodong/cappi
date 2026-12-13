package tools

import (
	"strings"
	"unicode/utf8"
)

const (
	MaxLines = 2000
	MaxBytes = 50 * 1024
)

type Limit struct {
	Content     string
	OutputLines int
	Truncated   bool
	By          string
}

// LimitText 按行和字节双上限截断文本，先到先算。
func LimitText(s string) Limit {
	lines := splitLines(s)
	out := lines
	by := ""
	if len(out) > MaxLines {
		out = out[:MaxLines]
		by = "lines"
	}
	content := strings.Join(out, "\n")
	if len(content) > MaxBytes {
		content = truncateBytes(content, MaxBytes)
		by = "bytes"
		out = splitLines(content)
	}
	return Limit{Content: content, OutputLines: len(out), Truncated: by != "", By: by}
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
