package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
)

func sseServer(t *testing.T, chunks []string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}

func TestChatStreamsTextReasoningAndUsage(t *testing.T) {
	srv := sseServer(t, []string{
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"你"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"reasoning_content":"想"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"reasoning":"再"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"content":"好"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"test","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_tokens_details":{"cached_tokens":2}}}`,
	})
	defer srv.Close()

	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
		StreamUsage:    true,
		Reasoning:      true,
	})

	var deltas []ai.Delta
	msg, err := client.Chat(context.Background(), ai.Request{
		System:    "sys",
		Messages:  []ai.Message{ai.UserMessage("hi")},
		MaxTokens: 64,
	}, func(d ai.Delta) {
		deltas = append(deltas, d)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Text(); got != "你好" {
		t.Fatalf("text = %q", got)
	}
	if msg.StopReason != ai.StopStop {
		t.Fatalf("stop reason = %q", msg.StopReason)
	}
	if msg.Usage.Total != 15 || msg.Usage.CacheRead != 2 {
		t.Fatalf("usage = %+v", msg.Usage)
	}

	var thinking, signature string
	for _, block := range msg.Content {
		if block.Type == ai.BlockThinking {
			thinking = block.Text
			signature = block.Signature
		}
	}
	if thinking != "想再" {
		t.Fatalf("thinking = %q", thinking)
	}
	if signature != "reasoning_content" {
		t.Fatalf("signature = %q", signature)
	}

	var textDeltas int
	for _, d := range deltas {
		if d.Kind == ai.DeltaText {
			textDeltas++
		}
	}
	if textDeltas != 2 {
		t.Fatalf("text deltas = %d", textDeltas)
	}
}

func TestChatReplaysReasoningContent(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
	})
	_, err := client.Chat(context.Background(), ai.Request{
		Messages: []ai.Message{
			ai.UserMessage("hi"),
			// 带文本回答的思考轮次，工具调用之外的普通回传。
			{
				Role: ai.RoleAssistant,
				Content: []ai.Block{
					{Type: ai.BlockThinking, Text: "先想一想", Signature: "reasoning_content"},
					{Type: ai.BlockText, Text: "答案"},
				},
			},
			ai.UserMessage("read it"),
			// 工具调用轮次，必须同时回传思维链。
			{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopToolCalls,
				Content: []ai.Block{
					{Type: ai.BlockThinking, Text: "要读文件", Signature: "reasoning"},
					{Type: ai.BlockToolCall, ToolCall: &ai.ToolCall{ID: "call_1", Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)}},
				},
			},
			{
				Role:       ai.RoleTool,
				ToolCallID: "call_1",
				ToolName:   "read",
				Content:    []ai.Block{{Type: ai.BlockText, Text: "data"}},
			},
			// 空思维链和未知签名的块都不回传。
			{
				Role: ai.RoleAssistant,
				Content: []ai.Block{
					{Type: ai.BlockThinking, Text: "  ", Signature: "reasoning_content"},
					{Type: ai.BlockThinking, Text: "坏签名", Signature: "not_a_field"},
					{Type: ai.BlockText, Text: "ok"},
				},
			},
		},
		Tools: []ai.ToolDeclaration{{
			Name:       "read",
			Parameters: json.RawMessage(`{"type":"object","properties":{}}`),
		}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	msgs, _ := body["messages"].([]any)
	if len(msgs) != 6 {
		t.Fatalf("messages = %v", body["messages"])
	}
	first, _ := msgs[1].(map[string]any)
	if first["reasoning_content"] != "先想一想" || first["content"] != "答案" {
		t.Fatalf("first assistant = %v", first)
	}
	second, _ := msgs[3].(map[string]any)
	if second["reasoning"] != "要读文件" {
		t.Fatalf("second assistant = %v", second)
	}
	if _, ok := second["reasoning_content"]; ok {
		t.Fatalf("reasoning_content should follow the original field name: %v", second)
	}
	if calls, _ := second["tool_calls"].([]any); len(calls) != 1 {
		t.Fatalf("tool_calls = %v", second["tool_calls"])
	}
	third, _ := msgs[5].(map[string]any)
	for _, key := range []string{"reasoning_content", "reasoning"} {
		if _, ok := third[key]; ok {
			t.Fatalf("empty thinking should not be replayed: %v", third)
		}
	}
}

func TestChatSendsExpectedRequest(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_tokens",
		StreamUsage:    true,
		ThinkingLevels: map[string]json.RawMessage{"low": json.RawMessage("\"low\"")},
	})
	if _, err := client.Chat(context.Background(), ai.Request{
		System:        "sys",
		Messages:      []ai.Message{ai.UserMessage("hi")},
		MaxTokens:     64,
		ThinkingLevel: "low",
	}, nil); err != nil {
		t.Fatal(err)
	}

	if body["model"] != "test-model" {
		t.Fatalf("model = %v", body["model"])
	}
	if body["max_tokens"] != float64(64) {
		t.Fatalf("max_tokens = %v", body["max_tokens"])
	}
	if _, ok := body["max_completion_tokens"]; ok {
		t.Fatal("max_completion_tokens should be absent")
	}
	if body["stream"] != true {
		t.Fatalf("stream = %v", body["stream"])
	}
	if _, ok := body["temperature"]; ok {
		t.Fatalf("temperature should be absent when unset: %v", body["temperature"])
	}
	if body["reasoning_effort"] != "low" {
		t.Fatalf("reasoning_effort = %v", body["reasoning_effort"])
	}
	opts, _ := body["stream_options"].(map[string]any)
	if opts["include_usage"] != true {
		t.Fatalf("stream_options = %v", body["stream_options"])
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", body["messages"])
	}
}

func TestChatMapsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key","type":"invalid_request_error","code":"invalid_api_key"}}`)
	}))
	defer srv.Close()

	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
	})
	_, err := client.Chat(context.Background(), ai.Request{
		Messages: []ai.Message{ai.UserMessage("hi")},
	}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("error = %v", err)
	}
	if ai.Retryable(err) {
		t.Fatal("401 should not be retryable")
	}
}

func TestChatMapsRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
	}))
	defer srv.Close()

	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
	})
	_, err := client.Chat(context.Background(), ai.Request{
		Messages: []ai.Message{ai.UserMessage("hi")},
	}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !ai.Retryable(err) {
		t.Fatalf("429 should be retryable: %v", err)
	}
	if got := ai.RetryAfter(err); got != 2*time.Second {
		t.Fatalf("retry after = %s", got)
	}
}

func TestChatCompatSwitches(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	client := New(Config{
		APIKey:                  "test",
		BaseURL:                 srv.URL + "/v1",
		Model:                   "test-model",
		MaxTokens:               128,
		MaxTokensField:          "max_completion_tokens",
		NonNullAssistantContent: true,
		ToolResultName:          true,
	})
	_, err := client.Chat(context.Background(), ai.Request{
		Messages: []ai.Message{
			ai.UserMessage("read"),
			{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopToolCalls,
				Content: []ai.Block{{
					Type:     ai.BlockToolCall,
					ToolCall: &ai.ToolCall{ID: "call_1", Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)},
				}},
			},
			{
				Role:       ai.RoleTool,
				ToolCallID: "call_1",
				ToolName:   "read",
				Content:    []ai.Block{{Type: ai.BlockText, Text: "data"}},
			},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	msgs, _ := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", body["messages"])
	}
	assistant, _ := msgs[1].(map[string]any)
	if assistant["content"] != "" {
		t.Fatalf("assistant content = %v", assistant["content"])
	}
	toolMsg, _ := msgs[2].(map[string]any)
	if toolMsg["name"] != "read" {
		t.Fatalf("tool name = %v", toolMsg["name"])
	}
}

func TestChatSendsToolsAndToolMessages(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
	})
	_, err := client.Chat(context.Background(), ai.Request{
		Messages: []ai.Message{
			ai.UserMessage("read it"),
			{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopToolCalls,
				Content: []ai.Block{{
					Type:     ai.BlockToolCall,
					ToolCall: &ai.ToolCall{ID: "call_1", Name: "read", Arguments: json.RawMessage(`{"path":"a.txt"}`)},
				}},
			},
			{
				Role:       ai.RoleTool,
				ToolCallID: "call_1",
				ToolName:   "read",
				Content:    []ai.Block{{Type: ai.BlockText, Text: "hello"}},
			},
		},
		Tools: []ai.ToolDeclaration{{
			Name:        "read",
			Description: "Read a file",
			Parameters:  json.RawMessage(`{"type":"object","properties":{},"required":[]}`),
		}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	tools, _ := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", body["tools"])
	}
	fn, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "read" {
		t.Fatalf("tool = %v", tools[0])
	}

	msgs, _ := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", body["messages"])
	}
	assistant, _ := msgs[1].(map[string]any)
	if assistant["role"] != "assistant" {
		t.Fatalf("assistant = %v", assistant)
	}
	calls, _ := assistant["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("tool_calls = %v", assistant["tool_calls"])
	}
	if _, ok := assistant["content"]; ok {
		t.Fatalf("assistant content should be absent: %v", assistant["content"])
	}
	toolMsg, _ := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" || toolMsg["content"] != "hello" {
		t.Fatalf("tool message = %v", toolMsg)
	}
}

func TestChatCustomParamsAndTemperature(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	temp := 0.0
	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
		Temperature:    &temp,
		ExtraBody: map[string]json.RawMessage{
			"top_k":                json.RawMessage("40"),
			"chat_template_kwargs": json.RawMessage(`{"foo":1}`),
		},
		ThinkingPath: "chat_template_kwargs.thinking",
		ThinkingLevels: map[string]json.RawMessage{
			"low": json.RawMessage("1024"),
		},
	})
	if _, err := client.Chat(context.Background(), ai.Request{
		Messages:      []ai.Message{ai.UserMessage("hi")},
		ThinkingLevel: "low",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if body["temperature"] != float64(0) {
		t.Fatalf("temperature = %v", body["temperature"])
	}
	if body["top_k"] != float64(40) {
		t.Fatalf("top_k = %v", body["top_k"])
	}
	kwargs, _ := body["chat_template_kwargs"].(map[string]any)
	if kwargs == nil || kwargs["foo"] != float64(1) || kwargs["thinking"] != float64(1024) {
		t.Fatalf("chat_template_kwargs = %v", body["chat_template_kwargs"])
	}
}

func TestChatNonStreaming(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{
			"id":"c1","object":"chat.completion","created":1,"model":"test",
			"choices":[{
				"index":0,
				"finish_reason":"tool_calls",
				"message":{
					"role":"assistant",
					"content":"hello",
					"reasoning_content":"think",
					"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]
				}
			}],
			"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_tokens_details":{"cached_tokens":2}}
		}`)
	}))
	defer srv.Close()

	stream := false
	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
		StreamUsage:    true,
		Reasoning:      true,
		Stream:         &stream,
	})
	var deltas []ai.Delta
	msg, err := client.Chat(context.Background(), ai.Request{
		Messages: []ai.Message{ai.UserMessage("hi")},
	}, func(d ai.Delta) {
		deltas = append(deltas, d)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := body["stream_options"]; ok {
		t.Fatalf("stream_options should be absent for non-streaming: %v", body["stream_options"])
	}
	if msg.Text() != "hello" {
		t.Fatalf("text = %q", msg.Text())
	}
	if msg.StopReason != ai.StopToolCalls {
		t.Fatalf("stop = %q", msg.StopReason)
	}
	if msg.Usage.Total != 15 || msg.Usage.CacheRead != 2 {
		t.Fatalf("usage = %+v", msg.Usage)
	}
	var thinking string
	for _, block := range msg.Content {
		if block.Type == ai.BlockThinking {
			thinking = block.Text
		}
	}
	if thinking != "think" {
		t.Fatalf("thinking = %q", thinking)
	}
	calls := msg.ToolCalls()
	if len(calls) != 1 || calls[0].ID != "call_1" || calls[0].Name != "read" {
		t.Fatalf("tool calls = %+v", calls)
	}
	if len(deltas) != 3 || deltas[0].Kind != ai.DeltaThinking || deltas[1].Kind != ai.DeltaText || deltas[2].Kind != ai.DeltaToolArgs {
		t.Fatalf("deltas = %+v", deltas)
	}
}

func TestChatRelocatesToolImages(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	client := New(Config{
		APIKey:         "test",
		BaseURL:        srv.URL + "/v1",
		Model:          "test-model",
		MaxTokens:      128,
		MaxTokensField: "max_completion_tokens",
	})
	_, err := client.Chat(context.Background(), ai.Request{
		Messages: []ai.Message{
			ai.UserMessage("read the image"),
			{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopToolCalls,
				Content: []ai.Block{{
					Type:     ai.BlockToolCall,
					ToolCall: &ai.ToolCall{ID: "call_1", Name: "read", Arguments: json.RawMessage(`{"path":"a.png"}`)},
				}},
			},
			{
				Role:       ai.RoleTool,
				ToolCallID: "call_1",
				ToolName:   "read",
				Content: []ai.Block{
					{Type: ai.BlockText, Text: "Read image file a.png [image/png] (1x1, 68B)"},
					{Type: ai.BlockImage, Image: &ai.Image{MIMEType: "image/png", Data: "aGVsbG8="}},
				},
			},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	msgs, _ := body["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("messages = %d", len(msgs))
	}
	last, _ := msgs[3].(map[string]any)
	if last["role"] != "user" {
		t.Fatalf("last message = %v", last)
	}
	parts, _ := last["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("parts = %v", parts)
	}
	imagePart, _ := parts[1].(map[string]any)
	if imagePart["type"] != "image_url" {
		t.Fatalf("image part = %v", imagePart)
	}
	imageURL, _ := imagePart["image_url"].(map[string]any)
	if imageURL["url"] != "data:image/png;base64,aGVsbG8=" {
		t.Fatalf("url = %v", imageURL["url"])
	}
}
