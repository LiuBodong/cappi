package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/LiuBodong/cappi/internal/ai"
)

var readSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "path":   {"type": "string", "description": "Path to the file to read (relative or absolute)"},
    "offset": {"type": "integer", "description": "Line number to start reading from (1-indexed)"},
    "limit":  {"type": "integer", "description": "Maximum number of lines to read"}
  },
  "required": ["path"]
}`)

type Read struct {
	cwd            string
	supportsImages bool
}

func NewRead(cwd string, supportsImages bool) *Read {
	return &Read{cwd: cwd, supportsImages: supportsImages}
}

func (t *Read) Name() string { return "read" }

func (t *Read) Description() string {
	if t.supportsImages {
		return "Read the contents of a file. Supports text files and images (png, jpeg, gif, webp, bmp). Images are sent as attachments. For text files, output is truncated to 2000 lines or 50KB (whichever is hit first). Use offset/limit for large files. When you need the full file, continue with offset until complete."
	}
	return "Read the contents of a text file. Output is truncated to 2000 lines or 50KB (whichever is hit first). Use offset/limit for large files. When you need the full file, continue with offset until complete."
}

func (t *Read) Schema() json.RawMessage { return readSchema }

func (t *Read) Snippet() string { return "Read file contents" }

func (t *Read) Guidelines() []string {
	return []string{"Use read to examine files instead of cat or sed."}
}

func (t *Read) Sequential() bool { return false }

type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (t *Read) Run(ctx context.Context, call ai.ToolCall, out func(Partial)) (Result, error) {
	var args readArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return ErrorResult("read: invalid arguments: %v", err), nil
	}
	if args.Path == "" {
		return ErrorResult("read: path is required"), nil
	}

	path, err := Resolve(t.cwd, args.Path)
	if err != nil {
		return ErrorResult("read: %v", err), nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return ErrorResult("read: %v", err), nil
	}
	if info.IsDir() {
		return ErrorResult("read: %s is a directory", args.Path), nil
	}

	f, err := os.Open(path)
	if err != nil {
		return ErrorResult("read: %v", err), nil
	}
	defer f.Close()

	head := make([]byte, 8192)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrorResult("read: %v", err), nil
	}
	if mimeType := detectImageMimeType(head[:n]); mimeType != "" {
		return t.readImage(args.Path, path, info.Size(), mimeType)
	}
	if bytes.IndexByte(head[:n], 0) >= 0 {
		return ErrorResult("read: %s looks like a binary file; use bash with file or xxd", args.Path), nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ErrorResult("read: %v", err), nil
	}

	offset := args.Offset
	if offset < 1 {
		offset = 1
	}
	start := offset - 1

	var selected []string
	selectedBytes := 0
	totalLines := 0
	firstLineBytes := 0
	stopped := false
	truncatedBy := ""
	reachedEOF := false

	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			totalLines++
			if totalLines-1 >= start && !stopped {
				switch {
				case args.Limit > 0 && len(selected) >= args.Limit:
					stopped = true
					truncatedBy = "limit"
				case len(selected) == 0 && len(line) > MaxBytes:
					firstLineBytes = len(line)
					stopped = true
					truncatedBy = "first"
				case len(selected) >= MaxLines:
					stopped = true
					truncatedBy = "lines"
				case selectedBytes+len(line) > MaxBytes:
					stopped = true
					truncatedBy = "bytes"
				default:
					selected = append(selected, line)
					selectedBytes += len(line)
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				reachedEOF = true
				break
			}
			return ErrorResult("read: %v", readErr), nil
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		// 截断条件命中时，当前读到的行已经足够判断还有下一页，不再扫描到 EOF。
		if stopped {
			break
		}
	}

	if totalLines == 0 {
		return Result{Content: []ai.Block{{Type: ai.BlockText, Text: ""}}}, nil
	}
	if start >= totalLines {
		return ErrorResult("read: offset %d is beyond end of file (%d lines total)", offset, totalLines), nil
	}
	if truncatedBy == "first" {
		lineNo := start + 1
		msg := fmt.Sprintf("[Line %d is %s, exceeds %s limit. Use bash: sed -n '%dp' %q | head -c %d]",
			lineNo, formatSize(firstLineBytes), formatSize(MaxBytes), lineNo, path, MaxBytes)
		return Result{Content: []ai.Block{{Type: ai.BlockText, Text: msg}}}, nil
	}

	text := strings.Join(selected, "")
	lastLine := start + len(selected)
	nextOffset := lastLine + 1
	hasMore := truncatedBy != ""
	remaining := 0
	if reachedEOF {
		remaining = totalLines - lastLine
	}
	if hasMore || remaining > 0 {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		switch truncatedBy {
		case "bytes":
			if reachedEOF {
				text += fmt.Sprintf("\n[Showing lines %d-%d of %d (%s limit). Use offset=%d to continue.]",
					offset, lastLine, totalLines, formatSize(MaxBytes), nextOffset)
			} else {
				text += fmt.Sprintf("\n[Showing lines %d-%d (%s limit). Use offset=%d to continue.]",
					offset, lastLine, formatSize(MaxBytes), nextOffset)
			}
		case "limit":
			if reachedEOF && remaining > 0 {
				text += fmt.Sprintf("\n[%d more lines in file. Use offset=%d to continue.]", remaining, nextOffset)
			} else {
				text += fmt.Sprintf("\n[There are more lines in file. Use offset=%d to continue.]", nextOffset)
			}
		default:
			if reachedEOF {
				text += fmt.Sprintf("\n[Showing lines %d-%d of %d. Use offset=%d to continue.]",
					offset, lastLine, totalLines, nextOffset)
			} else {
				text += fmt.Sprintf("\n[Showing lines %d-%d. Use offset=%d to continue.]",
					offset, lastLine, nextOffset)
			}
		}
	}

	details := map[string]any{"lines": len(selected)}
	if reachedEOF {
		details["totalLines"] = totalLines
	}
	if truncatedBy != "" {
		details["truncated"] = truncatedBy
	}
	return Result{
		Content: []ai.Block{{Type: ai.BlockText, Text: text}},
		Details: details,
	}, nil
}

func (t *Read) readImage(displayPath, path string, size int64, mimeType string) (Result, error) {
	if size > MaxImageFileBytes {
		return ErrorResult("read: image is %s, exceeds %s limit", formatSize(int(size)), formatSize(MaxImageFileBytes)), nil
	}
	if !t.supportsImages {
		return Result{Content: []ai.Block{{
			Type: ai.BlockText,
			Text: fmt.Sprintf("Read image file %s [%s] (%s). Current model does not accept image input.", displayPath, mimeType, formatSize(int(size))),
		}}}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return ErrorResult("read: %v", err), nil
	}
	processed, err := processImage(data, mimeType)
	if err != nil {
		return ErrorResult("read: %v", err), nil
	}

	note := fmt.Sprintf("Read image file %s [%s] (%dx%d, %s)", displayPath, processed.MIMEType, processed.Width, processed.Height, formatSize(int(size)))
	if len(processed.Hints) > 0 {
		note += "\n" + strings.Join(processed.Hints, "\n")
	}
	return Result{
		Content: []ai.Block{
			{Type: ai.BlockText, Text: note},
			{Type: ai.BlockImage, Image: &ai.Image{
				MIMEType: processed.MIMEType,
				Data:     base64.StdEncoding.EncodeToString(processed.Data),
			}},
		},
		Details: map[string]any{"image": fmt.Sprintf("%dx%d", processed.Width, processed.Height)},
	}, nil
}

// LoadImage 读取并处理图片文件，供 @图片路径 之类的输入入口复用。
func LoadImage(cwd, path string) (ai.Image, error) {
	resolved, err := Resolve(cwd, path)
	if err != nil {
		return ai.Image{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return ai.Image{}, err
	}
	if info.IsDir() {
		return ai.Image{}, fmt.Errorf("%s: is a directory", path)
	}
	if info.Size() > MaxImageFileBytes {
		return ai.Image{}, fmt.Errorf("%s: image is %s, exceeds %s limit", path, formatSize(int(info.Size())), formatSize(MaxImageFileBytes))
	}
	f, err := os.Open(resolved)
	if err != nil {
		return ai.Image{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxImageFileBytes+1))
	if err != nil {
		return ai.Image{}, err
	}
	if len(data) > MaxImageFileBytes {
		return ai.Image{}, fmt.Errorf("%s: image is %s, exceeds %s limit", path, formatSize(len(data)), formatSize(MaxImageFileBytes))
	}
	image, err := LoadImageBytes(data)
	if err != nil {
		return ai.Image{}, fmt.Errorf("%s: %w", path, err)
	}
	return image, nil
}

// LoadImageBytes 处理剪贴板等内存来源的图片。
func LoadImageBytes(data []byte) (ai.Image, error) {
	if len(data) > MaxImageFileBytes {
		return ai.Image{}, fmt.Errorf("image is %s, exceeds %s limit", formatSize(len(data)), formatSize(MaxImageFileBytes))
	}
	mimeType := detectImageMimeType(data)
	if mimeType == "" {
		return ai.Image{}, fmt.Errorf("not a supported image")
	}
	processed, err := processImage(data, mimeType)
	if err != nil {
		return ai.Image{}, err
	}
	return ai.Image{
		MIMEType: processed.MIMEType,
		Data:     base64.StdEncoding.EncodeToString(processed.Data),
	}, nil
}

func formatSize(n int) string {
	if n >= 1024*1024 {
		return fmt.Sprintf("%.1fMB", float64(n)/(1024*1024))
	}
	if n >= 1024 {
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	}
	return strconv.Itoa(n) + "B"
}
