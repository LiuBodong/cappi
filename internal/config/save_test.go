package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveDefaultModelPreservesOtherFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	orig := "{\n  \"default\": \"a/x\",\n  \"custom\": {\"keep\": true},\n  \"providers\": {\"a\": {\"baseUrl\": \"http://localhost:1/v1\", \"models\": [{\"id\": \"x\"}]}}\n}"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveDefaultModel(dir, "a/y"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	var def string
	if err := json.Unmarshal(root["default"], &def); err != nil {
		t.Fatal(err)
	}
	if def != "a/y" {
		t.Fatalf("default = %q", def)
	}
	if _, ok := root["custom"]; !ok {
		t.Fatalf("custom field dropped:\n%s", data)
	}
	if _, ok := root["providers"]; !ok {
		t.Fatalf("providers field dropped:\n%s", data)
	}
}

func TestSaveThinkingLevelPreservesOtherFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	orig := "{\"thinkingLevel\": \"low\", \"maxTurns\": 7}"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveThinkingLevel(dir, "high"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	var level string
	if err := json.Unmarshal(root["thinkingLevel"], &level); err != nil {
		t.Fatal(err)
	}
	if level != "high" {
		t.Fatalf("thinkingLevel = %q", level)
	}
	if string(root["maxTurns"]) != "7" {
		t.Fatalf("maxTurns = %s", root["maxTurns"])
	}
}

func TestSaveThinkingLevelCreatesFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CAPPI_HOME", dir)
	if err := SaveThinkingLevel(dir, "off"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ThinkingLevel != "off" {
		t.Fatalf("loaded thinkingLevel = %q", cfg.ThinkingLevel)
	}
}
