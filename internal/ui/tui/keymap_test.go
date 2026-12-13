package tui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKeymapDefaults(t *testing.T) {
	k := DefaultKeymap()
	if action, ok := k.Action("alt+enter"); !ok || action != ActionFollowUp {
		t.Fatalf("alt+enter = %s %v", action, ok)
	}
	if action, ok := k.Action("ctrl+shift+p"); !ok || action != ActionModelPrev {
		t.Fatalf("ctrl+shift+p = %s %v", action, ok)
	}
	if keys := k.Keys(ActionNewline); len(keys) != 2 {
		t.Fatalf("newline keys = %v", keys)
	}
}

func TestKeymapOverrideAndDisable(t *testing.T) {
	dir := t.TempDir()
	data := `{
  "send": "ctrl+enter",
  "history_prev": [],
  "model_next": ["shift+ctrl+p", "alt+n"]
}`
	if err := os.WriteFile(filepath.Join(dir, "keybindings.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	k, warnings := LoadKeymap(dir)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if action, ok := k.Action("ctrl+enter"); !ok || action != ActionSend {
		t.Fatalf("ctrl+enter = %s %v", action, ok)
	}
	if action, ok := k.Action("enter"); ok && action == ActionSend {
		t.Fatal("default send binding should be replaced")
	}
	if _, ok := k.Action("ctrl+up"); ok {
		t.Fatal("disabled history_prev should not bind")
	}
	if action, ok := k.Action("ctrl+shift+p"); !ok || action != ActionModelNext {
		t.Fatalf("shifted binding = %s %v", action, ok)
	}
}

func TestKeymapUnknownAction(t *testing.T) {
	dir := t.TempDir()
	data := `{"nonsense": "ctrl+q"}`
	if err := os.WriteFile(filepath.Join(dir, "keybindings.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	_, warnings := LoadKeymap(dir)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v", warnings)
	}
}
