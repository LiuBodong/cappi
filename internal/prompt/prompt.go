package prompt

import (
	"fmt"
	"strings"

	"github.com/LiuBodong/cappi/internal/tools"
)

// ModelInfo 是写入系统提示词的当前模型信息。
type ModelInfo struct {
	ID       string
	Name     string
	Provider string
}

func Build(toolList []tools.Tool, instructions []ProjectInstructions, skills []Skill, model *ModelInfo) string {
	var b strings.Builder
	b.WriteString("You are cappi, a coding assistant running in the terminal. Help users inspect files, run commands, and modify code.\n\n")

	b.WriteString("<tools>\n")
	for _, tool := range toolList {
		fmt.Fprintf(&b, "- %s: %s\n", tool.Name(), tool.Snippet())
	}
	b.WriteString("</tools>\n\n")

	b.WriteString("<rules>\n")
	for _, tool := range toolList {
		for _, guideline := range tool.Guidelines() {
			fmt.Fprintf(&b, "- %s\n", guideline)
		}
	}
	b.WriteString("- Prefer dedicated tools over shell equivalents when they exist.\n")
	b.WriteString("- Be concise in your responses.\n")
	b.WriteString("- Show file paths clearly when working with files.\n")
	b.WriteString("</rules>\n")

	if len(instructions) > 0 {
		b.WriteString("\n<project_context>\n")
		for _, instruction := range instructions {
			fmt.Fprintf(&b, "<project_instructions path=%q>\n%s\n</project_instructions>\n",
				instruction.Path, instruction.Content)
		}
		b.WriteString("</project_context>\n")
	}

	if section := formatSkills(skills); section != "" {
		b.WriteString("\n<skills>\n")
		b.WriteString(section)
		b.WriteString("</skills>\n")
	}

	if section := modelSection(model); section != "" {
		b.WriteString("\n<model>\n")
		b.WriteString(section)
		b.WriteString("\n</model>\n")
	}
	return b.String()
}

// modelSection 生成带有模型名称的提示词块。
// 模型自带的 name 与 id 不同时才同时写出 id，与 pi 的 model 段一致。
func modelSection(model *ModelInfo) string {
	if model == nil {
		return ""
	}
	id := strings.TrimSpace(model.ID)
	name := strings.TrimSpace(model.Name)
	provider := strings.TrimSpace(model.Provider)
	if name == "" {
		name = id
	}
	if name == "" {
		return ""
	}
	details := "provider: " + provider
	if name != id && id != "" {
		details = fmt.Sprintf("id: %s, provider: %s", id, provider)
	}
	return fmt.Sprintf("You are powered by the model %s (%s).", name, details)
}
