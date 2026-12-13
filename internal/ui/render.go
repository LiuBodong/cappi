package ui

import (
	"fmt"
	"io"
	"strings"
)

const (
	codeBackground = "\x1b[48;5;236m"
	ansiReset      = "\x1b[0m"
)

type Renderer struct {
	out    io.Writer
	color  bool
	buf    strings.Builder
	inCode bool
	fence  string
}

func NewRenderer(out io.Writer, color bool) *Renderer {
	return &Renderer{out: out, color: color}
}

func (r *Renderer) Reset() {
	r.buf.Reset()
	r.inCode = false
	r.fence = ""
}

func (r *Renderer) Write(text string) {
	r.buf.WriteString(text)
	for {
		s := r.buf.String()
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			break
		}
		line := s[:i]
		r.buf.Reset()
		r.buf.WriteString(s[i+1:])
		r.writeLine(line)
	}
}

func (r *Renderer) Flush() {
	if r.buf.Len() > 0 {
		line := r.buf.String()
		r.buf.Reset()
		r.writeLine(line)
	}
	if r.inCode {
		r.inCode = false
		r.fence = ""
		fmt.Fprintln(r.out)
	}
}

func (r *Renderer) writeLine(line string) {
	if fence, ok := fenceMarker(strings.TrimSpace(line)); ok {
		if r.inCode {
			if fence == r.fence {
				r.inCode = false
				r.fence = ""
				fmt.Fprintln(r.out)
				return
			}
		} else {
			r.inCode = true
			r.fence = fence
			fmt.Fprintln(r.out)
			return
		}
	}

	if r.inCode {
		if line == "" {
			fmt.Fprintln(r.out)
			return
		}
		if r.color {
			fmt.Fprintf(r.out, "%s  %s%s\n", codeBackground, line, ansiReset)
		} else {
			fmt.Fprintf(r.out, "  %s\n", line)
		}
		return
	}

	fmt.Fprintln(r.out, line)
}

func fenceMarker(trimmed string) (string, bool) {
	if strings.HasPrefix(trimmed, "```") {
		return "```", true
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return "~~~", true
	}
	return "", false
}
