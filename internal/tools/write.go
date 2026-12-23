package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/LiuBodong/cappi/internal/ai"
)

var writeSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "path":    {"type": "string", "description": "Path to the file to write"},
    "content": {"type": "string", "description": "Full file content"}
  },
  "required": ["path", "content"]
}`)

type Write struct {
	cwd string
}

func NewWrite(cwd string) *Write {
	return &Write{cwd: cwd}
}

func (t *Write) Name() string { return "write" }

func (t *Write) Description() string {
	return "Create or overwrite a file with the given content. Parent directories are created automatically."
}

func (t *Write) Schema() json.RawMessage { return writeSchema }

func (t *Write) Snippet() string { return "Create or overwrite files" }

func (t *Write) Guidelines() []string {
	return []string{"Use write only for new files or complete rewrites."}
}

func (t *Write) Sequential() bool { return false }

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func countTextLines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(text, "\n"), "\n") + 1
}

func (t *Write) Run(ctx context.Context, call ai.ToolCall, out func(Partial)) (Result, error) {
	var args writeArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return ErrorResult("write: invalid arguments: %v", err), nil
	}
	if args.Path == "" {
		return ErrorResult("write: path is required"), nil
	}

	path, err := Resolve(t.cwd, args.Path)
	if err != nil {
		return ErrorResult("write: %v", err), nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return ErrorResult("write: %v", err), nil
	}

	unlock := lockFile(path)
	defer unlock()

	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}

	if err := writeFileAtomic(path, []byte(args.Content), mode); err != nil {
		return ErrorResult("write: %v", err), nil
	}
	return Result{
		Content: []ai.Block{{Type: ai.BlockText, Text: "Successfully wrote to " + args.Path}},
		Details: map[string]any{"lines": countTextLines(args.Content)},
	}, nil
}
