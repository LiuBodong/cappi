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

	"cappi/internal/ai"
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

	var thinking string
	for _, block := range msg.Content {
		if block.Type == ai.BlockThinking {
			thinking = block.Text
		}
	}
	if thinking != "想再" {
		t.Fatalf("thinking = %q", thinking)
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
	})
	if _, err := client.Chat(context.Background(), ai.Request{
		System:          "sys",
		Messages:        []ai.Message{ai.UserMessage("hi")},
		MaxTokens:       64,
		ReasoningEffort: "low",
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
