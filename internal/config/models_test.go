package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func testModels() *ModelsFile {
	return &ModelsFile{
		Default: "p1/model-a",
		Providers: map[string]Provider{
			"p1": {
				BaseURL: "http://p1/v1",
				APIKey:  "key-1",
				Models: []ModelEntry{{
					ID:               "model-a",
					Reasoning:        true,
					ThinkingLevelMap: map[string]*string{"low": ptr("low"), "high": ptr("high")},
					Input:            []string{"text", "image"},
					ContextWindow:    1000,
					MaxTokens:        100,
				}},
			},
			"p2": {
				BaseURL:   "http://p2/v1",
				APIKey:    "$TEST_KEY",
				APIKeyEnv: "OTHER_KEY",
				Models:    []ModelEntry{{ID: "model-b"}},
			},
		},
	}
}

func TestResolveDefault(t *testing.T) {
	rm, err := testModels().Resolve("")
	if err != nil {
		t.Fatal(err)
	}
	if rm.Provider != "p1" || rm.ModelID != "model-a" {
		t.Fatalf("resolved = %+v", rm)
	}
	if !rm.Reasoning || !rm.SupportsImages {
		t.Fatalf("flags = %+v", rm)
	}
	if rm.ThinkingLevelMap["low"] == nil || *rm.ThinkingLevelMap["low"] != "low" {
		t.Fatalf("thinking map = %+v", rm.ThinkingLevelMap)
	}
	if rm.APIKey != "key-1" {
		t.Fatalf("api key = %q", rm.APIKey)
	}
}

func TestResolveSelectors(t *testing.T) {
	mf := testModels()

	rm, err := mf.Resolve("p2/model-b")
	if err != nil {
		t.Fatal(err)
	}
	if rm.Provider != "p2" || rm.ModelID != "model-b" {
		t.Fatalf("resolved = %+v", rm)
	}
	if rm.ContextWindow != 128000 || rm.MaxOutputTokens != 16384 {
		t.Fatalf("defaults = %+v", rm)
	}

	rm, err = mf.Resolve("model-b")
	if err != nil {
		t.Fatal(err)
	}
	if rm.Provider != "p2" {
		t.Fatalf("bare id resolved to %+v", rm)
	}
}

func TestResolveAPIKeyEnv(t *testing.T) {
	t.Setenv("TEST_KEY", "from-env")
	rm, err := testModels().Resolve("p2/model-b")
	if err != nil {
		t.Fatal(err)
	}
	if rm.APIKey != "from-env" {
		t.Fatalf("api key = %q", rm.APIKey)
	}
}

func TestResolveNoDefault(t *testing.T) {
	mf := testModels()
	mf.Default = ""
	_, err := mf.Resolve("")
	if err == nil || !strings.Contains(err.Error(), "no default model") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveAmbiguousBareID(t *testing.T) {
	mf := testModels()
	p := mf.Providers["p2"]
	p.Models = append(p.Models, ModelEntry{ID: "model-a"})
	mf.Providers["p2"] = p

	_, err := mf.Resolve("model-a")
	if err == nil || !strings.Contains(err.Error(), "multiple providers") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveOverlappingProviderPrefix(t *testing.T) {
	mf := &ModelsFile{
		Providers: map[string]Provider{
			"gpt":      {BaseURL: "http://gpt/v1", Models: []ModelEntry{{ID: "other"}}},
			"gpt-load": {BaseURL: "http://gpt-load/v1", Models: []ModelEntry{{ID: "model-a"}}},
		},
	}
	rm, err := mf.Resolve("gpt-load/model-a")
	if err != nil {
		t.Fatal(err)
	}
	if rm.Provider != "gpt-load" || rm.ModelID != "model-a" {
		t.Fatalf("resolved = %+v", rm)
	}
}

func TestResolveUnsupportedAPI(t *testing.T) {
	mf := testModels()
	p := mf.Providers["p1"]
	p.API = "anthropic-messages"
	mf.Providers["p1"] = p

	_, err := mf.Resolve("")
	if err == nil || !strings.Contains(err.Error(), "unsupported api") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadModels(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CAPPI_HOME", dir)

	mf, err := LoadModels()
	if err != nil || mf != nil {
		t.Fatalf("missing file: mf=%v err=%v", mf, err)
	}

	data := "{\"default\":\"p1/model-a\",\"providers\":{\"p1\":{\"baseUrl\":\"http://p1/v1\",\"apiKey\":\"k1\",\"models\":[{\"id\":\"model-a\"}]}}}"
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	mf, err = LoadModels()
	if err != nil {
		t.Fatal(err)
	}
	rm, err := mf.Resolve("")
	if err != nil {
		t.Fatal(err)
	}
	if rm.Provider != "p1" || rm.ModelID != "model-a" || rm.APIKey != "k1" {
		t.Fatalf("resolved = %+v", rm)
	}
}
