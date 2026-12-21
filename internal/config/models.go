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
	Name          string                     `json:"name"`
	BaseURL       string                     `json:"baseUrl"`
	APIKey        string                     `json:"apiKey"`
	APIKeyEnv     string                     `json:"apiKeyEnv"`
	API           string                     `json:"api"`
	Headers       map[string]string          `json:"headers"`
	ExtraBody     map[string]json.RawMessage `json:"extraBody"`
	ThinkingParam *ThinkingParam             `json:"thinkingParam"`
	Temperature   *float64                   `json:"temperature"`
	Stream        *bool                      `json:"stream"`
	Models        []ModelEntry               `json:"models"`
}

// ThinkingParam 描述思考强度参数的发送位置与值映射。
// Name 支持点号路径（如 chat_template_kwargs.thinking），缺省为 reasoning_effort；
// Values 按思考等级映射任意 JSON 值（字符串、数字、布尔等）。
type ThinkingParam struct {
	Name   string                     `json:"name"`
	Values map[string]json.RawMessage `json:"values"`
}

type ModelEntry struct {
	ID               string                     `json:"id"`
	Name             string                     `json:"name"`
	Reasoning        bool                       `json:"reasoning"`
	ThinkingLevelMap map[string]*string         `json:"thinkingLevelMap"`
	ThinkingParam    *ThinkingParam             `json:"thinkingParam"`
	ExtraBody        map[string]json.RawMessage `json:"extraBody"`
	Temperature      *float64                   `json:"temperature"`
	Stream           *bool                      `json:"stream"`
	Input            []string                   `json:"input"`
	ContextWindow    int                        `json:"contextWindow"`
	MaxTokens        int                        `json:"maxTokens"`
	Cost             ModelCost                  `json:"cost"`
}

// ModelCost 是每百万 token 的美元单价，只用于本地估算。
type ModelCost struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	CacheRead float64 `json:"cacheRead"`
}

type ResolvedModel struct {
	Provider        string
	ProviderName    string
	ModelID         string
	ModelName       string
	BaseURL         string
	APIKey          string
	Headers         map[string]string
	ExtraBody       map[string]json.RawMessage
	ThinkingPath    string
	ThinkingLevels  map[string]json.RawMessage
	Temperature     *float64
	Stream          *bool
	ContextWindow   int
	MaxOutputTokens int
	SupportsImages  bool
	Reasoning       bool
	Cost            ModelCost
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

	thinkingParam := mergeThinkingParam(provider.ThinkingParam, entry.ThinkingParam)
	rm := ResolvedModel{
		Provider:        providerID,
		ProviderName:    provider.Name,
		ModelID:         entry.ID,
		ModelName:       entry.Name,
		BaseURL:         provider.BaseURL,
		APIKey:          resolveValue(provider.APIKey),
		Headers:         resolveHeaders(provider.Headers),
		ExtraBody:       mergeRawMaps(provider.ExtraBody, entry.ExtraBody),
		ThinkingPath:    "reasoning_effort",
		ThinkingLevels:  mergeThinkingLevels(entry.ThinkingLevelMap, thinkingParam),
		Temperature:     firstFloat(entry.Temperature, provider.Temperature),
		Stream:          firstBool(entry.Stream, provider.Stream),
		ContextWindow:   entry.ContextWindow,
		MaxOutputTokens: entry.MaxTokens,
		Reasoning:       entry.Reasoning,
		Cost:            entry.Cost,
	}
	if thinkingParam != nil && thinkingParam.Name != "" {
		rm.ThinkingPath = thinkingParam.Name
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

func firstFloat(primary, fallback *float64) *float64 {
	if primary != nil {
		return primary
	}
	return fallback
}

func firstBool(primary, fallback *bool) *bool {
	if primary != nil {
		return primary
	}
	return fallback
}

// mergeThinkingParam 合并 provider 与 model 两级配置；model 的非空 name 覆盖，
// values 按等级合并，model 优先。
func mergeThinkingParam(base, override *ThinkingParam) *ThinkingParam {
	if base == nil && override == nil {
		return nil
	}
	out := &ThinkingParam{}
	if base != nil {
		out.Name = base.Name
		if len(base.Values) > 0 {
			out.Values = make(map[string]json.RawMessage, len(base.Values))
			for k, v := range base.Values {
				out.Values[k] = v
			}
		}
	}
	if override != nil {
		if override.Name != "" {
			out.Name = override.Name
		}
		if len(override.Values) > 0 {
			if out.Values == nil {
				out.Values = make(map[string]json.RawMessage, len(override.Values))
			}
			for k, v := range override.Values {
				out.Values[k] = v
			}
		}
	}
	return out
}

// mergeThinkingLevels 把旧的 thinkingLevelMap（字符串值）与 thinkingParam.values
// （任意 JSON 值）合成统一的等级映射，后者覆盖同名等级并补充额外等级。
func mergeThinkingLevels(levelMap map[string]*string, tp *ThinkingParam) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(levelMap))
	for level, value := range levelMap {
		if value == nil || *value == "" {
			continue
		}
		raw, err := json.Marshal(*value)
		if err != nil {
			continue
		}
		out[level] = raw
	}
	if tp != nil {
		for level, raw := range tp.Values {
			if len(raw) == 0 {
				continue
			}
			out[level] = raw
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// mergeRawMaps 递归合并两级 JSON 对象：同 key 且两边都是对象时继续向下合并，
// 否则由 override 覆盖。用于 extraBody 的 provider/model 合并。
func mergeRawMaps(base, override map[string]json.RawMessage) map[string]json.RawMessage {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if existing, ok := out[k]; ok {
			if merged, ok := mergeRawObjects(existing, v); ok {
				out[k] = merged
				continue
			}
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeRawObjects(base, override json.RawMessage) (json.RawMessage, bool) {
	var bm, om map[string]json.RawMessage
	if json.Unmarshal(base, &bm) != nil || json.Unmarshal(override, &om) != nil {
		return nil, false
	}
	if bm == nil || om == nil {
		return nil, false
	}
	merged := mergeRawMaps(bm, om)
	if merged == nil {
		merged = map[string]json.RawMessage{}
	}
	data, err := json.Marshal(merged)
	if err != nil {
		return nil, false
	}
	return json.RawMessage(data), true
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
