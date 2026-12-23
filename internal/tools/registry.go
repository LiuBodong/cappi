package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
)

type Partial struct {
	Text string
}

type Result struct {
	Content []ai.Block
	IsError bool
	Details map[string]any
}

type Tool interface {
	Name() string
	Description() string
	Schema() json.RawMessage
	Snippet() string
	Guidelines() []string
	Sequential() bool
	Run(ctx context.Context, call ai.ToolCall, out func(Partial)) (Result, error)
}

type Registry struct {
	tools map[string]Tool
	order []Tool

	// OnProgress 在工具运行中收到流式输出；调用方负责节流。
	OnProgress func(callID string, partial Partial)
}

func NewRegistry(list ...Tool) *Registry {
	r := &Registry{tools: make(map[string]Tool, len(list))}
	for _, tool := range list {
		r.tools[tool.Name()] = tool
		r.order = append(r.order, tool)
	}
	return r
}

func (r *Registry) Tools() []Tool {
	return r.order
}

func (r *Registry) Declarations() []ai.ToolDeclaration {
	decls := make([]ai.ToolDeclaration, 0, len(r.order))
	for _, tool := range r.order {
		decls = append(decls, ai.ToolDeclaration{
			Name:        tool.Name(),
			Description: tool.Description(),
			Parameters:  tool.Schema(),
		})
	}
	return decls
}

type CallResult struct {
	Call     ai.ToolCall
	Message  ai.Message
	Result   Result
	Err      error
	Duration time.Duration
}

func (r *Registry) RunBatch(ctx context.Context, calls []ai.ToolCall) []CallResult {
	results := make([]CallResult, len(calls))
	if r.anySequential(calls) {
		for i, call := range calls {
			results[i] = r.runOne(ctx, call)
		}
		return results
	}

	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Add(1)
		go func(i int, call ai.ToolCall) {
			defer wg.Done()
			results[i] = r.runOne(ctx, call)
		}(i, call)
	}
	wg.Wait()
	return results
}

func (r *Registry) RejectTruncated(calls []ai.ToolCall) []CallResult {
	results := make([]CallResult, 0, len(calls))
	for _, call := range calls {
		msg := ErrorResult("Tool call was not executed because the model output was truncated. Re-issue the call with complete arguments.")
		results = append(results, CallResult{
			Call:    call,
			Result:  msg,
			Message: toolMessage(call, msg),
		})
	}
	return results
}

func (r *Registry) anySequential(calls []ai.ToolCall) bool {
	for _, call := range calls {
		if tool, ok := r.tools[call.Name]; ok && tool.Sequential() {
			return true
		}
	}
	return false
}

func (r *Registry) runOne(ctx context.Context, call ai.ToolCall) (res CallResult) {
	res.Call = call
	start := time.Now()
	defer func() {
		res.Duration = time.Since(start)
		if p := recover(); p != nil {
			res.Err = fmt.Errorf("tool %s panicked: %v", call.Name, p)
			res.Result = ErrorResult("%v", res.Err)
			res.Message = toolMessage(call, res.Result)
		}
	}()

	tool, ok := r.tools[call.Name]
	if !ok {
		res.Err = fmt.Errorf("unknown tool %q", call.Name)
		res.Result = ErrorResult("%v", res.Err)
		res.Message = toolMessage(call, res.Result)
		return res
	}

	var progress func(Partial)
	if r.OnProgress != nil {
		progress = func(partial Partial) { r.OnProgress(call.ID, partial) }
	}
	result, err := tool.Run(ctx, call, progress)
	if err != nil {
		res.Err = err
		result = ErrorResult("%v", err)
	}
	res.Result = result
	res.Message = toolMessage(call, result)
	return res
}

func toolMessage(call ai.ToolCall, result Result) ai.Message {
	return ai.Message{
		Role:       ai.RoleTool,
		ToolCallID: call.ID,
		ToolName:   call.Name,
		Content:    result.Content,
		IsError:    result.IsError,
		Timestamp:  time.Now().UnixMilli(),
	}
}

func ErrorResult(format string, args ...any) Result {
	return Result{
		IsError: true,
		Content: []ai.Block{{Type: ai.BlockText, Text: fmt.Sprintf(format, args...)}},
	}
}
