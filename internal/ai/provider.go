package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Provider interface {
	Chat(ctx context.Context, req Request, onDelta func(Delta)) (Message, error)
}

type Request struct {
	System          string
	Messages        []Message
	Tools           []ToolDeclaration
	MaxTokens       int
	ReasoningEffort string
}

type ToolDeclaration struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

type ProviderError struct {
	StatusCode int
	Message    string
	RetryAfter time.Duration
	Retryable  bool
}

func (e *ProviderError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("openai %d: %s", e.StatusCode, e.Message)
	}
	return "openai: " + e.Message
}

func Retryable(err error) bool {
	var providerErr *ProviderError
	return errors.As(err, &providerErr) && providerErr.Retryable
}

func RetryAfter(err error) time.Duration {
	var providerErr *ProviderError
	if errors.As(err, &providerErr) {
		return providerErr.RetryAfter
	}
	return 0
}

func IsContextOverflow(err error) bool {
	var providerErr *ProviderError
	if !errors.As(err, &providerErr) {
		return false
	}
	if providerErr.StatusCode != 400 && providerErr.StatusCode != 413 {
		return false
	}
	message := strings.ToLower(providerErr.Message)
	for _, needle := range []string{
		"context length", "context window", "maximum context", "too many tokens",
		"prompt is too long", "input is too long", "token limit",
	} {
		if strings.Contains(message, needle) {
			return true
		}
	}
	return false
}

type DeltaKind string

const (
	DeltaText     DeltaKind = "text"
	DeltaThinking DeltaKind = "thinking"
	DeltaToolArgs DeltaKind = "tool_args"
)

type Delta struct {
	Kind  DeltaKind
	Text  string
	Index int
}
