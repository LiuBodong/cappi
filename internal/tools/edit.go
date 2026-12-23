package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/LiuBodong/cappi/internal/ai"
)

var editSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string"},
    "edits": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "oldText": {"type": "string"},
          "newText": {"type": "string"}
        },
        "required": ["oldText", "newText"]
      }
    }
  },
  "required": ["path", "edits"]
}`)

type Edit struct {
	cwd string
}

func NewEdit(cwd string) *Edit {
	return &Edit{cwd: cwd}
}

func (t *Edit) Name() string { return "edit" }

func (t *Edit) Description() string {
	return "Make precise file edits with exact text replacement. Each oldText must match exactly once. Batch multiple edits to one file in a single call."
}

func (t *Edit) Schema() json.RawMessage { return editSchema }

func (t *Edit) Snippet() string { return "Make precise file edits with exact text replacement" }

func (t *Edit) Guidelines() []string {
	return []string{"Use edit for targeted changes. Batch changes to one file in a single call."}
}

func (t *Edit) Sequential() bool { return false }

type editArgs struct {
	Path  string     `json:"path"`
	Edits []editItem `json:"edits"`
}

type editItem struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

type replacement struct {
	index int
	old   string
	new   string
}

func (t *Edit) Run(ctx context.Context, call ai.ToolCall, out func(Partial)) (Result, error) {
	var args editArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return ErrorResult("edit: invalid arguments: %v", err), nil
	}
	if args.Path == "" {
		return ErrorResult("edit: path is required"), nil
	}
	if len(args.Edits) == 0 {
		return ErrorResult("edit: edits is required"), nil
	}

	path, err := Resolve(t.cwd, args.Path)
	if err != nil {
		return ErrorResult("edit: %v", err), nil
	}

	unlock := lockFile(path)
	defer unlock()

	data, err := os.ReadFile(path)
	if err != nil {
		return ErrorResult("edit: %v", err), nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return ErrorResult("edit: %v", err), nil
	}

	hasBOM := bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if hasBOM {
		data = data[3:]
	}
	hasCRLF := bytes.Contains(data, []byte("\r\n"))
	content := string(data)
	if hasCRLF {
		content = strings.ReplaceAll(content, "\r\n", "\n")
	}

	replacements := make([]replacement, 0, len(args.Edits))
	for i, edit := range args.Edits {
		if edit.OldText == "" {
			return ErrorResult("edit: edits[%d].oldText is empty", i), nil
		}
		count := strings.Count(content, edit.OldText)
		switch count {
		case 0:
			return ErrorResult("edit: oldText not found in %s: %q", args.Path, preview(edit.OldText)), nil
		case 1:
		default:
			return ErrorResult("edit: oldText found %d times in %s; add more context: %q", count, args.Path, preview(edit.OldText)), nil
		}
		replacements = append(replacements, replacement{
			index: strings.Index(content, edit.OldText),
			old:   edit.OldText,
			new:   edit.NewText,
		})
	}

	sort.Slice(replacements, func(i, j int) bool { return replacements[i].index < replacements[j].index })
	for i := 1; i < len(replacements); i++ {
		prev := replacements[i-1]
		if prev.index+len(prev.old) > replacements[i].index {
			return ErrorResult("edit: edits overlap in %s", args.Path), nil
		}
	}

	sort.Slice(replacements, func(i, j int) bool { return replacements[i].index > replacements[j].index })
	for _, repl := range replacements {
		content = content[:repl.index] + repl.new + content[repl.index+len(repl.old):]
	}

	if hasCRLF {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	outData := []byte(content)
	if hasBOM {
		outData = append([]byte{0xEF, 0xBB, 0xBF}, outData...)
	}
	if err := writeFileAtomic(path, outData, info.Mode().Perm()); err != nil {
		return ErrorResult("edit: %v", err), nil
	}

	added, removed := 0, 0
	for _, edit := range args.Edits {
		added += countTextLines(edit.NewText)
		removed += countTextLines(edit.OldText)
	}
	return Result{
		Content: []ai.Block{{Type: ai.BlockText, Text: fmt.Sprintf("Successfully edited %s (%d replacements)", args.Path, len(args.Edits))}},
		Details: map[string]any{"replacements": len(args.Edits), "added": added, "removed": removed},
	}, nil
}

func preview(s string) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}
