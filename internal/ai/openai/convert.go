package openai

import (
	"encoding/json"
	"fmt"

	oai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/shared"

	"cappi/internal/ai"
)

// toMessages 把内部消息映射成 Chat Completions 消息。
func toMessages(req ai.Request, cfg Config) []oai.ChatCompletionMessageParamUnion {
	msgs := make([]oai.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, oai.SystemMessage(req.System))
	}

	// Chat Completions 的 tool 消息只接受文本片段。
	// 工具结果里的图片先攒着，等这批 tool 消息结束后作为一条 user 消息附上。
	var pendingImages []ai.Image
	flushImages := func() {
		if len(pendingImages) == 0 {
			return
		}
		parts := make([]oai.ChatCompletionContentPartUnionParam, 0, len(pendingImages)+1)
		parts = append(parts, oai.ChatCompletionContentPartUnionParam{
			OfText: &oai.ChatCompletionContentPartTextParam{Text: "[Image from the read tool result above]"},
		})
		for _, img := range pendingImages {
			parts = append(parts, oai.ChatCompletionContentPartUnionParam{
				OfImageURL: &oai.ChatCompletionContentPartImageParam{
					ImageURL: oai.ChatCompletionContentPartImageImageURLParam{
						URL: "data:" + img.MIMEType + ";base64," + img.Data,
					},
				},
			})
		}
		msgs = append(msgs, oai.UserMessage(parts))
		pendingImages = nil
	}

	for _, m := range req.Messages {
		if m.Role != ai.RoleTool {
			flushImages()
		}
		switch m.Role {
		case ai.RoleUser:
			msgs = append(msgs, oai.UserMessage(m.Text()))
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

func assistantMessage(m ai.Message, nonNullContent bool) oai.ChatCompletionMessageParamUnion {
	calls := m.ToolCalls()
	if len(calls) == 0 {
		return oai.AssistantMessage(m.Text())
	}

	param := oai.ChatCompletionAssistantMessageParam{
		ToolCalls: make([]oai.ChatCompletionMessageToolCallUnionParam, 0, len(calls)),
	}
	if text := m.Text(); text != "" || nonNullContent {
		param.Content = oai.ChatCompletionAssistantMessageParamContentUnion{OfString: oai.String(text)}
	}
	for _, call := range calls {
		param.ToolCalls = append(param.ToolCalls, oai.ChatCompletionMessageToolCallUnionParam{
			OfFunction: &oai.ChatCompletionMessageFunctionToolCallParam{
				ID: call.ID,
				Function: oai.ChatCompletionMessageFunctionToolCallFunctionParam{
					Name:      call.Name,
					Arguments: string(call.Arguments),
				},
			},
		})
	}
	return oai.ChatCompletionMessageParamUnion{OfAssistant: &param}
}

func toolMessage(m ai.Message, withName bool) oai.ChatCompletionMessageParamUnion {
	param := oai.ChatCompletionToolMessageParam{
		ToolCallID: m.ToolCallID,
		Content:    oai.ChatCompletionToolMessageParamContentUnion{OfString: oai.String(m.Text())},
	}
	if withName && m.ToolName != "" {
		param.SetExtraFields(map[string]any{"name": m.ToolName})
	}
	return oai.ChatCompletionMessageParamUnion{OfTool: &param}
}

func toTools(decls []ai.ToolDeclaration) ([]oai.ChatCompletionToolUnionParam, error) {
	tools := make([]oai.ChatCompletionToolUnionParam, 0, len(decls))
	for _, decl := range decls {
		var params shared.FunctionParameters
		if len(decl.Parameters) > 0 {
			if err := json.Unmarshal(decl.Parameters, &params); err != nil {
				return nil, fmt.Errorf("tool %s: invalid schema: %w", decl.Name, err)
			}
		}
		tools = append(tools, oai.ChatCompletionToolUnionParam{
			OfFunction: &oai.ChatCompletionFunctionToolParam{
				Function: shared.FunctionDefinitionParam{
					Name:        decl.Name,
					Description: oai.String(decl.Description),
					Parameters:  params,
				},
			},
		})
	}
	return tools, nil
}
