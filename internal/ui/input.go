package ui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

var errInterrupt = errors.New("interrupt")

type rawEditor struct {
	in            *bufio.Reader
	out           io.Writer
	input         []rune
	renderedLines int
}

func (e *rawEditor) readLine() (string, error) {
	e.redraw()
	for {
		r, _, err := e.in.ReadRune()
		if err != nil {
			return "", err
		}
		switch r {
		case '\r':
			fmt.Fprint(e.out, "\r\n")
			return string(e.input), nil
		case '\n':
			e.input = append(e.input, '\n')
			e.redraw()
		case 3: // Ctrl+C
			fmt.Fprint(e.out, "\r\n")
			return "", errInterrupt
		case 4: // Ctrl+D
			if len(e.input) == 0 {
				fmt.Fprint(e.out, "\r\n")
				return "", io.EOF
			}
		case 127, 8: // Backspace
			if len(e.input) > 0 {
				e.input = e.input[:len(e.input)-1]
				e.redraw()
			}
		case 27: // ESC
			e.skipEscape()
		default:
			if r >= 32 {
				e.input = append(e.input, r)
				e.redraw()
			}
		}
	}
}

func (e *rawEditor) skipEscape() {
	r, _, err := e.in.ReadRune()
	if err != nil {
		return
	}
	switch r {
	case '[':
		// CSI：参数字节和中间字节之后是 0x40–0x7E 的终止字节。
		// 不能只读一个字符，否则 PageUp（ESC[5~）、Ctrl+方向键等
		// 序列的剩余部分会被当成普通输入插入编辑缓冲区。
		for {
			c, _, err := e.in.ReadRune()
			if err != nil {
				return
			}
			if c >= 0x40 && c <= 0x7e {
				return
			}
		}
	case 'O':
		// SS3：F1-F4 等按键后面只跟一个终止字符。
		_, _, _ = e.in.ReadRune()
	default:
		// ESC + 普通字符（Alt+键等）：已经消费了后面的字符。
	}
}

func (e *rawEditor) redraw() {
	if e.renderedLines > 0 {
		fmt.Fprintf(e.out, "\x1b[%dA", e.renderedLines)
	}
	fmt.Fprint(e.out, "\r\x1b[J")
	text := strings.ReplaceAll(string(e.input), "\n", "\r\n  ")
	fmt.Fprintf(e.out, "> %s", text)
	e.renderedLines = strings.Count(string(e.input), "\n")
}

func (l *Line) readRawLine() (string, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", err
	}
	defer term.Restore(fd, state)

	if l.rawReader == nil {
		l.rawReader = bufio.NewReader(os.Stdin)
	}
	editor := &rawEditor{in: l.rawReader, out: l.out}
	return editor.readLine()
}
