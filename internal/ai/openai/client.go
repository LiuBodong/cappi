package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
)

type Config struct {
	APIKey                  string
	BaseURL                 string
	Model                   string
	MaxTokens               int
	Temperature             *float64 // nil 表示不发送，由服务端决定
	Stream                  *bool    // nil 或 true 走流式，false 走非流式
	MaxTokensField          string   // max_completion_tokens 或 max_tokens
	StreamUsage             bool
	Reasoning               bool
	NonNullAssistantContent bool
	ToolResultName          bool
	ExtraHeaders            map[string]string
	ExtraBody               map[string]json.RawMessage
	ThinkingPath            string // 思考参数路径，缺省 reasoning_effort
	ThinkingLevels          map[string]json.RawMessage
}

type Client struct {
	cfg        Config
	httpClient *http.Client
	endpoint   string
}

func New(cfg Config) *Client {
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	return &Client{
		cfg:        cfg,
		httpClient: &http.Client{},
		endpoint:   strings.TrimRight(baseURL, "/") + "/chat/completions",
	}
}

func (c *Client) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	streaming := c.cfg.Stream == nil || *c.cfg.Stream
	body := map[string]any{
		"model":    c.cfg.Model,
		"messages": toMessages(req, c.cfg),
	}
	if c.cfg.Temperature != nil {
		body["temperature"] = *c.cfg.Temperature
	}
	if len(req.Tools) > 0 {
		tools, err := toTools(req.Tools)
		if err != nil {
			return ai.Message{}, err
		}
		body["tools"] = tools
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = c.cfg.MaxTokens
	}
	if c.cfg.MaxTokensField == "max_tokens" {
		body["max_tokens"] = maxTokens
	} else {
		body["max_completion_tokens"] = maxTokens
	}
	if streaming {
		body["stream"] = true
		if c.cfg.StreamUsage {
			body["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	if extra := c.customParams(req); len(extra) > 0 {
		for key, value := range extra {
			body[key] = value
		}
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return ai.Message{}, err
	}
	if !streaming {
		return c.chatOnce(ctx, payload, onDelta)
	}
	return c.chatStream(ctx, payload, onDelta)
}

func (c *Client) newRequest(ctx context.Context, payload []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	for key, value := range c.cfg.ExtraHeaders {
		req.Header.Set(key, value)
	}
	return req, nil
}

func (c *Client) chatStream(ctx context.Context, payload []byte, onDelta func(ai.Delta)) (ai.Message, error) {
	req, err := c.newRequest(ctx, payload)
	if err != nil {
		return ai.Message{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ai.Message{}, mapError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return ai.Message{}, responseError(resp)
	}

	// 个别兼容端点即便开了 stream 也可能直接返回 JSON。
	if contentType := strings.ToLower(resp.Header.Get("Content-Type")); strings.Contains(contentType, "application/json") {
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			if ctx.Err() != nil {
				return ai.Message{}, ctx.Err()
			}
			return ai.Message{}, mapError(err)
		}
		return c.decodeMessage(data, onDelta)
	}

	reader := bufio.NewReader(resp.Body)
	var text, thinking strings.Builder
	thinkingField := ""
	calls := map[int]*toolCallAcc{}
	stopReason := ""
	var usage ai.Usage

	emit := func(d ai.Delta) {
		if onDelta != nil {
			onDelta(d)
		}
	}

	done := false
	for !done {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if data == "[DONE]" {
					done = true
				} else if data != "" {
					var chunk chatChunk
					if err := json.Unmarshal([]byte(data), &chunk); err != nil {
						return ai.Message{}, mapError(err)
					}
					for _, choice := range chunk.Choices {
						delta := choice.Delta
						if delta.Content != "" {
							text.WriteString(delta.Content)
							emit(ai.Delta{Kind: ai.DeltaText, Text: delta.Content})
						}
						if c.cfg.Reasoning {
							// DeepSeek 叫 reasoning_content，vLLM 系的端点常叫 reasoning，两个都试。
							if delta.ReasoningContent != "" {
								if thinkingField == "" {
									thinkingField = "reasoning_content"
								}
								thinking.WriteString(delta.ReasoningContent)
								emit(ai.Delta{Kind: ai.DeltaThinking, Text: delta.ReasoningContent})
							} else if delta.Reasoning != "" {
								if thinkingField == "" {
									thinkingField = "reasoning"
								}
								thinking.WriteString(delta.Reasoning)
								emit(ai.Delta{Kind: ai.DeltaThinking, Text: delta.Reasoning})
							}
						}
						for _, tc := range delta.ToolCalls {
							acc := calls[tc.Index]
							if acc == nil {
								acc = &toolCallAcc{}
								calls[tc.Index] = acc
							}
							if tc.ID != "" {
								acc.id = tc.ID
							}
							if tc.Function.Name != "" {
								acc.name += tc.Function.Name
							}
							acc.args.WriteString(tc.Function.Arguments)
							emit(ai.Delta{Kind: ai.DeltaToolArgs, Index: tc.Index, Text: tc.Function.Arguments})
						}
						if choice.FinishReason != "" {
							stopReason = mapStopReason(choice.FinishReason, len(calls) > 0)
						}
					}
					if chunk.Usage != nil && chunk.Usage.TotalTokens > 0 {
						usage = usageFrom(chunk.Usage)
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return ai.Message{}, ctx.Err()
			}
			return ai.Message{}, mapError(readErr)
		}
	}

	msg := ai.Message{
		Role:       ai.RoleAssistant,
		StopReason: stopReason,
		Usage:      usage,
		Timestamp:  time.Now().UnixMilli(),
	}
	if thinking.Len() > 0 {
		msg.Content = append(msg.Content, ai.Block{Type: ai.BlockThinking, Text: thinking.String(), Signature: thinkingField})
	}
	if text.Len() > 0 {
		msg.Content = append(msg.Content, ai.Block{Type: ai.BlockText, Text: text.String()})
	}

	indexes := make([]int, 0, len(calls))
	for idx := range calls {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)
	for _, idx := range indexes {
		acc := calls[idx]
		msg.Content = append(msg.Content, ai.Block{
			Type: ai.BlockToolCall,
			ToolCall: &ai.ToolCall{
				ID:        acc.id,
				Name:      acc.name,
				Arguments: json.RawMessage(acc.args.String()),
			},
		})
	}

	if msg.StopReason == "" {
		if len(calls) > 0 {
			msg.StopReason = ai.StopToolCalls
		} else {
			msg.StopReason = ai.StopStop
		}
	}
	return msg, nil
}

// chatOnce 走非流式请求，解析完整响应后在回调里按顺序补发一次 delta，
// 保持与流式路径相同的 UI 事件顺序。
func (c *Client) chatOnce(ctx context.Context, payload []byte, onDelta func(ai.Delta)) (ai.Message, error) {
	req, err := c.newRequest(ctx, payload)
	if err != nil {
		return ai.Message{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ai.Message{}, mapError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return ai.Message{}, responseError(resp)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return ai.Message{}, ctx.Err()
		}
		return ai.Message{}, mapError(err)
	}
	return c.decodeMessage(data, onDelta)
}

func (c *Client) decodeMessage(data []byte, onDelta func(ai.Delta)) (ai.Message, error) {
	var resp chatResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return ai.Message{}, mapError(err)
	}
	msg := ai.Message{
		Role:      ai.RoleAssistant,
		Timestamp: time.Now().UnixMilli(),
	}
	if resp.Usage != nil && resp.Usage.TotalTokens > 0 {
		msg.Usage = usageFrom(resp.Usage)
	}
	if len(resp.Choices) == 0 {
		msg.StopReason = ai.StopStop
		return msg, nil
	}
	choice := resp.Choices[0]
	message := choice.Message

	thinkingText, thinkingField := "", ""
	if c.cfg.Reasoning {
		if message.ReasoningContent != "" {
			thinkingText, thinkingField = message.ReasoningContent, "reasoning_content"
		} else if message.Reasoning != "" {
			thinkingText, thinkingField = message.Reasoning, "reasoning"
		}
	}
	if thinkingText != "" {
		msg.Content = append(msg.Content, ai.Block{Type: ai.BlockThinking, Text: thinkingText, Signature: thinkingField})
	}
	if message.Content != "" {
		msg.Content = append(msg.Content, ai.Block{Type: ai.BlockText, Text: message.Content})
	}

	var toolIndex int
	for _, tc := range message.ToolCalls {
		if tc.Type != "" && tc.Type != "function" {
			continue
		}
		msg.Content = append(msg.Content, ai.Block{
			Type: ai.BlockToolCall,
			ToolCall: &ai.ToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: json.RawMessage(tc.Function.Arguments),
			},
		})
		toolIndex++
	}
	msg.StopReason = mapStopReason(choice.FinishReason, toolIndex > 0)

	if onDelta != nil {
		if thinkingText != "" {
			onDelta(ai.Delta{Kind: ai.DeltaThinking, Text: thinkingText})
		}
		if message.Content != "" {
			onDelta(ai.Delta{Kind: ai.DeltaText, Text: message.Content})
		}
		var i int
		for _, tc := range message.ToolCalls {
			if tc.Type != "" && tc.Type != "function" {
				continue
			}
			onDelta(ai.Delta{Kind: ai.DeltaToolArgs, Index: i, Text: tc.Function.Arguments})
			i++
		}
	}
	return msg, nil
}

func usageFrom(u *chatUsage) ai.Usage {
	return ai.Usage{
		Input:     u.PromptTokens,
		Output:    u.CompletionTokens,
		CacheRead: u.PromptTokensDetails.CachedTokens,
		Total:     u.TotalTokens,
	}
}

// customParams 合并静态 extraBody 与当前思考等级对应的参数，
// 思考参数后写入，路径相同则覆盖 extraBody 的值。
func (c *Client) customParams(req ai.Request) map[string]any {
	extra := make(map[string]any, len(c.cfg.ExtraBody)+1)
	for key, raw := range c.cfg.ExtraBody {
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			continue
		}
		extra[key] = value
	}
	if req.ThinkingLevel != "" && len(c.cfg.ThinkingLevels) > 0 {
		if raw, ok := c.cfg.ThinkingLevels[req.ThinkingLevel]; ok && len(raw) > 0 {
			var value any
			if err := json.Unmarshal(raw, &value); err == nil {
				path := c.cfg.ThinkingPath
				if path == "" {
					path = "reasoning_effort"
				}
				setPath(extra, path, value)
			}
		}
	}
	if len(extra) == 0 {
		return nil
	}
	return extra
}

// setPath 把 value 写到点号分隔的路径上，中间缺失的层级自动创建为对象。
func setPath(target map[string]any, path string, value any) {
	parts := strings.Split(path, ".")
	if len(parts) == 0 {
		return
	}
	cur := target
	for _, part := range parts[:len(parts)-1] {
		if part == "" {
			continue
		}
		next, ok := cur[part].(map[string]any)
		if !ok {
			next = make(map[string]any)
			cur[part] = next
		}
		cur = next
	}
	last := parts[len(parts)-1]
	if last == "" {
		return
	}
	cur[last] = value
}

type toolCallAcc struct {
	id   string
	name string
	args strings.Builder
}

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *chatUsage `json:"usage"`
}

type chatResponse struct {
	Choices []struct {
		FinishReason string              `json:"finish_reason"`
		Message      chatResponseMessage `json:"message"`
	} `json:"choices"`
	Usage *chatUsage `json:"usage"`
}

type chatResponseMessage struct {
	Content          string                 `json:"content"`
	ReasoningContent string                 `json:"reasoning_content"`
	Reasoning        string                 `json:"reasoning"`
	ToolCalls        []chatResponseToolCall `json:"tool_calls"`
}

type chatResponseToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func mapStopReason(reason string, hasTools bool) string {
	switch reason {
	case "stop":
		return ai.StopStop
	case "tool_calls", "function_call":
		return ai.StopToolCalls
	case "length":
		return ai.StopLength
	case "content_filter":
		return ai.StopError
	default:
		if hasTools {
			return ai.StopToolCalls
		}
		return ai.StopStop
	}
}

func responseError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	msg := extractErrorMessage(data)
	if msg == "" {
		msg = strings.TrimSpace(string(data))
	}
	if msg == "" {
		msg = resp.Status
	}
	providerErr := &ai.ProviderError{
		StatusCode: resp.StatusCode,
		Message:    msg,
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		providerErr.Retryable = true
		providerErr.RetryAfter = retryAfter(resp)
	case resp.StatusCode >= http.StatusInternalServerError:
		providerErr.Retryable = true
	}
	return providerErr
}

func extractErrorMessage(data []byte) string {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(data, &envelope) != nil {
		return ""
	}
	if raw, ok := envelope["error"]; ok {
		var obj struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &obj) == nil && obj.Message != "" {
			return obj.Message
		}
		var text string
		if json.Unmarshal(raw, &text) == nil && text != "" {
			return text
		}
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &obj) == nil && obj.Message != "" {
		return obj.Message
	}
	return ""
}

func mapError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &ai.ProviderError{Message: err.Error(), Retryable: true}
}

func retryAfter(resp *http.Response) time.Duration {
	if resp == nil {
		return 0
	}
	value := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
		return 0
	}
	if when, err := http.ParseTime(value); err == nil {
		if wait := time.Until(when); wait > 0 {
			return wait
		}
	}
	return 0
}
