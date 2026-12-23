package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveCheckpointEnabledPreservesOtherFields(t *testing.T) {
	home := t.TempDir()
	initial := `{"thinkingLevel":"high","customKeep":{"x":1},"checkpoint":{"enabled":true,"future":42}}`
	path := filepath.Join(home, "config.json")
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveCheckpointEnabled(home, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	var ckpt map[string]any
	_ = json.Unmarshal(raw["checkpoint"], &ckpt)
	if ckpt["enabled"] != false || ckpt["future"] != float64(42) {
		t.Fatalf("checkpoint object = %v", ckpt)
	}
	var custom map[string]int
	if err := json.Unmarshal(raw["customKeep"], &custom); err != nil || custom["x"] != 1 {
		t.Fatalf("unrelated field was not preserved: %s", raw["customKeep"])
	}
	t.Setenv("CAPPI_HOME", home)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Checkpoint.Enabled {
		t.Fatal("Load() should see checkpoint.enabled=false")
	}
	if cfg.ThinkingLevel != "high" {
		t.Fatalf("thinkingLevel = %q, want high", cfg.ThinkingLevel)
	}
}

func TestSaveCheckpointEnabledCreatesMissingConfigAndRejectsBadJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CAPPI_HOME", home)
	if err := SaveCheckpointEnabled(home, true); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil || !cfg.Checkpoint.Enabled {
		t.Fatalf("expected default config + checkpoint enabled, got %+v err=%v", cfg, err)
	}

	bad := []byte("{not valid json")
	path := filepath.Join(home, "config.json")
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveCheckpointEnabled(home, false); err == nil {
		t.Fatal("expected error on malformed config.json")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(bad) {
		t.Fatal("malformed config.json must not be overwritten on error")
	}
}
