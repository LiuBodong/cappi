package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ModelsFile 是 ~/.cappi/models.json 的结构，字段名尽量和 pi 保持一致。
type ModelsFile struct {
	Default   string              `json:"default"`
	Providers map[string]Provider `json:"providers"`
}

type Provider struct {
	Name      string            `json:"name"`
	BaseURL   string            `json:"baseUrl"`
	APIKey    string            `json:"apiKey"`
	APIKeyEnv string            `json:"apiKeyEnv"`
	API       string            `json:"api"`
	Headers   map[string]string `json:"headers"`
	Models    []ModelEntry      `json:"models"`
}

type ModelEntry struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Reasoning        bool               `json:"reasoning"`
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap"`
	Input            []string           `json:"input"`
	ContextWindow    int                `json:"contextWindow"`
	MaxTokens        int                `json:"maxTokens"`
	Cost             ModelCost          `json:"cost"`
}

// ModelCost 是每百万 token 的美元单价，只用于本地估算。
type ModelCost struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	CacheRead float64 `json:"cacheRead"`
}

type ResolvedModel struct {
	Provider         string
	ProviderName     string
	ModelID          string
	ModelName        string
	BaseURL          string
	APIKey           string
	Headers          map[string]string
	ContextWindow    int
	MaxOutputTokens  int
	SupportsImages   bool
	Reasoning        bool
	ThinkingLevelMap map[string]*string
	Cost             ModelCost
}

func LoadModels() (*ModelsFile, error) {
	home, err := Home()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, "models.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read models %s: %w", path, err)
	}
	var mf ModelsFile
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("parse models %s: %w", path, err)
	}
	if len(mf.Providers) == 0 {
		return nil, fmt.Errorf("models %s: no providers", path)
	}
	return &mf, nil
}

func (mf *ModelsFile) Resolve(selector string) (ResolvedModel, error) {
	if selector == "" {
		selector = mf.Default
	}
	if selector == "" {
		names := mf.modelNames()
		if len(names) == 1 {
			selector = names[0]
		} else {
			return ResolvedModel{}, fmt.Errorf("no default model: set \"default\" in models.json or pass --model; available: %s", strings.Join(names, ", "))
		}
	}

	providerID, modelID, err := mf.splitSelector(selector)
	if err != nil {
		return ResolvedModel{}, err
	}
	provider := mf.Providers[providerID]
	entry, ok := findModel(provider.Models, modelID)
	if !ok {
		return ResolvedModel{}, fmt.Errorf("model %q not found in provider %q; available: %s", modelID, providerID, strings.Join(providerModelIDs(provider), ", "))
	}
	if provider.API != "" && provider.API != "openai-completions" && provider.API != "openai-compatible" {
		return ResolvedModel{}, fmt.Errorf("provider %q: unsupported api %q (only openai-completions)", providerID, provider.API)
	}
	if provider.BaseURL == "" {
		return ResolvedModel{}, fmt.Errorf("provider %q: baseUrl is required", providerID)
	}

	rm := ResolvedModel{
		Provider:         providerID,
		ProviderName:     provider.Name,
		ModelID:          entry.ID,
		ModelName:        entry.Name,
		BaseURL:          provider.BaseURL,
		APIKey:           resolveValue(provider.APIKey),
		Headers:          resolveHeaders(provider.Headers),
		ContextWindow:    entry.ContextWindow,
		MaxOutputTokens:  entry.MaxTokens,
		Reasoning:        entry.Reasoning,
		ThinkingLevelMap: entry.ThinkingLevelMap,
		Cost:             entry.Cost,
	}
	if rm.APIKey == "" && provider.APIKeyEnv != "" {
		rm.APIKey = os.Getenv(provider.APIKeyEnv)
	}
	if rm.ContextWindow <= 0 {
		rm.ContextWindow = 128000
	}
	if rm.MaxOutputTokens <= 0 {
		rm.MaxOutputTokens = 16384
	}
	for _, input := range entry.Input {
		if input == "image" {
			rm.SupportsImages = true
		}
	}
	return rm, nil
}

func (mf *ModelsFile) splitSelector(selector string) (string, string, error) {
	// 取最长的 provider 前缀，避免 gpt 和 gpt-load 这种前缀重叠。
	best := ""
	for providerID := range mf.Providers {
		if strings.HasPrefix(selector, providerID+"/") && len(providerID) > len(best) {
			best = providerID
		}
	}
	if best != "" {
		return best, selector[len(best)+1:], nil
	}

	var matches []string
	for providerID, provider := range mf.Providers {
		for _, model := range provider.Models {
			if model.ID == selector {
				matches = append(matches, providerID)
			}
		}
	}
	sort.Strings(matches)
	switch len(matches) {
	case 0:
		return "", "", fmt.Errorf("model %q not found; available: %s", selector, strings.Join(mf.modelNames(), ", "))
	case 1:
		return matches[0], selector, nil
	default:
		return "", "", fmt.Errorf("model %q exists in multiple providers (%s); use provider/model", selector, strings.Join(matches, ", "))
	}
}

func (mf *ModelsFile) modelNames() []string {
	var names []string
	for providerID, provider := range mf.Providers {
		for _, model := range provider.Models {
			names = append(names, providerID+"/"+model.ID)
		}
	}
	sort.Strings(names)
	return names
}

func findModel(models []ModelEntry, id string) (ModelEntry, bool) {
	for _, model := range models {
		if model.ID == id {
			return model, true
		}
	}
	return ModelEntry{}, false
}

func providerModelIDs(provider Provider) []string {
	ids := make([]string, 0, len(provider.Models))
	for _, model := range provider.Models {
		ids = append(ids, model.ID)
	}
	sort.Strings(ids)
	return ids
}

func resolveValue(value string) string {
	if strings.HasPrefix(value, "$") && len(value) > 1 {
		return os.Getenv(value[1:])
	}
	return value
}

func resolveHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		out[key] = resolveValue(value)
	}
	return out
}

func ModelsExample() string {
	return `{
  "default": "myprovider/my-model",
  "providers": {
    "myprovider": {
      "baseUrl": "https://api.example.com/v1",
      "apiKey": "$MY_API_KEY",
      "models": [
        {
          "id": "my-model",
          "contextWindow": 128000,
          "maxTokens": 16384
        }
      ]
    }
  }
}`
}
