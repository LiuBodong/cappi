package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Action 是键位可绑定的语义动作。
type Action string

const (
	ActionSend           Action = "send"
	ActionNewline        Action = "newline"
	ActionCancel         Action = "cancel"
	ActionCompletion     Action = "completion"
	ActionHistoryPrev    Action = "history_prev"
	ActionHistoryNext    Action = "history_next"
	ActionPageUp         Action = "page_up"
	ActionPageDown       Action = "page_down"
	ActionExpandTools    Action = "expand_tools"
	ActionModelPicker    Action = "model_picker"
	ActionModelNext      Action = "model_next"
	ActionModelPrev      Action = "model_prev"
	ActionThinkingCycle  Action = "thinking_cycle"
	ActionThinkingToggle Action = "thinking_toggle"
	ActionExternalEditor Action = "external_editor"
	ActionCopyLast       Action = "copy_last"
	ActionPasteImage     Action = "paste_image"
	ActionFollowUp       Action = "follow_up"
	ActionDequeue        Action = "dequeue"
	ActionQuit           Action = "quit"
	ActionSuspend        Action = "suspend"
	ActionSearch         Action = "search"
	ActionPrevUser       Action = "prev_user"
	ActionNextUser       Action = "next_user"
)

var actionOrder = []Action{
	ActionSend, ActionNewline, ActionCancel, ActionCompletion,
	ActionHistoryPrev, ActionHistoryNext, ActionPageUp, ActionPageDown,
	ActionExpandTools, ActionModelPicker, ActionModelNext, ActionModelPrev,
	ActionThinkingCycle, ActionThinkingToggle, ActionExternalEditor, ActionCopyLast,
	ActionPasteImage, ActionFollowUp, ActionDequeue, ActionQuit, ActionSuspend,
	ActionSearch, ActionPrevUser, ActionNextUser,
}

var actionDescriptions = map[Action]string{
	ActionSend:           "发送消息（运行中排队为 steering）",
	ActionNewline:        "输入换行",
	ActionCancel:         "关闭面板 / 运行中中断",
	ActionCompletion:     "补全命令或 shell 参数",
	ActionHistoryPrev:    "上一条历史输入",
	ActionHistoryNext:    "下一条历史输入",
	ActionPageUp:         "向上滚动转写",
	ActionPageDown:       "向下滚动转写",
	ActionExpandTools:    "展开或收起工具输出",
	ActionModelPicker:    "打开模型选择器",
	ActionModelNext:      "切换到下一个模型",
	ActionModelPrev:      "切换到上一个模型",
	ActionThinkingCycle:  "循环思考等级",
	ActionThinkingToggle: "显示或隐藏思考块",
	ActionExternalEditor: "用外部编辑器编辑输入",
	ActionCopyLast:       "复制最后一条助手消息",
	ActionPasteImage:     "粘贴剪贴板图片",
	ActionFollowUp:       "把输入排进 follow-up",
	ActionDequeue:        "取回最后一条排队消息",
	ActionQuit:           "空输入时退出",
	ActionSuspend:        "挂起进程（Unix）",
	ActionSearch:         "搜索转写",
	ActionPrevUser:       "跳到上一条用户消息",
	ActionNextUser:       "跳到下一条用户消息",
}

var defaultBindings = map[Action][]string{
	ActionSend:           {"enter"},
	ActionNewline:        {"ctrl+j", "shift+enter"},
	ActionCancel:         {"esc"},
	ActionCompletion:     {"tab"},
	ActionHistoryPrev:    {"up"},
	ActionHistoryNext:    {"down"},
	ActionPageUp:         {"pgup"},
	ActionPageDown:       {"pgdown"},
	ActionExpandTools:    {"ctrl+o"},
	ActionModelPicker:    {"ctrl+l"},
	ActionModelNext:      {"ctrl+p"},
	ActionModelPrev:      {"ctrl+shift+p"},
	ActionThinkingCycle:  {"shift+tab"},
	ActionThinkingToggle: {"ctrl+t"},
	ActionExternalEditor: {"ctrl+g"},
	ActionCopyLast:       {"ctrl+x"},
	ActionPasteImage:     {"ctrl+v"},
	ActionFollowUp:       {"alt+enter"},
	ActionDequeue:        {"alt+up"},
	ActionQuit:           {"ctrl+d"},
	ActionSuspend:        {"ctrl+z"},
	ActionSearch:         {"ctrl+shift+f"},
	ActionPrevUser:       {"ctrl+shift+up"},
	ActionNextUser:       {"ctrl+shift+down"},
}

// Keymap 把按键字符串映射到动作，文件里空数组表示禁用该动作。
type Keymap struct {
	byKey    map[string]Action
	byAction map[Action][]string
}

func DefaultKeymap() *Keymap {
	k := &Keymap{byKey: map[string]Action{}, byAction: map[Action][]string{}}
	for _, action := range actionOrder {
		k.setAction(action, append([]string(nil), defaultBindings[action]...))
	}
	return k
}

func (k *Keymap) setAction(action Action, keys []string) {
	if k.byKey == nil {
		k.byKey = map[string]Action{}
	}
	for key, bound := range k.byKey {
		if bound == action {
			delete(k.byKey, key)
		}
	}
	k.byAction[action] = keys
	for _, key := range keys {
		key = normalizeKey(key)
		if key == "" {
			continue
		}
		// 自定义绑定优先：把同一个键从其他动作上摘掉。
		if bound, exists := k.byKey[key]; exists && bound != action {
			k.removeKey(bound, key)
		}
		k.byKey[key] = action
	}
}

func (k *Keymap) removeKey(action Action, key string) {
	keys := k.byAction[action]
	kept := keys[:0]
	for _, existing := range keys {
		if normalizeKey(existing) != key {
			kept = append(kept, existing)
		}
	}
	k.byAction[action] = kept
	delete(k.byKey, key)
}

// Action 返回按键绑定的动作。空绑定（disabled）不会命中。
func (k *Keymap) Action(key string) (Action, bool) {
	action, ok := k.byKey[normalizeKey(key)]
	return action, ok
}

func (k *Keymap) Keys(action Action) []string {
	return append([]string(nil), k.byAction[action]...)
}

// Lines 生成 /hotkeys 用的说明文本。
func (k *Keymap) Lines() [][2]string {
	var lines [][2]string
	for _, action := range actionOrder {
		keys := k.byAction[action]
		if len(keys) == 0 {
			continue
		}
		lines = append(lines, [2]string{strings.Join(keys, ", "), actionDescriptions[action]})
	}
	return lines
}

func normalizeKey(key string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(key)), "+")
	if len(parts) == 0 {
		return ""
	}
	filtered := parts[:0]
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			filtered = append(filtered, part)
		}
	}
	if len(filtered) == 0 {
		return ""
	}
	// 修饰键排序，保证 ctrl+shift+p 与 shift+ctrl+p 等价。
	var mods, base []string
	for _, part := range filtered {
		switch part {
		case "ctrl", "control", "alt", "shift", "meta", "cmd", "super":
			switch part {
			case "control":
				part = "ctrl"
			case "cmd", "super":
				part = "meta"
			}
			mods = append(mods, part)
		default:
			base = append(base, part)
		}
	}
	sort.Strings(mods)
	return strings.Join(append(mods, base...), "+")
}

// LoadKeymap 读取 keybindings.json；缺失时返回默认键位。
func LoadKeymap(home string) (*Keymap, []string) {
	k := DefaultKeymap()
	if home == "" {
		return k, nil
	}
	path := filepath.Join(home, "keybindings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return k, nil
		}
		return k, []string{fmt.Sprintf("keybindings: read %s: %v", path, err)}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return k, []string{fmt.Sprintf("keybindings: parse %s: %v (using defaults)", path, err)}
	}
	var warnings []string
	for name, value := range raw {
		action := Action(name)
		if _, known := actionDescriptions[action]; !known {
			warnings = append(warnings, fmt.Sprintf("keybindings: unknown action %q", name))
			continue
		}
		var one string
		var many []string
		if err := json.Unmarshal(value, &one); err == nil {
			if one == "" {
				k.setAction(action, nil)
				continue
			}
			k.setAction(action, []string{one})
			continue
		}
		if err := json.Unmarshal(value, &many); err == nil {
			k.setAction(action, many)
			continue
		}
		warnings = append(warnings, fmt.Sprintf("keybindings: %s: expected string or string array", name))
	}
	sort.Strings(warnings)
	return k, warnings
}
