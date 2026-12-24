package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type Config struct {
	Model         Model         `json:"model"`
	ThinkingLevel string        `json:"thinkingLevel"`
	SteeringMode  string        `json:"steeringMode"`
	FollowUpMode  string        `json:"followUpMode"`
	Compaction    Compaction    `json:"compaction"`
	BranchSummary BranchSummary `json:"branchSummary"`
	Checkpoint    Checkpoint    `json:"checkpoint"`
	MaxTurns      int           `json:"maxTurns"`
}

type BranchSummary struct {
	Enabled    bool `json:"enabled"`
	SkipPrompt bool `json:"skipPrompt"`
}

// Checkpoint 控制是否为会话自动记录 git 工作区快照（不影响 git 暂存区）。
type Checkpoint struct {
	Enabled bool `json:"enabled"`
}

type Model struct {
	ID                      string            `json:"id"`
	BaseURL                 string            `json:"baseUrl"`
	APIKeyEnv               string            `json:"apiKeyEnv"`
	SupportsImages          bool              `json:"supportsImages"`
	ContextWindow           int               `json:"contextWindow"`
	MaxOutputTokens         int               `json:"maxOutputTokens"`
	Temperature             *float64          `json:"temperature"`
	Stream                  *bool             `json:"stream"`
	MaxTokensField          string            `json:"maxTokensField"`
	StreamUsage             bool              `json:"streamUsage"`
	ReasoningContent        bool              `json:"reasoningContent"`
	NonNullAssistantContent bool              `json:"nonNullAssistantContent"`
	ToolResultName          bool              `json:"toolResultName"`
	ExtraHeaders            map[string]string `json:"extraHeaders"`
}

type Compaction struct {
	Enabled          bool    `json:"enabled"`
	ReserveTokens    int     `json:"reserveTokens"`
	KeepRecentTokens int     `json:"keepRecentTokens"`
	TriggerRatio     float64 `json:"triggerRatio"`
}

func Defaults() Config {
	return Config{
		Model: Model{
			BaseURL:          "https://api.openai.com/v1",
			APIKeyEnv:        "OPENAI_API_KEY",
			ContextWindow:    128000,
			MaxOutputTokens:  16384,
			MaxTokensField:   "max_completion_tokens",
			StreamUsage:      true,
			ReasoningContent: true,
		},
		ThinkingLevel: "low",
		SteeringMode:  "all",
		FollowUpMode:  "all",
		Compaction: Compaction{
			Enabled:          true,
			ReserveTokens:    16384,
			KeepRecentTokens: 20000,
			TriggerRatio:     0.75,
		},
		BranchSummary: BranchSummary{
			Enabled:    true,
			SkipPrompt: false,
		},
		Checkpoint: Checkpoint{Enabled: true},
		MaxTurns:   100,
	}
}

func Home() (string, error) {
	if h := os.Getenv("CAPPI_HOME"); h != "" {
		return h, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cappi"), nil
}

func Load() (Config, error) {
	cfg := Defaults()
	home, err := Home()
	if err != nil {
		return cfg, err
	}
	path := filepath.Join(home, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}

// ApplyEnv 用环境变量覆盖配置。优先级低于命令行，高于配置文件。
func (c *Config) ApplyEnv() {
	if v := os.Getenv("CAPPI_MODEL"); v != "" {
		c.Model.ID = v
	}
	if v := os.Getenv("CAPPI_BASE_URL"); v != "" {
		c.Model.BaseURL = v
	} else if v := os.Getenv("OPENAI_BASE_URL"); v != "" {
		c.Model.BaseURL = v
	}
}

func (c Config) APIKey() string {
	if v := os.Getenv("CAPPI_API_KEY"); v != "" {
		return v
	}
	if c.Model.APIKeyEnv == "" {
		return ""
	}
	return os.Getenv(c.Model.APIKeyEnv)
}
