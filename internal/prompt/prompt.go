package prompt

import (
	"fmt"
	"strings"

	"cappi/internal/tools"
)

func Build(toolList []tools.Tool, instructions []ProjectInstructions, skills []Skill) string {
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
	return b.String()
}
