package tools

import (
	"encoding/json"
	"strings"

	"github.com/LiuBodong/cappi/internal/ai"
)

func testCall(name, args string) ai.ToolCall {
	return ai.ToolCall{ID: "call_1", Name: name, Arguments: json.RawMessage(args)}
}

func resultText(result Result) string {
	var b strings.Builder
	for _, block := range result.Content {
		if block.Type == ai.BlockText {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}
