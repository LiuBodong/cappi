package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.Model.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("base url = %q", cfg.Model.BaseURL)
	}
	if !cfg.Model.StreamUsage || !cfg.Model.ReasoningContent {
		t.Fatal("boolean defaults should be true")
	}
	if cfg.MaxTurns != 100 {
		t.Fatalf("max turns = %d", cfg.MaxTurns)
	}
	if cfg.ThinkingLevel != "low" {
		t.Fatalf("thinking level = %q", cfg.ThinkingLevel)
	}
}

func TestLoadFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CAPPI_HOME", dir)
	data := `{"model":{"id":"file-model","maxOutputTokens":123}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model.ID != "file-model" || cfg.Model.MaxOutputTokens != 123 {
		t.Fatalf("loaded model = %+v", cfg.Model)
	}
	if cfg.Model.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("default base url lost: %q", cfg.Model.BaseURL)
	}

	t.Setenv("CAPPI_MODEL", "env-model")
	t.Setenv("CAPPI_BASE_URL", "http://localhost:3001/v1")
	cfg.ApplyEnv()
	if cfg.Model.ID != "env-model" {
		t.Fatalf("model = %q", cfg.Model.ID)
	}
	if cfg.Model.BaseURL != "http://localhost:3001/v1" {
		t.Fatalf("base url = %q", cfg.Model.BaseURL)
	}
}

func TestAPIKeyPrecedence(t *testing.T) {
	t.Setenv("CAPPI_API_KEY", "direct")
	t.Setenv("MY_KEY", "named")
	cfg := Defaults()
	cfg.Model.APIKeyEnv = "MY_KEY"

	if got := cfg.APIKey(); got != "direct" {
		t.Fatalf("api key = %q", got)
	}

	t.Setenv("CAPPI_API_KEY", "")
	if got := cfg.APIKey(); got != "named" {
		t.Fatalf("api key = %q", got)
	}
}
