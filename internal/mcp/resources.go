package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/LiuBodong/cappi/internal/tools"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const listSchema = `{"type":"object","properties":{"server":{"type":"string"},"cursor":{"type":"string"}},"additionalProperties":false}`
const readSchema = `{"type":"object","required":["server","uri"],"properties":{"server":{"type":"string"},"uri":{"type":"string"}},"additionalProperties":false}`

type resourceArgs struct {
	Server string `json:"server"`
	Cursor string `json:"cursor"`
	URI    string `json:"uri"`
}

func resourceTools(servers []*server, images bool) []tools.Tool {
	byName := map[string]*server{}
	var names []string
	for _, s := range servers {
		byName[s.name] = s
		names = append(names, s.name)
	}
	suffix := ". Available servers: " + strings.Join(names, ", ")
	list := func(templates bool) func(context.Context, json.RawMessage) (tools.Result, error) {
		return func(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
			var args resourceArgs
			if err := json.Unmarshal(raw, &args); err != nil {
				return tools.Result{}, err
			}
			selected := servers
			if args.Server != "" {
				s := byName[args.Server]
				if s == nil {
					return tools.Result{}, fmt.Errorf("unknown resource server %q", args.Server)
				}
				selected = []*server{s}
			} else if args.Cursor != "" {
				return tools.Result{}, errors.New("cursor requires server")
			}
			key := "resources"
			if templates {
				key = "resourceTemplates"
			}
			items := []map[string]any{}
			out := map[string]any{}
			for _, s := range selected {
				page, next, err := s.listResources(ctx, args, templates)
				if err != nil {
					return tools.Result{}, err
				}
				items = append(items, page...)
				if args.Server != "" {
					out["server"] = s.name
					if next != "" {
						out["nextCursor"] = next
					}
				}
			}
			out[key] = items
			return modelResult(&sdk.CallToolResult{StructuredContent: out}, images), nil
		}
	}
	read := func(ctx context.Context, raw json.RawMessage) (tools.Result, error) {
		var args resourceArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return tools.Result{}, err
		}
		s := byName[args.Server]
		if s == nil || args.URI == "" {
			return tools.Result{}, errors.New("a configured resource server and uri are required")
		}
		ctx, cancel := context.WithTimeout(ctx, s.config.timeout())
		defer cancel()
		r, err := s.session.ReadResource(ctx, &sdk.ReadResourceParams{URI: args.URI})
		if err != nil {
			return tools.Result{}, err
		}
		result := &sdk.CallToolResult{}
		for _, c := range r.Contents {
			result.Content = append(result.Content, &sdk.EmbeddedResource{Resource: c})
		}
		return modelResult(result, images), nil
	}
	return []tools.Tool{
		adapter{name: "list_mcp_resources", description: "List MCP resources. Specify server for a single page, then pass nextCursor as cursor" + suffix, schema: json.RawMessage(listSchema), run: list(false)},
		adapter{name: "list_mcp_resource_templates", description: "List MCP resource URI templates" + suffix, schema: json.RawMessage(listSchema), run: list(true)},
		adapter{name: "read_mcp_resource", description: "Read an MCP resource by server and URI" + suffix, schema: json.RawMessage(readSchema), run: read},
	}
}

func (s *server) listResources(ctx context.Context, args resourceArgs, templates bool) ([]map[string]any, string, error) {
	ctx, cancel := context.WithTimeout(ctx, s.config.timeout())
	defer cancel()
	var items []map[string]any
	cursor := args.Cursor
	for {
		var page any
		var next string
		if templates {
			r, err := s.session.ListResourceTemplates(ctx, &sdk.ListResourceTemplatesParams{Cursor: cursor})
			if err != nil {
				return nil, "", err
			}
			page = r.ResourceTemplates
			next = r.NextCursor
		} else {
			r, err := s.session.ListResources(ctx, &sdk.ListResourcesParams{Cursor: cursor})
			if err != nil {
				return nil, "", err
			}
			page = r.Resources
			next = r.NextCursor
		}
		data, err := json.Marshal(page)
		if err != nil {
			return nil, "", err
		}
		var entries []map[string]any
		if err = json.Unmarshal(data, &entries); err != nil {
			return nil, "", err
		}
		for _, entry := range entries {
			if entry != nil {
				delete(entry, "icons")
				entry["server"] = s.name
				items = append(items, entry)
			}
		}
		if args.Server != "" || next == "" {
			return items, next, nil
		}
		cursor = next
	}
}
