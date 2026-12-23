package tui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/tools"
)

func clipboardOutput(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

type clipboardImageMsg struct {
	data [][]byte
	err  error
}

func (m *Model) pasteImage() tea.Cmd {
	if m.running {
		m.addWarn("运行中不能粘贴图片，等本回合结束")
		return nil
	}
	if !m.cfg.SupportsImages {
		m.addWarn("当前模型不接受图片输入")
		return nil
	}
	return func() tea.Msg {
		data, err := readClipboardImage()
		return clipboardImageMsg{data: data, err: err}
	}
}

func (m *Model) handleClipboardImage(msg clipboardImageMsg) {
	if msg.err != nil {
		m.addWarn("粘贴图片: " + msg.err.Error())
		return
	}
	added, skipped := 0, 0
	var firstErr error
	for _, data := range msg.data {
		image, err := tools.LoadImageBytes(data)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			skipped++
			continue
		}
		m.pendingImages = append(m.pendingImages, image)
		added++
	}
	if added == 0 {
		if firstErr != nil {
			m.addError("粘贴图片: " + firstErr.Error())
		} else {
			m.addWarn("剪贴板里没有图片")
		}
		return
	}
	if skipped > 0 {
		m.addWarn(fmt.Sprintf("跳过 %d 个非图片文件", skipped))
	}
	m.layout()
}

func readClipboardImage() ([][]byte, error) {
	switch runtime.GOOS {
	case "darwin":
		data, err := readClipboardDarwin()
		if err != nil {
			return nil, err
		}
		return [][]byte{data}, nil
	default:
		return readClipboardLinux()
	}
}

func readClipboardLinux() ([][]byte, error) {
	if path, err := exec.LookPath("wl-paste"); err == nil {
		if images := waylandClipboardImages(path); len(images) > 0 {
			return images, nil
		}
	}
	if path, err := exec.LookPath("xclip"); err == nil {
		if images := xclipClipboardImages(path); len(images) > 0 {
			return images, nil
		}
	}
	return nil, fmt.Errorf("剪贴板里没有图片（需要 wl-paste 或 xclip）")
}

func waylandClipboardImages(path string) [][]byte {
	types, err := clipboardOutput(2*time.Second, path, "--list-types")
	if err != nil {
		return nil
	}
	for _, mime := range []string{"image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp"} {
		if !strings.Contains(string(types), mime) {
			continue
		}
		data, err := clipboardOutput(5*time.Second, path, "--no-newline", "--type", mime)
		if err == nil && len(data) > 0 {
			return [][]byte{data}
		}
	}
	if !strings.Contains(string(types), "text/uri-list") {
		return nil
	}
	raw, err := clipboardOutput(2*time.Second, path, "--no-newline", "--type", "text/uri-list")
	if err != nil {
		return nil
	}
	return readURIListFiles(raw)
}

func xclipClipboardImages(path string) [][]byte {
	data, err := clipboardOutput(5*time.Second, path, "-selection", "clipboard", "-t", "image/png", "-o")
	if err == nil && len(data) > 0 {
		return [][]byte{data}
	}
	raw, err := clipboardOutput(2*time.Second, path, "-selection", "clipboard", "-t", "text/uri-list", "-o")
	if err != nil {
		return nil
	}
	return readURIListFiles(raw)
}

// readURIListFiles 读取 text/uri-list 中列出的本地文件。
// 文件管理器复制图片文件时剪贴板里只有 file:// URI，没有图片数据，需要按路径读取。
func readURIListFiles(raw []byte) [][]byte {
	var files [][]byte
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") {
			continue
		}
		data, err := os.ReadFile(u.Path)
		if err != nil || len(data) == 0 {
			continue
		}
		files = append(files, data)
	}
	return files
}

func readClipboardDarwin() ([]byte, error) {
	if path, err := exec.LookPath("pngpaste"); err == nil {
		data, err := clipboardOutput(5*time.Second, path, "-")
		if err == nil && len(data) > 0 {
			return data, nil
		}
	}
	file, err := os.CreateTemp("", "cappi-paste-*.png")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	_ = file.Close()
	defer os.Remove(path)

	script := fmt.Sprintf(`set theFile to (open for access POSIX file "%s" with write permission)
set eof theFile to 0
try
	write (the clipboard as «class PNGf») to theFile
on error
	close access theFile
	error "clipboard has no PNG image"
end try
close access theFile`, path)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "osascript", "-e", script).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("剪贴板里没有图片")
	}
	return data, nil
}
