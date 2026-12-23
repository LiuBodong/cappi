package prompt

import (
	"strings"
	"testing"

	"github.com/LiuBodong/cappi/internal/tools"
)

func TestBuild(t *testing.T) {
	cwd := t.TempDir()
	registry := tools.NewRegistry(tools.NewRead(cwd, false), tools.NewBash(cwd))
	text := Build(registry.Tools(), nil, nil, nil)

	if strings.Contains(text, "<cwd>") {
		t.Fatalf("cwd section should be absent:\n%s", text)
	}
	if strings.Contains(text, "<skills>") {
		t.Fatalf("skills section should be absent:\n%s", text)
	}
	for _, want := range []string{"<tools>", "</tools>", "<rules>", "</rules>", "rg (ripgrep)", "fd/fdfind"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
}

func TestBuildModelSection(t *testing.T) {
	text := Build(nil, nil, nil, nil)
	if strings.Contains(text, "<model>") {
		t.Fatalf("model section should be absent when disabled:\n%s", text)
	}

	text = Build(nil, nil, nil, &ModelInfo{ID: "qwen", Provider: "local"})
	if !strings.Contains(text, "<model>\nYou are powered by the model qwen (provider: local).\n</model>") {
		t.Fatalf("missing model section:\n%s", text)
	}

	text = Build(nil, nil, nil, &ModelInfo{ID: "qwen", Name: "Qwen 4", Provider: "local"})
	if !strings.Contains(text, "You are powered by the model Qwen 4 (id: qwen, provider: local).") {
		t.Fatalf("missing model name and id:\n%s", text)
	}

	text = Build(nil, nil, nil, &ModelInfo{ID: "qwen", Name: "qwen", Provider: "local"})
	if !strings.Contains(text, "You are powered by the model qwen (provider: local).") {
		t.Fatalf("same name and id should only show provider:\n%s", text)
	}
}

func TestBuildSkillsSection(t *testing.T) {
	cwd := t.TempDir()
	registry := tools.NewRegistry(tools.NewRead(cwd, false))
	instructions := []ProjectInstructions{{Path: "/project/AGENTS.md", Content: "rules here"}}
	skills := []Skill{{
		Name:        "pdf-tools",
		Description: "Extract text from PDFs.",
		Path:        "/home/user/.agents/skills/pdf-tools/SKILL.md",
	}}

	text := Build(registry.Tools(), instructions, skills, nil)

	contextEnd := strings.Index(text, "</project_context>")
	skillsStart := strings.Index(text, "<skills>")
	if contextEnd < 0 || skillsStart < 0 {
		t.Fatalf("missing sections:\n%s", text)
	}
	if skillsStart < contextEnd {
		t.Fatalf("skills section should follow project_context:\n%s", text)
	}
	for _, want := range []string{
		"<available_skills>",
		"<name>pdf-tools</name>",
		"<description>Extract text from PDFs.</description>",
		"<location>/home/user/.agents/skills/pdf-tools/SKILL.md</location>",
		"</skills>",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
}
