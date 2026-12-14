package ai

import (
	"encoding/json"
	"strings"
	"time"
)

type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

type BlockType string

const (
	BlockText     BlockType = "text"
	BlockThinking BlockType = "thinking"
	BlockToolCall BlockType = "tool_call"
	BlockImage    BlockType = "image"
)

type Block struct {
	Type     BlockType `json:"type"`
	Text     string    `json:"text,omitempty"`
	ToolCall *ToolCall `json:"tool_call,omitempty"`
	Image    *Image    `json:"image,omitempty"`
	// Signature 记录 thinking 块来自服务端返回的哪个字段（reasoning_content 或 reasoning），
	// 回传历史时必须用原字段名写回。
	Signature string `json:"signature,omitempty"`
}

// Image 是 base64 编码的图片内容，不带 data: 前缀。
type Image struct {
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type Message struct {
	Role       Role    `json:"role"`
	Content    []Block `json:"content"`
	ToolCallID string  `json:"toolCallId,omitempty"`
	ToolName   string  `json:"toolName,omitempty"`
	IsError    bool    `json:"isError,omitempty"`
	Usage      Usage   `json:"usage,omitempty"`
	StopReason string  `json:"stopReason,omitempty"`
	Timestamp  int64   `json:"timestamp"`
}

type Usage struct {
	Input     int `json:"input"`
	Output    int `json:"output"`
	CacheRead int `json:"cacheRead"`
	Total     int `json:"total"`
}

const (
	StopStop      = "stop"
	StopToolCalls = "tool_calls"
	StopLength    = "length"
	StopError     = "error"
)

func UserMessage(text string) Message {
	return Message{
		Role:      RoleUser,
		Content:   []Block{{Type: BlockText, Text: text}},
		Timestamp: time.Now().UnixMilli(),
	}
}

// Text 返回所有 text 块的拼接，忽略 thinking 和 tool call。
func (m Message) Text() string {
	var b strings.Builder
	for _, block := range m.Content {
		if block.Type == BlockText {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

func (m Message) Images() []Image {
	var images []Image
	for _, block := range m.Content {
		if block.Type == BlockImage && block.Image != nil {
			images = append(images, *block.Image)
		}
	}
	return images
}

func (m Message) ToolCalls() []ToolCall {
	var calls []ToolCall
	for _, block := range m.Content {
		if block.Type == BlockToolCall && block.ToolCall != nil {
			calls = append(calls, *block.ToolCall)
		}
	}
	return calls
}
