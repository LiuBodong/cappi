package tui

import (
	"testing"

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
