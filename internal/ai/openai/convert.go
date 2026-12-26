package openai

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LiuBodong/cappi/internal/ai"
)

// toMessages 把内部消息映射成 Chat Completions 消息。
func toMessages(req ai.Request, cfg Config) []map[string]any {
	msgs := make([]map[string]any, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": req.System})
	}

	// Chat Completions 的 tool 消息只接受文本片段。
	// 工具结果里的图片先攒着，等这批 tool 消息结束后作为一条 user 消息附上。
	var pendingImages []ai.Image
	flushImages := func() {
		if len(pendingImages) == 0 {
			return
		}
		parts := make([]map[string]any, 0, len(pendingImages)+1)
		parts = append(parts, map[string]any{"type": "text", "text": "[Image from the tool result above]"})
		for _, img := range pendingImages {
			parts = append(parts, imagePart(img))
		}
		msgs = append(msgs, map[string]any{"role": "user", "content": parts})
		pendingImages = nil
	}

	for _, m := range req.Messages {
		if m.Role != ai.RoleTool {
			flushImages()
		}
		switch m.Role {
		case ai.RoleUser:
			msgs = append(msgs, userMessage(m))
		case ai.RoleAssistant:
			msgs = append(msgs, assistantMessage(m, cfg.NonNullAssistantContent))
		case ai.RoleTool:
			msgs = append(msgs, toolMessage(m, cfg.ToolResultName))
			pendingImages = append(pendingImages, m.Images()...)
		}
	}
	flushImages()
	return msgs
}

// userMessage 把用户消息里的图片块转成 image_url 片段，纯图片消息只保留图片。
func userMessage(m ai.Message) map[string]any {
	images := m.Images()
	if len(images) == 0 {
		return map[string]any{"role": "user", "content": m.Text()}
	}
	parts := make([]map[string]any, 0, len(images)+1)
	if text := m.Text(); text != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	for _, img := range images {
		parts = append(parts, imagePart(img))
	}
	return map[string]any{"role": "user", "content": parts}
}

func imagePart(img ai.Image) map[string]any {
	return map[string]any{
		"type":      "image_url",
		"image_url": map[string]any{"url": "data:" + img.MIMEType + ";base64," + img.Data},
	}
}

func assistantMessage(m ai.Message, nonNullContent bool) map[string]any {
	calls := m.ToolCalls()
	reasoningField, reasoningText := reasoningReplay(m)
	msg := map[string]any{"role": "assistant"}
	if len(calls) == 0 {
		if reasoningField == "" {
			msg["content"] = m.Text()
			return msg
		}
		if text := m.Text(); text != "" {
			msg["content"] = text
		}
		msg[reasoningField] = reasoningText
		return msg
	}

	if text := m.Text(); text != "" || nonNullContent {
		msg["content"] = text
	}
	if reasoningField != "" {
		msg[reasoningField] = reasoningText
	}
	toolCalls := make([]map[string]any, 0, len(calls))
	for _, call := range calls {
		toolCalls = append(toolCalls, map[string]any{
			"id":   call.ID,
			"type": "function",
			"function": map[string]any{
				"name":      call.Name,
				"arguments": string(call.Arguments),
			},
		})
	}
	msg["tool_calls"] = toolCalls
	return msg
}

// reasoningReplay 汇总 thinking 块，返回服务端原先使用的字段名和拼接后的思维链文本。
// 带 tools 的请求中 DeepSeek 要求历史 reasoning_content 必须回传，遗漏会报 400。
func reasoningReplay(m ai.Message) (string, string) {
	field := ""
	var text strings.Builder
	for _, block := range m.Content {
		if block.Type != ai.BlockThinking || strings.TrimSpace(block.Text) == "" {
			continue
		}
		if field == "" && isReasoningField(block.Signature) {
			field = block.Signature
		}
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		text.WriteString(block.Text)
	}
	if field == "" {
		return "", ""
	}
	return field, text.String()
}

func isReasoningField(name string) bool {
	switch name {
	case "reasoning_content", "reasoning":
		return true
	}
	return false
}

func toolMessage(m ai.Message, withName bool) map[string]any {
	msg := map[string]any{
		"role":         "tool",
		"tool_call_id": m.ToolCallID,
		"content":      m.Text(),
	}
	if withName && m.ToolName != "" {
		msg["name"] = m.ToolName
	}
	return msg
}

func toTools(decls []ai.ToolDeclaration) ([]map[string]any, error) {
	tools := make([]map[string]any, 0, len(decls))
	for _, decl := range decls {
		fn := map[string]any{
			"name":        decl.Name,
			"description": decl.Description,
		}
		if len(decl.Parameters) > 0 {
			var params map[string]any
			if err := json.Unmarshal(decl.Parameters, &params); err != nil {
				return nil, fmt.Errorf("tool %s: invalid schema: %w", decl.Name, err)
			}
			fn["parameters"] = params
		}
		tools = append(tools, map[string]any{
			"type":     "function",
			"function": fn,
		})
	}
	return tools, nil
}
