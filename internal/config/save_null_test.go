package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveRejectsNullJSONRoot(t *testing.T) {
	dir := t.TempDir()
	modelsPath := filepath.Join(dir, "models.json")
	if err := os.WriteFile(modelsPath, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveDefaultModel(dir, "p/m"); err == nil {
		t.Fatal("expected error for null models.json")
	}

	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveThinkingLevel(dir, "high"); err == nil {
		t.Fatal("expected error for null config.json")
	}
}
