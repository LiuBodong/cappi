package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/config"
)

func TestModelNameInPromptSettingNotifiesCallback(t *testing.T) {
	var got config.TUIConfig
	m := testModel(t, Config{
		Cwd:  "/tmp",
		Home: t.TempDir(),
		OnSettingsChange: func(cfg config.TUIConfig) {
			got = cfg
		},
	})

	m.ui.ModelNameInPrompt = true
	m.saveSettings()
	if !got.ModelNameInPrompt {
		t.Fatal("OnSettingsChange should receive the updated setting")
	}
}

func checkpointRowSelectableIndex(m *Model) int {
	rows := m.settingsRows()
	for pos, idx := range selectableIndexes(rows) {
		if rows[idx].label == "自动记录文件快照" {
			return pos
		}
	}
	return -1
}

func TestCheckpointSettingToggleWritesConfigJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CAPPI_HOME", home)
	m := testModel(t, Config{
		Home:              home,
		CheckpointEnabled: true,
		SetCheckpointEnabled: func(enabled bool) error {
			return config.SaveCheckpointEnabled(home, enabled)
		},
	})
	m.openSettings()
	pos := checkpointRowSelectableIndex(m)
	if pos < 0 {
		t.Fatal("checkpoint toggle not found in general settings page")
	}
	m.settings.indexes[0] = pos

	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("non-tui toggle should not return a tea.Cmd")
	}
	if m.checkpointEnabled {
		t.Fatal("checkpoint toggle did not switch to false")
	}
	if _, err := os.Stat(filepath.Join(home, "tui.json")); !os.IsNotExist(err) {
		t.Fatal("toggling checkpoint must not write tui.json")
	}
	cfg, err := config.Load()
	if err != nil || cfg.Checkpoint.Enabled {
		t.Fatalf("config.json should have checkpoint.enabled=false, got %+v err=%v", cfg, err)
	}

	// 再切回开启。
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	cfg, _ = config.Load()
	if !m.checkpointEnabled || !cfg.Checkpoint.Enabled {
		t.Fatalf("second toggle should restore checkpoint.enabled=true: model=%v cfg=%v", m.checkpointEnabled, cfg.Checkpoint.Enabled)
	}
}

func TestCheckpointSettingFailureKeepsOldValue(t *testing.T) {
	m := testModel(t, Config{
		Home:              t.TempDir(),
		CheckpointEnabled: true,
		SetCheckpointEnabled: func(enabled bool) error {
			return errors.New("disk full")
		},
	})
	m.openSettings()
	m.settings.indexes[0] = checkpointRowSelectableIndex(m)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.checkpointEnabled {
		t.Fatal("failed save should keep checkpointEnabled=true")
	}
	if len(m.toasts) == 0 || !strings.Contains(m.toasts[len(m.toasts)-1].text, "disk full") {
		t.Fatalf("expected error toast on failed save, got %+v", m.toasts)
	}
}

func TestCheckpointSettingSyncsOnReload(t *testing.T) {
	m := testModel(t, Config{CheckpointEnabled: true})
	m.applyReload(ReloadResult{CheckpointEnabled: false, UI: m.ui})
	if m.checkpointEnabled {
		t.Fatal("applyReload should sync checkpointEnabled from reloaded config.json")
	}
}

func TestFooterSettingsDoNotExposeUnimplementedExtensionToggles(t *testing.T) {
	m := testModel(t, Config{})
	pages := m.settingPages()
	var labels []string
	for _, row := range pages[2].rows {
		labels = append(labels, row.label)
	}
	joined := strings.Join(labels, "|")
	if strings.Contains(joined, "扩展状态行") || strings.Contains(joined, "扩展片段") {
		t.Fatalf("no-op extension toggles should be removed from footer settings: %s", joined)
	}
}
