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
	if r == '[' || r == 'O' {
		_, _, _ = e.in.ReadRune()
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
