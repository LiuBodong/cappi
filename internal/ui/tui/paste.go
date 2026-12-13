package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"cappi/internal/tools"
)

func clipboardOutput(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

type clipboardImageMsg struct {
	data []byte
	err  error
}

func (m *Model) pasteImage() tea.Cmd {
	if m.running {
		m.addNotice("运行中不能粘贴图片，等本回合结束")
		return nil
	}
	if !m.cfg.SupportsImages {
		m.addNotice("当前模型不接受图片输入")
		return nil
	}
	return func() tea.Msg {
		data, err := readClipboardImage()
		return clipboardImageMsg{data: data, err: err}
	}
}

func (m *Model) handleClipboardImage(msg clipboardImageMsg) {
	if msg.err != nil {
		m.addNotice("粘贴图片: " + msg.err.Error())
		return
	}
	image, err := tools.LoadImageBytes(msg.data)
	if err != nil {
		m.addError("粘贴图片: " + err.Error())
		return
	}
	m.pendingImages = append(m.pendingImages, image)
	m.layout()
}

func readClipboardImage() ([]byte, error) {
	switch runtime.GOOS {
	case "darwin":
		return readClipboardDarwin()
	default:
		return readClipboardLinux()
	}
}

func readClipboardLinux() ([]byte, error) {
	if path, err := exec.LookPath("wl-paste"); err == nil {
		if data, err := readWaylandClipboard(path); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	if path, err := exec.LookPath("xclip"); err == nil {
		data, err := clipboardOutput(5*time.Second, path, "-selection", "clipboard", "-t", "image/png", "-o")
		if err == nil && len(data) > 0 {
			return data, nil
		}
	}
	return nil, fmt.Errorf("剪贴板里没有图片（需要 wl-paste 或 xclip）")
}

func readWaylandClipboard(path string) ([]byte, error) {
	types, err := clipboardOutput(2*time.Second, path, "--list-types")
	if err != nil {
		return nil, err
	}
	for _, mime := range []string{"image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp"} {
		if !strings.Contains(string(types), mime) {
			continue
		}
		data, err := clipboardOutput(5*time.Second, path, "--no-newline", "--type", mime)
		if err == nil && len(data) > 0 {
			return data, nil
		}
	}
	return nil, fmt.Errorf("剪贴板里没有图片")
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
