package tui

import (
	"testing"
)

// 运行中的闪烁计时链只跟随当前 run；过期或空闲时停止。
func TestAnimTickFollowsRun(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.running = true
	m.runSeq = 7

	if _, cmd := m.Update(animTickMsg{run: 7}); cmd == nil {
		t.Fatal("active run should keep animating")
	}
	if _, cmd := m.Update(animTickMsg{run: 6}); cmd != nil {
		t.Fatal("stale anim tick should stop")
	}

	m.running = false
	if _, cmd := m.Update(animTickMsg{run: 7}); cmd != nil {
		t.Fatal("idle model should stop animating")
	}
}
