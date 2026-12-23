package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadTUIDefaults(t *testing.T) {
	dir := t.TempDir()
	cfg, warnings := LoadTUI(dir)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if cfg.ToolView.Mode != "compact" || cfg.ThinkingPeek.Lines != 1 || !cfg.FooterSegments.Cwd {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if !cfg.RenderMath {
		t.Fatal("renderMath should default to true")
	}
}

func TestLoadTUIPartialOverride(t *testing.T) {
	dir := t.TempDir()
	data := `{"inlineFooter": true, "renderMath": false, "footerSegments": {"hostname": true}, "thinkingPeek": {"lines": 2}}`
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, warnings := LoadTUI(dir)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if !cfg.InlineFooter || !cfg.FooterSegments.Hostname {
		t.Fatalf("override lost: %+v", cfg)
	}
	if cfg.ThinkingPeek.Lines != 2 {
		t.Fatalf("lines = %d", cfg.ThinkingPeek.Lines)
	}
	if cfg.RenderMath {
		t.Fatal("renderMath override lost")
	}
	if !cfg.FooterSegments.GitBranch {
		t.Fatal("omitted nested field should keep default")
	}
}

func TestLoadTUITypeErrorFallsBack(t *testing.T) {
	dir := t.TempDir()
	data := `{"inlineFooter": "yes", "icons": {"mode": "nerd"}}`
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, warnings := LoadTUI(dir)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v", warnings)
	}
	if cfg.InlineFooter {
		t.Fatal("invalid bool should fall back to default")
	}
	if cfg.Icons.Mode != "nerd" {
		t.Fatalf("valid field lost: %+v", cfg.Icons)
	}
}

func TestLoadTUIModelNameInPrompt(t *testing.T) {
	dir := t.TempDir()
	if cfg, _ := LoadTUI(dir); cfg.ModelNameInPrompt {
		t.Fatal("modelNameInPrompt should default to false")
	}
	data := `{"modelNameInPrompt": true}`
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, warnings := LoadTUI(dir)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if !cfg.ModelNameInPrompt {
		t.Fatal("modelNameInPrompt override lost")
	}
}

func TestSaveTUIRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultTUIConfig()
	cfg.InlineFooter = true
	cfg.ToolView.Mode = "native"
	cfg.ModelNameInPrompt = true
	if err := SaveTUI(dir, cfg); err != nil {
		t.Fatal(err)
	}
	got, warnings := LoadTUI(dir)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if !got.InlineFooter || got.ToolView.Mode != "native" || !got.ModelNameInPrompt {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestLoadTUIIgnoresRemovedExtensionSegmentKeys(t *testing.T) {
	dir := t.TempDir()
	data := `{"footerSegments":{"extensionStatuses":true,"extensionSegments":true,"cwd":false}}`
	if err := os.WriteFile(filepath.Join(dir, "tui.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, warnings := LoadTUI(dir)
	if len(warnings) != 0 {
		t.Fatalf("legacy extension keys should be ignored without warnings: %v", warnings)
	}
	if cfg.FooterSegments.Cwd {
		t.Fatal("other footerSegments fields should still apply normally")
	}
}
