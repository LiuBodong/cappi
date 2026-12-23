package openai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	oai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"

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
	cfg         Config
	completions oai.ChatCompletionService
}

func New(cfg Config) *Client {
	opts := append(oai.DefaultClientOptions(), option.WithAPIKey(cfg.APIKey), option.WithMaxRetries(0))
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	for k, v := range cfg.ExtraHeaders {
		opts = append(opts, option.WithHeader(k, v))
	}
	return &Client{cfg: cfg, completions: oai.NewChatCompletionService(opts...)}
}

func (c *Client) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	streaming := c.cfg.Stream == nil || *c.cfg.Stream
	params := oai.ChatCompletionNewParams{
		Model:    shared.ChatModel(c.cfg.Model),
		Messages: toMessages(req, c.cfg),
	}
	if c.cfg.Temperature != nil {
		params.Temperature = oai.Float(*c.cfg.Temperature)
	}
	if len(req.Tools) > 0 {
		tools, err := toTools(req.Tools)
		if err != nil {
			return ai.Message{}, err
		}
		params.Tools = tools
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = c.cfg.MaxTokens
	}
	if c.cfg.MaxTokensField == "max_tokens" {
		params.MaxTokens = oai.Int(int64(maxTokens))
	} else {
		params.MaxCompletionTokens = oai.Int(int64(maxTokens))
	}
	if streaming && c.cfg.StreamUsage {
		params.StreamOptions = oai.ChatCompletionStreamOptionsParam{
			IncludeUsage: oai.Bool(true),
		}
	}
	if extra := c.customParams(req); len(extra) > 0 {
		params.SetExtraFields(extra)
	}

	if !streaming {
		return c.chatOnce(ctx, params, onDelta)
	}

	stream := c.completions.NewStreaming(ctx, params)
	defer stream.Close()

	var text, thinking strings.Builder
	thinkingField := ""
	calls := map[int64]*toolCallAcc{}
	stopReason := ""
	var usage ai.Usage

	emit := func(d ai.Delta) {
		if onDelta != nil {
			onDelta(d)
		}
	}

	for stream.Next() {
		chunk := stream.Current()
		if len(chunk.Choices) > 0 {
			choice := chunk.Choices[0]
			delta := choice.Delta

			if delta.Content != "" {
				text.WriteString(delta.Content)
				emit(ai.Delta{Kind: ai.DeltaText, Text: delta.Content})
			}

			if c.cfg.Reasoning {
				// ExtraFields 里的字段 Valid() 为 false，但 Raw() 仍可读，直接解析。
				// DeepSeek 叫 reasoning_content，vLLM 系的端点常叫 reasoning，两个都试。
				for _, key := range []string{"reasoning_content", "reasoning"} {
					f, ok := delta.JSON.ExtraFields[key]
					if !ok {
						continue
					}
					var s string
					if json.Unmarshal([]byte(f.Raw()), &s) == nil && s != "" {
						if thinkingField == "" {
							thinkingField = key
						}
						thinking.WriteString(s)
						emit(ai.Delta{Kind: ai.DeltaThinking, Text: s})
						break
					}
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
				emit(ai.Delta{Kind: ai.DeltaToolArgs, Index: int(tc.Index), Text: tc.Function.Arguments})
			}

			if choice.FinishReason != "" {
				stopReason = mapStopReason(choice.FinishReason, len(calls) > 0)
			}
		}

		if chunk.Usage.TotalTokens > 0 {
			usage = ai.Usage{
				Input:     int(chunk.Usage.PromptTokens),
				Output:    int(chunk.Usage.CompletionTokens),
				CacheRead: int(chunk.Usage.PromptTokensDetails.CachedTokens),
				Total:     int(chunk.Usage.TotalTokens),
			}
		}
	}
	if err := stream.Err(); err != nil {
		return ai.Message{}, mapError(err)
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

	indexes := make([]int64, 0, len(calls))
	for idx := range calls {
		indexes = append(indexes, idx)
	}
	sort.Slice(indexes, func(i, j int) bool { return indexes[i] < indexes[j] })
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
func (c *Client) chatOnce(ctx context.Context, params oai.ChatCompletionNewParams, onDelta func(ai.Delta)) (ai.Message, error) {
	resp, err := c.completions.New(ctx, params)
	if err != nil {
		return ai.Message{}, mapError(err)
	}
	msg := ai.Message{
		Role:      ai.RoleAssistant,
		Timestamp: time.Now().UnixMilli(),
	}
	if resp.Usage.TotalTokens > 0 {
		msg.Usage = ai.Usage{
			Input:     int(resp.Usage.PromptTokens),
			Output:    int(resp.Usage.CompletionTokens),
			CacheRead: int(resp.Usage.PromptTokensDetails.CachedTokens),
			Total:     int(resp.Usage.TotalTokens),
		}
	}
	if len(resp.Choices) == 0 {
		msg.StopReason = ai.StopStop
		return msg, nil
	}
	choice := resp.Choices[0]
	message := choice.Message

	thinkingText, thinkingField := thinkingContent(message, c.cfg.Reasoning)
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

// thinkingContent 从非流式响应的额外字段里提取思维链，兼容 reasoning_content 与 reasoning。
func thinkingContent(message oai.ChatCompletionMessage, enabled bool) (string, string) {
	if !enabled {
		return "", ""
	}
	for _, key := range []string{"reasoning_content", "reasoning"} {
		f, ok := message.JSON.ExtraFields[key]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal([]byte(f.Raw()), &s) == nil && s != "" {
			return s, key
		}
	}
	return "", ""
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

func mapError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var apiErr *oai.Error
	if errors.As(err, &apiErr) {
		msg := apiErr.Message
		if msg == "" {
			msg = apiErr.Error()
		}
		providerErr := &ai.ProviderError{
			StatusCode: apiErr.StatusCode,
			Message:    msg,
		}
		switch {
		case apiErr.StatusCode == http.StatusTooManyRequests:
			providerErr.Retryable = true
			providerErr.RetryAfter = retryAfter(apiErr.Response)
		case apiErr.StatusCode >= 500:
			providerErr.Retryable = true
		}
		return providerErr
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
