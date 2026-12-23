package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SaveDefaultModel 只改写 models.json 顶层的 default 字段，
// 其余字段（包括 cappi 未建模的字段）原样保留。
func SaveDefaultModel(home, selector string) error {
	if home == "" {
		return errors.New("models: home is empty")
	}
	if selector == "" {
		return errors.New("models: selector is empty")
	}
	path := filepath.Join(home, "models.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read models %s: %w", path, err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("parse models %s: %w", path, err)
	}
	if root == nil {
		return fmt.Errorf("parse models %s: expected a JSON object", path)
	}
	value, err := json.Marshal(selector)
	if err != nil {
		return err
	}
	root["default"] = value
	return writeRawJSON(path, root)
}

// SaveThinkingLevel 只改写 config.json 的 thinkingLevel，保留其他字段；
// 文件不存在时创建一个只含该字段的配置，其余值仍由默认值补齐。
func SaveThinkingLevel(home, level string) error {
	if home == "" {
		return errors.New("config: home is empty")
	}
	if level == "" {
		return errors.New("config: thinking level is empty")
	}
	path := filepath.Join(home, "config.json")
	root := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &root); err != nil {
			return fmt.Errorf("parse config %s: %w", path, err)
		}
		if root == nil {
			return fmt.Errorf("parse config %s: expected a JSON object", path)
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return fmt.Errorf("read config %s: %w", path, err)
	}
	value, err := json.Marshal(level)
	if err != nil {
		return err
	}
	root["thinkingLevel"] = value
	return writeRawJSON(path, root)
}

// SaveCheckpointEnabled 只改写 config.json 的 checkpoint.enabled，保留其他字段与未建模字段；
// 文件不存在时创建一个只含该字段的配置，其余值仍由默认值补齐。
func SaveCheckpointEnabled(home string, enabled bool) error {
	if home == "" {
		return errors.New("config: home is empty")
	}
	path := filepath.Join(home, "config.json")
	root := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &root); err != nil {
			return fmt.Errorf("parse config %s: %w", path, err)
		}
		if root == nil {
			return fmt.Errorf("parse config %s: expected a JSON object", path)
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return fmt.Errorf("read config %s: %w", path, err)
	}

	ckpt := map[string]json.RawMessage{}
	if raw, ok := root["checkpoint"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &ckpt); err != nil {
			return fmt.Errorf("parse config checkpoint in %s: %w", path, err)
		}
		if ckpt == nil {
			ckpt = map[string]json.RawMessage{}
		}
	}
	value, err := json.Marshal(enabled)
	if err != nil {
		return err
	}
	ckpt["enabled"] = value
	rawCkpt, err := json.Marshal(ckpt)
	if err != nil {
		return err
	}
	root["checkpoint"] = rawCkpt
	return writeRawJSON(path, root)
}

func writeRawJSON(path string, root map[string]json.RawMessage) error {
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
