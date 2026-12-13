package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	MaxAgentFileBytes  = 32 * 1024
	MaxAgentTotalBytes = 64 * 1024
)

type ProjectInstructions struct {
	Path      string
	Content   string
	Truncated bool
}

// LoadAgents 从 cwd 向上收集每一层的 AGENTS.md，返回顺序是根目录到 cwd。
func LoadAgents(cwd string) ([]ProjectInstructions, []string) {
	var dirs []string
	dir := cwd
	for {
		dirs = append(dirs, dir)
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	var instructions []ProjectInstructions
	var warnings []string
	total := 0
	for i := len(dirs) - 1; i >= 0; i-- {
		path := filepath.Join(dirs[i], "AGENTS.md")
		data, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				warnings = append(warnings, fmt.Sprintf("%s: %v", path, err))
			}
			continue
		}
		content := string(data)
		if strings.TrimSpace(content) == "" {
			continue
		}

		truncated := false
		if len(content) > MaxAgentFileBytes {
			content = truncateUTF8(content, MaxAgentFileBytes)
			truncated = true
		}
		remaining := MaxAgentTotalBytes - total
		if remaining <= 0 {
			warnings = append(warnings, fmt.Sprintf("%s: skipped, total limit reached", path))
			break
		}
		if len(content) > remaining {
			content = truncateUTF8(content, remaining)
			truncated = true
		}
		if truncated {
			content += "\n[truncated]"
		}

		instructions = append(instructions, ProjectInstructions{
			Path:      path,
			Content:   content,
			Truncated: truncated,
		})
		total += len(content)
		if truncated && total >= MaxAgentTotalBytes {
			break
		}
	}
	return instructions, warnings
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
