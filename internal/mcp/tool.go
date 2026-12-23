package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

type adapter struct {
	name, description string
	schema            json.RawMessage
	run               func(context.Context, json.RawMessage) (tools.Result, error)
}

func (t adapter) Name() string            { return t.name }
func (t adapter) Description() string     { return t.description }
func (t adapter) Schema() json.RawMessage { return t.schema }
func (t adapter) Snippet() string         { line, _, _ := strings.Cut(t.description, "\n"); return line }
func (t adapter) Guidelines() []string    { return nil }
func (t adapter) Sequential() bool        { return true }
func (t adapter) Run(ctx context.Context, call ai.ToolCall, _ func(tools.Partial)) (tools.Result, error) {
	return t.run(ctx, call.Arguments)
}

var unsafeName = regexp.MustCompile(`[^a-zA-Z0-9_]`)

func serverTools(s *server, images bool, used map[string]bool) []tools.Tool {
	prefix := "mcp__" + unsafeName.ReplaceAllString(s.name, "_") + "__"
	base := func(t *sdk.Tool) string { return prefix + unsafeName.ReplaceAllString(t.Name, "_") }
	slices.SortFunc(s.listed, func(a, b *sdk.Tool) int { return strings.Compare(a.Name, b.Name) })
	counts := map[string]int{}
	for _, t := range s.listed {
		counts[base(t)]++
	}
	var list []tools.Tool
	for _, t := range s.listed {
		exposure := s.config.Exposure
		if mode, ok := s.config.ToolExposure[t.Name]; ok {
			exposure = mode
		}
		if exposure == "hidden" {
			continue
		}
		baseName := base(t)
		name := baseName
		if counts[name] > 1 || len(name) > 64 || used[name] {
			for i := 0; ; i++ {
				hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d", s.name, t.Name, i)))
				name = fmt.Sprintf("%s_%x", baseName[:min(51, len(baseName))], hash[:6])
				if !used[name] {
					break
				}
			}
		}
		used[name] = true
		schema, _ := json.Marshal(t.InputSchema)
		desc := t.Description
		if desc == "" {
			desc = fmt.Sprintf("Call %s on MCP server %s", t.Name, s.name)
		}
		list = append(list, adapter{name: name, description: desc, schema: schema, run: func(ctx context.Context, args json.RawMessage) (tools.Result, error) {
			ctx, cancel := context.WithTimeout(ctx, s.config.timeout())
			defer cancel()
			result, err := s.session.CallTool(ctx, &sdk.CallToolParams{Name: t.Name, Arguments: args})
			if err != nil {
				return tools.Result{}, err
			}
			return modelResult(result, images), nil
		}})
	}
	return list
}

func modelResult(r *sdk.CallToolResult, images bool) tools.Result {
	var text []string
	var blocks []ai.Block
	addImage := func(data []byte) {
		if !images {
			text = append(text, "[Image omitted: text-only model]")
			return
		}
		image, err := tools.LoadImageBytes(data)
		if err != nil {
			text = append(text, "[Image omitted: "+err.Error()+"]")
			return
		}
		blocks = append(blocks, ai.Block{Type: ai.BlockImage, Image: &image})
	}
	for _, content := range r.Content {
		switch c := content.(type) {
		case *sdk.TextContent:
			text = append(text, c.Text)
		case *sdk.ImageContent:
			addImage(c.Data)
		case *sdk.ResourceLink:
			text = append(text, fmt.Sprintf("%s: %s", c.Name, c.URI))
		case *sdk.EmbeddedResource:
			if v := c.Resource; v != nil {
				switch {
				case v.Blob == nil:
					text = append(text, v.Text)
				case strings.HasPrefix(v.MIMEType, "image/"):
					addImage(v.Blob)
				default:
					text = append(text, fmt.Sprintf("[Binary resource %s, %d bytes. %s]", v.URI, len(v.Blob), saveOutput(v.Blob)))
				}
			}
		default:
			text = append(text, fmt.Sprintf("[Unsupported MCP content: %T]", c))
		}
	}
	if len(r.Content) == 0 && r.StructuredContent != nil {
		data, _ := json.Marshal(r.StructuredContent)
		text = append(text, string(data))
	}
	if len(text) > 0 {
		value := strings.Join(text, "\n")
		if lim := tools.LimitText(value); lim.Truncated {
			value = lim.Content + "\n[MCP result truncated. " + saveOutput([]byte(value)) + "]"
		}
		blocks = append([]ai.Block{{Type: ai.BlockText, Text: value}}, blocks...)
	}
	return tools.Result{Content: blocks, IsError: r.IsError}
}

// Use a private temporary file so large results are still accessible via read.
func saveOutput(data []byte) string {
	f, err := os.CreateTemp("", "cappi-mcp-*")
	if err == nil {
		_, err = f.Write(data)
		closeErr := f.Close()
		if err == nil && closeErr == nil {
			return "Full output: " + f.Name()
		}
		_ = os.Remove(f.Name())
	}
	return "Could not save full output"
}
