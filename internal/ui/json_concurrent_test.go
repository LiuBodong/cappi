package ui

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/LiuBodong/cappi/internal/agent"
)

// 工具进度来自并行工具 goroutine，Emit 必须能在并发下产生完整的 JSONL 行。
func TestJSONEmitConcurrent(t *testing.T) {
	var out bytes.Buffer
	j := NewJSON(&out)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j.Emit(agent.ToolProgress{CallID: "c1", Text: "line"})
		}()
	}
	wg.Wait()

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 64 {
		t.Fatalf("lines = %d", len(lines))
	}
	for i, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %d is not valid JSON: %v", i, err)
		}
		if m["type"] != "tool_execution_update" || m["toolCallId"] != "c1" {
			t.Fatalf("line %d = %v", i, m)
		}
	}
}
