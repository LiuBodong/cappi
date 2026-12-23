package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/session"
)

func testInfos() []session.Info {
	return []session.Info{
		{ID: "one", Messages: 2},
		{ID: "two", Messages: 3},
	}
}

func TestPickSession(t *testing.T) {
	var out bytes.Buffer
	info, err := pickSession(testInfos(), strings.NewReader("2\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if info == nil || info.ID != "two" {
		t.Fatalf("info = %+v", info)
	}
	if !strings.Contains(out.String(), "select 1-N") {
		t.Fatalf("output = %s", out.String())
	}
}

func TestPickSessionCancel(t *testing.T) {
	var out bytes.Buffer
	info, err := pickSession(testInfos(), strings.NewReader("\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if info != nil {
		t.Fatalf("info = %+v", info)
	}
}

func TestPickSessionInvalidThenValid(t *testing.T) {
	var out bytes.Buffer
	info, err := pickSession(testInfos(), strings.NewReader("x\n1\n"), &out)
	if err != nil {
		t.Fatal(err)
	}
	if info == nil || info.ID != "one" {
		t.Fatalf("info = %+v", info)
	}
	if !strings.Contains(out.String(), "invalid selection") {
		t.Fatalf("output = %s", out.String())
	}
}
