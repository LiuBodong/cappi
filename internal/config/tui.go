package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
)

// TUIConfig 对应 ~/.cappi/tui.json，字段命名与 pi-open-tui 的 open-tui.json 对齐。
type TUIConfig struct {
	Header            bool           `json:"header"`
	InlineFooter      bool           `json:"inlineFooter"`
	CursorStyle       string         `json:"cursorStyle"`
	HideThinking      bool           `json:"hideThinking"`
	RenderMath        bool           `json:"renderMath"`
	Icons             IconConfig     `json:"icons"`
	FooterCwdFormat   string         `json:"footerCwdFormat"`
	FooterSegments    FooterSegments `json:"footerSegments"`
	Telemetry         Telemetry      `json:"telemetry"`
	ThinkingPeek      ThinkingPeek   `json:"thinkingPeek"`
	ToolView          ToolView       `json:"toolView"`
	ModelNameInPrompt bool           `json:"modelNameInPrompt"`
}

type IconConfig struct {
	Mode string `json:"mode"`
}

type FooterSegments struct {
	Cwd                    bool `json:"cwd"`
	Hostname               bool `json:"hostname"`
	SessionName            bool `json:"sessionName"`
	GitBranch              bool `json:"gitBranch"`
	GitStatus              bool `json:"gitStatus"`
	GitCommit              bool `json:"gitCommit"`
	Runtime                bool `json:"runtime"`
	Context                bool `json:"context"`
	ContextBar             bool `json:"contextBar"`
	Tokens                 bool `json:"tokens"`
	Cost                   bool `json:"cost"`
	LiveTPS                bool `json:"liveTps"`
	ExtensionStatuses      bool `json:"extensionStatuses"`
	ExtensionSegments      bool `json:"extensionSegments"`
	CapitalizeProviderName bool `json:"capitalizeProviderName"`
	NerdIconSpacing        bool `json:"nerdIconSpacing"`
}

type Telemetry struct {
	Enabled  bool `json:"enabled"`
	TPS      bool `json:"tps"`
	TTFT     bool `json:"ttft"`
	Duration bool `json:"duration"`
	Tokens   bool `json:"tokens"`
	Stalls   bool `json:"stalls"`
	Cost     bool `json:"cost"`
}

type ThinkingPeek struct {
	Lines int `json:"lines"`
}

type ToolView struct {
	Mode           string   `json:"mode"`
	ExtensionTools bool     `json:"extensionTools"`
	Exclude        []string `json:"exclude"`
}

func DefaultTUIConfig() TUIConfig {
	return TUIConfig{
		Header:          true,
		InlineFooter:    false,
		CursorStyle:     "block",
		HideThinking:    false,
		RenderMath:      true,
		Icons:           IconConfig{Mode: "auto"},
		FooterCwdFormat: "auto",
		FooterSegments: FooterSegments{
			Cwd:                    true,
			Hostname:               false,
			SessionName:            false,
			GitBranch:              true,
			GitStatus:              true,
			GitCommit:              false,
			Runtime:                true,
			Context:                true,
			ContextBar:             true,
			Tokens:                 true,
			Cost:                   true,
			LiveTPS:                true,
			ExtensionStatuses:      true,
			ExtensionSegments:      true,
			CapitalizeProviderName: true,
			NerdIconSpacing:        false,
		},
		Telemetry: Telemetry{
			Enabled:  true,
			TPS:      true,
			TTFT:     true,
			Duration: true,
			Tokens:   true,
			Stalls:   true,
			Cost:     true,
		},
		ThinkingPeek: ThinkingPeek{Lines: 1},
		ToolView:     ToolView{Mode: "compact"},
	}
}

func TUIPath(home string) string {
	return filepath.Join(home, "tui.json")
}

// LoadTUI 读取 tui.json。缺失字段用默认值补齐；类型错误的已知字段保留默认并给出警告。
func LoadTUI(home string) (TUIConfig, []string) {
	cfg := DefaultTUIConfig()
	if home == "" {
		return cfg, nil
	}
	path := TUIPath(home)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, []string{fmt.Sprintf("tui: read %s: %v", path, err)}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return cfg, []string{fmt.Sprintf("tui: parse %s: %v (using defaults)", path, err)}
	}

	var warnings []string
	warn := func(key string, err error) {
		warnings = append(warnings, fmt.Sprintf("tui: %s: %v (using default)", key, err))
	}
	apply := func(key string, target any) {
		value, ok := raw[key]
		if !ok {
			return
		}
		if err := decodeField(value, target); err != nil {
			warn(key, err)
		}
	}

	apply("header", &cfg.Header)
	apply("inlineFooter", &cfg.InlineFooter)
	apply("cursorStyle", &cfg.CursorStyle)
	apply("hideThinking", &cfg.HideThinking)
	apply("renderMath", &cfg.RenderMath)
	apply("icons", &cfg.Icons)
	apply("footerCwdFormat", &cfg.FooterCwdFormat)
	apply("footerSegments", &cfg.FooterSegments)
	apply("telemetry", &cfg.Telemetry)
	apply("thinkingPeek", &cfg.ThinkingPeek)
	apply("toolView", &cfg.ToolView)
	apply("modelNameInPrompt", &cfg.ModelNameInPrompt)

	cfg.normalize()
	return cfg, warnings
}

// decodeField 先复制默认值再解码，失败时原值不受影响。
func decodeField(value json.RawMessage, target any) error {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct && rv.Elem().Kind() != reflect.Bool && rv.Elem().Kind() != reflect.String && rv.Elem().Kind() != reflect.Int {
		return errors.New("unsupported config target")
	}
	next := reflect.New(rv.Elem().Type())
	next.Elem().Set(rv.Elem())
	input := value
	if trimmed := bytes.TrimSpace(value); len(trimmed) > 0 && trimmed[0] == '{' && next.Elem().Kind() == reflect.Struct {
		base, err := json.Marshal(next.Elem().Interface())
		if err != nil {
			return err
		}
		merged, err := mergeJSON(base, value)
		if err != nil {
			return err
		}
		input = merged
	}
	if err := json.Unmarshal(input, next.Interface()); err != nil {
		return err
	}
	rv.Elem().Set(next.Elem())
	return nil
}

// mergeJSON 用 override 递归覆盖 base 中的对象字段。
func mergeJSON(base, override []byte) ([]byte, error) {
	var baseMap map[string]any
	if err := json.Unmarshal(base, &baseMap); err != nil {
		return nil, err
	}
	var overMap map[string]any
	if err := json.Unmarshal(override, &overMap); err != nil {
		return nil, err
	}
	mergeMap(baseMap, overMap)
	return json.Marshal(baseMap)
}

func mergeMap(base, override map[string]any) {
	for key, value := range override {
		if sub, ok := value.(map[string]any); ok {
			if existing, ok := base[key].(map[string]any); ok {
				mergeMap(existing, sub)
				continue
			}
		}
		base[key] = value
	}
}

func (c *TUIConfig) normalize() {
	switch c.CursorStyle {
	case "block", "bar", "underline":
	default:
		c.CursorStyle = "block"
	}
	switch c.Icons.Mode {
	case "auto", "nerd", "unicode", "ascii":
	default:
		c.Icons.Mode = "auto"
	}
	switch c.FooterCwdFormat {
	case "auto", "basename", "full":
	default:
		c.FooterCwdFormat = "auto"
	}
	switch c.ToolView.Mode {
	case "native", "compact":
	default:
		c.ToolView.Mode = "compact"
	}
	switch c.ThinkingPeek.Lines {
	case 0, 1, 2:
	default:
		c.ThinkingPeek.Lines = 1
	}
}

// SaveTUI 原子写入 tui.json。
func SaveTUI(home string, cfg TUIConfig) error {
	if home == "" {
		return errors.New("tui: home is empty")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := TUIPath(home)
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
