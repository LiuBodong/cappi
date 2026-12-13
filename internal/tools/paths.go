package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var fileLocks sync.Map

func Resolve(cwd, path string) (string, error) {
	if path == "" {
		return "", errors.New("path is required")
	}
	if strings.HasPrefix(path, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[1:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	return filepath.Abs(path)
}

// lockFile 保证同一文件的 edit/write 不交叉；不同文件完全并行。
func lockFile(path string) func() {
	value, _ := fileLocks.LoadOrStore(path, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
