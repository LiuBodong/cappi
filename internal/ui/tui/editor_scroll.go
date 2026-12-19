package tui

import (
	"reflect"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	"charm.land/bubbletea/v2"
)

const editorWheelDelta = 3

// editorPanelPoint 判断屏幕坐标是否落在输入框面板内。
func (m *Model) editorPanelPoint(x, y int) bool {
	if m.width <= 0 || m.height <= 0 || x < 0 || x >= m.width {
		return false
	}
	headerRows := 0
	if m.ui.Header {
		headerRows = 1
	}
	top := headerRows + m.viewport.Height()
	height := m.editor.Height()
	if height < 1 {
		height = 1
	}
	bottom := top + 1 + len(m.editorAboveContent()) + height
	return y >= top && y <= bottom
}

// editorViewport 取出 textarea 内部的 viewport，用于在不移动光标的情况下滚动输入框。
// bubbles v2.2.2 没有导出仅滚动的 API，只能通过反射读取私有的 viewport 指针。
func editorViewport(m *textarea.Model) *viewport.Model {
	field := reflect.ValueOf(m).Elem().FieldByName("viewport")
	if !field.IsValid() || field.Kind() != reflect.Ptr || field.IsNil() {
		return nil
	}
	return (*viewport.Model)(field.UnsafePointer())
}

func (m *Model) scrollEditor(delta int) {
	vp := editorViewport(&m.editor)
	if vp == nil || delta == 0 {
		return
	}
	if delta < 0 {
		vp.ScrollUp(-delta)
	} else {
		vp.ScrollDown(delta)
	}
}

func (m *Model) handleMouseWheel(msg tea.MouseWheelMsg) tea.Cmd {
	m.quitConfirmUntil = time.Time{}
	if m.settings != nil {
		return nil
	}
	if m.tree == nil && m.picker == nil && m.prompt == nil && m.editorPanelPoint(msg.X, msg.Y) {
		switch msg.Button {
		case tea.MouseWheelUp:
			m.scrollEditor(-editorWheelDelta)
		case tea.MouseWheelDown:
			m.scrollEditor(editorWheelDelta)
		}
		return nil
	}
	if m.selection.active && !m.selection.dragging {
		m.selection = selectionState{}
		m.refreshViewport()
	}
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return cmd
}
