package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/bubbletea/v2"

	"github.com/LiuBodong/cappi/internal/agent"
	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/session"
	"github.com/LiuBodong/cappi/internal/tools"
)

// benchmarkHistoryModel 构造一个已有 blocks 个历史块、可稳定追加工具结果的模型。
func benchmarkHistoryModel(b *testing.B, blocks int) *Model {
	b.Helper()
	ag := agent.New(&fakeProvider{}, tools.NewRegistry(), "", 1024, 10)
	ag.AttachSession(session.NewMemory())
	m := newModel(Config{Agent: ag, Cwd: "/tmp", Version: "bench"})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.blocks = nil

	editRaw := json.RawMessage(`{"path":"foo.go","edits":[{"oldText":"alpha\nbeta\ngamma","newText":"alpha\nBETA\ngamma"}]}`)
	for i := 0; i < blocks; i++ {
		var blk *block
		switch i % 4 {
		case 0:
			blk = &block{kind: blockUser, text: fmt.Sprintf("question %d", i)}
		case 1:
			blk = &block{kind: blockAssistant, final: true, text: strings.Repeat("answer text ", 12) + fmt.Sprintf("%d", i)}
		case 2:
			blk = &block{
				kind:       blockTool,
				toolID:     fmt.Sprintf("call_%d", i),
				toolName:   "bash",
				toolArgs:   "rg pattern internal",
				toolStats:  "exit 0",
				toolOutput: strings.Repeat("output line\n", 8),
				toolDone:   true,
				toolDur:    120 * time.Millisecond,
			}
		default:
			blk = &block{
				kind:       blockTool,
				toolID:     fmt.Sprintf("call_%d", i),
				toolName:   "edit",
				toolArgs:   "foo.go",
				toolStats:  "+1 -1",
				toolRaw:    editRaw,
				toolOutput: "ok",
				toolDone:   true,
				toolDur:    80 * time.Millisecond,
			}
		}
		m.blocks = append(m.blocks, blk)
	}
	m.rebuildHistory()
	return m
}

func BenchmarkAppendToolResultAfterThousandBlocks(b *testing.B) {
	m := benchmarkHistoryModel(b, 1000)
	baseLen := len(m.blocks)
	call := ai.ToolCall{ID: "bench_call", Name: "bash", Arguments: json.RawMessage(`{"command":"echo done"}`)}
	result := tools.Result{Content: []ai.Block{{Type: ai.BlockText, Text: "done\n"}}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.blocks = m.blocks[:baseLen]
		m.endTool(agent.ToolEnd{Call: call, Result: result, Duration: 10 * time.Millisecond})
	}
}
