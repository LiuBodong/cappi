package ui

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRawEditorLines(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"enter", "abc\r", "abc"},
		{"ctrl-j", "ab\ncd\r", "ab\ncd"},
		{"backspace", "abc\x7f\r", "ab"},
		{"arrow-ignored", "ab\x1b[Dc\r", "abc"},
		{"pageup", "ab\x1b[5~c\r", "abc"},
		{"delete", "ab\x1b[3~c\r", "abc"},
		{"ctrl-arrow", "ab\x1b[1;5Ac\r", "abc"},
		{"ss3", "ab\x1bOPc\r", "abc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			editor := &rawEditor{
				in:  bufio.NewReader(strings.NewReader(tc.in)),
				out: &bytes.Buffer{},
			}
			got, err := editor.readLine()
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestRawEditorInterrupt(t *testing.T) {
	editor := &rawEditor{
		in:  bufio.NewReader(strings.NewReader("abc\x03")),
		out: &bytes.Buffer{},
	}
	if _, err := editor.readLine(); !errors.Is(err, errInterrupt) {
		t.Fatalf("err = %v", err)
	}
}

func TestRawEditorEOF(t *testing.T) {
	editor := &rawEditor{
		in:  bufio.NewReader(strings.NewReader("\x04")),
		out: &bytes.Buffer{},
	}
	if _, err := editor.readLine(); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v", err)
	}
}
