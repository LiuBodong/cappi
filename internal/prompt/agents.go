package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/LiuBodong/cappi/internal/config"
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

// LoadAgents 收集全局和项目的 AGENTS.md，返回顺序为全局在前、根目录到 cwd 在后。
// 全局位置是 ~/.agents/AGENTS.md 和 cappi 配置目录下的 AGENTS.md
// （~/.cappi/AGENTS.md，设置 CAPPI_HOME 后为 $CAPPI_HOME/AGENTS.md）。
func LoadAgents(cwd string) ([]ProjectInstructions, []string) {
	userHome, _ := os.UserHomeDir()
	cappiHome, _ := config.Home()
	return loadAgents(cwd, userHome, cappiHome)
}

func loadAgents(cwd, userHome, cappiHome string) ([]ProjectInstructions, []string) {
	var paths []string
	seen := map[string]bool{}
	addPath := func(path string) {
		if path == "" {
			return
		}
		path = filepath.Clean(path)
		if seen[path] {
			return
		}
		seen[path] = true
		paths = append(paths, path)
	}

	if userHome != "" {
		addPath(filepath.Join(userHome, ".agents", "AGENTS.md"))
	}
	if cappiHome != "" {
		addPath(filepath.Join(cappiHome, "AGENTS.md"))
	}
	dir := cwd
	var dirs []string
	for {
		dirs = append(dirs, dir)
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		addPath(filepath.Join(dirs[i], "AGENTS.md"))
	}

	var instructions []ProjectInstructions
	var warnings []string
	total := 0
	for _, path := range paths {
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
