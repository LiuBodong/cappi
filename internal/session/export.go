package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"cappi/internal/ai"
)

// ReadEntries 读取并校验一个会话文件，返回 header 与全部条目。
func ReadEntries(path string) (Header, []Entry, error) {
	file, err := os.Open(path)
	if err != nil {
		return Header{}, nil, err
	}
	defer file.Close()

	var header Header
	var entries []Entry
	reader := bufio.NewReader(file)
	lineNo := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			lineNo++
			if lineNo == 1 {
				if err := json.Unmarshal(line, &header); err != nil {
					return Header{}, nil, fmt.Errorf("parse session header: %w", err)
				}
				if header.Type != "session" || header.Version != Version {
					return Header{}, nil, fmt.Errorf("unsupported session header: type=%q version=%d", header.Type, header.Version)
				}
			} else {
				var entry Entry
				if err := json.Unmarshal(line, &entry); err != nil {
					return Header{}, nil, fmt.Errorf("line %d: %w", lineNo, err)
				}
				entries = append(entries, entry)
			}
		}
		if readErr != nil {
			break
		}
	}
	if lineNo == 0 {
		return Header{}, nil, errors.New("empty session file")
	}
	return header, entries, nil
}

// PathEntriesPublic 返回从 leaf 回溯到根的条目。
func PathEntriesPublic(entries []Entry, leaf string) []Entry {
	return pathEntries(entries, leaf)
}

const exportStyle = `
body{font-family:ui-sans-serif,system-ui,-apple-system,Segoe UI,sans-serif;max-width:860px;margin:2rem auto;padding:0 1rem;line-height:1.55;color:#1f2430;background:#fafafa}
header{border-bottom:1px solid #ddd;padding-bottom:1rem;margin-bottom:2rem}
.msg{margin:1.5rem 0;padding:1rem;border-radius:10px}
.user{background:#e8eefc}
.assistant{background:#fff;border:1px solid #eee}
.tool{background:#f3f4f6;color:#444;font-size:.9rem}
pre{background:#f4f4f5;padding:.8rem;border-radius:8px;overflow:auto}
code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace}
.meta{color:#777;font-size:.8rem;margin-bottom:.4rem}
`

// ExportHTML 把会话渲染成独立 HTML 文件。
func ExportHTML(dst string, header Header, entries []Entry) error {
	md := goldmark.New(goldmark.WithExtensions(extension.GFM))
	var body bytes.Buffer
	title := "cappi session " + shortID(header.ID)
	body.WriteString("<!doctype html>\n<html lang=\"zh\">\n<head><meta charset=\"utf-8\">\n")
	body.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">\n")
	body.WriteString("<title>" + html.EscapeString(title) + "</title>\n")
	body.WriteString("<style>" + exportStyle + "</style>\n")
	body.WriteString("</head>\n<body>\n")
	body.WriteString("<header><h1>" + html.EscapeString(title) + "</h1><div class=\"meta\">" +
		html.EscapeString(header.Cwd) + " · " + html.EscapeString(header.Timestamp) + "</div></header>\n")

	for _, entry := range entries {
		if entry.Type == EntryCompaction {
			body.WriteString("<section class=\"msg tool\"><div class=\"meta\">compaction</div><p>" +
				html.EscapeString(entry.Summary) + "</p></section>\n")
			continue
		}
		if entry.Type != EntryMessage || entry.Message == nil {
			continue
		}
		msg := entry.Message
		class := string(msg.Role)
		if msg.Role == ai.RoleTool {
			class = "tool"
		}
		body.WriteString("<section class=\"msg " + class + "\">\n")
		body.WriteString("<div class=\"meta\">" + html.EscapeString(string(msg.Role)) + " · " +
			html.EscapeString(entry.Timestamp) + "</div>\n")
		text := msg.Text()
		if text != "" {
			if msg.Role == ai.RoleAssistant {
				var rendered bytes.Buffer
				if err := md.Convert([]byte(text), &rendered); err == nil {
					body.Write(rendered.Bytes())
				} else {
					body.WriteString("<pre>" + html.EscapeString(text) + "</pre>")
				}
			} else {
				body.WriteString("<pre>" + html.EscapeString(text) + "</pre>")
			}
		}
		for _, image := range msg.Images() {
			body.WriteString("<div class=\"meta\">[image " + html.EscapeString(image.MIMEType) + "]</div>")
		}
		body.WriteString("</section>\n")
	}
	body.WriteString("</body></html>\n")
	return os.WriteFile(dst, body.Bytes(), 0o644)
}

// ExportJSONL 原样写出 header 与条目。
func ExportJSONL(dst string, header Header, entries []Entry) error {
	file, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer file.Close()
	writer := bufio.NewWriter(file)
	data, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if _, err := writer.Write(append(data, '\n')); err != nil {
		return err
	}
	for _, entry := range entries {
		data, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		if _, err := writer.Write(append(data, '\n')); err != nil {
			return err
		}
	}
	return writer.Flush()
}

type ImportMode int

const (
	ImportContinue ImportMode = iota
	ImportFork
)

// Import 把外部会话复制到当前目录；Continue 保留 ID，Fork 生成新 ID。
func Import(home, cwd, src string, mode ImportMode) (*Manager, error) {
	header, entries, err := ReadEntries(src)
	if err != nil {
		return nil, err
	}
	if mode == ImportFork {
		id, err := newSessionID()
		if err != nil {
			return nil, err
		}
		header.ID = id
	}
	header.Cwd = cwd
	path, err := writeSession(home, cwd, header, entries)
	if err != nil {
		return nil, err
	}
	return Open(path, cwd)
}

// CloneFrom 复制当前会话的当前叶子路径为新会话。
func CloneFrom(home, cwd, src string) (*Manager, error) {
	header, entries, err := ReadEntries(src)
	if err != nil {
		return nil, err
	}
	leaf := ""
	if len(entries) > 0 {
		leaf = entries[len(entries)-1].ID
	}
	return writeClone(home, cwd, header, PathEntriesPublic(entries, leaf))
}

// CloneEntries 用给定的条目列表创建新会话，供调用方传入当前活跃路径，
// 避免磁盘最后一条记录与内存 leaf 不一致时复制错分支。
func CloneEntries(home, cwd string, entries []Entry) (*Manager, error) {
	return writeClone(home, cwd, Header{Type: "session", Version: Version}, entries)
}

func writeClone(home, cwd string, header Header, entries []Entry) (*Manager, error) {
	id, err := newSessionID()
	if err != nil {
		return nil, err
	}
	if header.Type == "" {
		header.Type = "session"
	}
	if header.Version == 0 {
		header.Version = Version
	}
	header.ID = id
	header.Cwd = cwd
	header.Timestamp = now()
	path, err := writeSession(home, cwd, header, entries)
	if err != nil {
		return nil, err
	}
	return Open(path, cwd)
}

func writeSession(home, cwd string, header Header, entries []Entry) (string, error) {
	dir := dirFor(home, cwd)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	label := time.Now().UTC().Format("20060102T150405") + "_" + header.ID
	path := filepath.Join(dir, label+fileExt)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create session %s: %w", path, err)
	}
	defer file.Close()
	writer := bufio.NewWriter(file)
	data, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	if _, err := writer.Write(append(data, '\n')); err != nil {
		return "", err
	}
	for _, entry := range entries {
		data, err := json.Marshal(entry)
		if err != nil {
			return "", err
		}
		if _, err := writer.Write(append(data, '\n')); err != nil {
			return "", err
		}
	}
	if err := writer.Flush(); err != nil {
		return "", err
	}
	return path, file.Sync()
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
