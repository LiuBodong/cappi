package tui

import (
	"os"
	"os/exec"
	"strings"

	"charm.land/bubbletea/v2"
)

type externalEditorMsg struct {
	path string
	err  error
}

func (m *Model) externalEditor() tea.Cmd {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "nano"
	}
	file, err := os.CreateTemp("", "cappi-input-*.md")
	if err != nil {
		m.addError("editor: " + err.Error())
		return nil
	}
	path := file.Name()
	if _, err := file.WriteString(m.editor.Value()); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		m.addError("editor: " + err.Error())
		return nil
	}
	_ = file.Close()

	parts := strings.Fields(editor)
	if len(parts) == 0 {
		parts = []string{"nano"}
	}
	cmd := exec.Command(parts[0], append(parts[1:], path)...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return externalEditorMsg{path: path, err: err}
	})
}

func (m *Model) handleExternalEditor(msg externalEditorMsg) {
	defer os.Remove(msg.path)
	if msg.err != nil {
		m.addError("editor: " + msg.err.Error())
		return
	}
	data, err := os.ReadFile(msg.path)
	if err != nil {
		m.addError("editor: " + err.Error())
		return
	}
	value := strings.TrimRight(string(data), "\n")
	if value == "" {
		return
	}
	m.editor.SetValue(value)
	m.editor.MoveToEnd()
	m.paletteIndex = 0
	m.layout()
}
