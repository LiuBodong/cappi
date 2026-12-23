package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type fileLockRef struct {
	mu   sync.Mutex
	refs int
}

var (
	fileLocksMu sync.Mutex
	fileLocks   = make(map[string]*fileLockRef)
)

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
// 用引用计数在无人持锁或排队时回收表项，避免 sync.Map 只增不减；
// 也不能解锁后直接 Delete，否则已排队和新来的 goroutine 会拿到两把不同的锁。
func lockFile(path string) func() {
	fileLocksMu.Lock()
	ref, ok := fileLocks[path]
	if !ok {
		ref = &fileLockRef{}
		fileLocks[path] = ref
	}
	ref.refs++
	fileLocksMu.Unlock()

	ref.mu.Lock()
	return func() {
		ref.mu.Unlock()
		fileLocksMu.Lock()
		ref.refs--
		if ref.refs == 0 {
			delete(fileLocks, path)
		}
		fileLocksMu.Unlock()
	}
}
