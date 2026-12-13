package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	MaxSkillNameLength        = 64
	MaxSkillDescriptionLength = 1024
)

// Skill 是一个 Agent Skills 规范里的技能：含 SKILL.md 的目录。
type Skill struct {
	Name        string
	Description string
	Path        string // SKILL.md 的绝对路径
}

type SkillsResult struct {
	Skills   []Skill
	Warnings []string
}

var skillNamePattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// LoadSkills 从项目目录和用户目录发现技能。
// 项目位置是 <cwd>/.agents/skills 及其祖先目录直到 git 仓库根；
// 用户位置是 ~/.agents/skills。先发现的同名技能优先。
func LoadSkills(cwd string) SkillsResult {
	home, _ := os.UserHomeDir()
	return loadSkills(cwd, home)
}

func loadSkills(cwd, home string) SkillsResult {
	var res SkillsResult
	seenDirs := map[string]bool{}
	seenFiles := map[string]bool{}
	byName := map[string]Skill{}

	addDir := func(dir string) {
		dir = filepath.Clean(dir)
		if seenDirs[dir] {
			return
		}
		seenDirs[dir] = true

		skills, warnings := scanSkillsDir(dir)
		res.Warnings = append(res.Warnings, warnings...)
		for _, skill := range skills {
			key := skill.Path
			if real, err := filepath.EvalSymlinks(key); err == nil {
				key = real
			}
			if seenFiles[key] {
				continue
			}
			seenFiles[key] = true

			if existing, ok := byName[skill.Name]; ok {
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"skill name %q collision: keeping %s, ignoring %s",
					skill.Name, existing.Path, skill.Path))
				continue
			}
			byName[skill.Name] = skill
			res.Skills = append(res.Skills, skill)
		}
	}

	for _, dir := range projectSkillDirs(cwd) {
		addDir(dir)
	}
	if home != "" {
		addDir(filepath.Join(home, ".agents", "skills"))
	}
	return res
}

// projectSkillDirs 返回 cwd 及祖先目录下的 .agents/skills，直到 git 仓库根（含）。
func projectSkillDirs(cwd string) []string {
	dir, err := filepath.Abs(cwd)
	if err != nil {
		dir = filepath.Clean(cwd)
	}
	var dirs []string
	for {
		dirs = append(dirs, filepath.Join(dir, ".agents", "skills"))
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return dirs
}

// scanSkillsDir 递归寻找技能。目录里有 SKILL.md 就是技能根，不再向下。
func scanSkillsDir(root string) ([]Skill, []string) {
	var skills []Skill
	var warnings []string
	visited := map[string]bool{}

	var walk func(dir string)
	walk = func(dir string) {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || visited[real] {
			return
		}
		visited[real] = true

		entries, err := os.ReadDir(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				warnings = append(warnings, fmt.Sprintf("%s: %v", dir, err))
			}
			return
		}

		for _, entry := range entries {
			if entry.Name() != "SKILL.md" {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, err := os.Stat(path)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v", path, err))
				return
			}
			if info.IsDir() {
				continue
			}
			skill, warns := loadSkillFile(path)
			warnings = append(warnings, warns...)
			if skill != nil {
				skills = append(skills, *skill)
			}
			return
		}

		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" {
				continue
			}
			path := filepath.Join(dir, name)
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			if info.IsDir() {
				walk(path)
			}
		}
	}

	walk(root)
	return skills, warnings
}

type skillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

func loadSkillFile(path string) (*Skill, []string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, []string{fmt.Sprintf("%s: %v", path, err)}
	}

	frontmatter, ok := extractFrontmatter(string(data))
	if !ok {
		return nil, []string{fmt.Sprintf("%s: missing frontmatter (description is required)", path)}
	}

	var meta skillFrontmatter
	if err := yaml.Unmarshal([]byte(frontmatter), &meta); err != nil {
		return nil, []string{fmt.Sprintf("%s: invalid frontmatter: %v", path, err)}
	}

	description := strings.TrimSpace(meta.Description)
	if description == "" {
		return nil, []string{fmt.Sprintf("%s: description is required", path)}
	}

	var warnings []string
	if utf8.RuneCountInString(description) > MaxSkillDescriptionLength {
		warnings = append(warnings, fmt.Sprintf("%s: description exceeds %d characters",
			path, MaxSkillDescriptionLength))
	}

	dir := filepath.Dir(path)
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = filepath.Base(dir)
	}
	warnings = append(warnings, validateSkillName(name, path)...)

	return &Skill{Name: name, Description: description, Path: path}, warnings
}

func validateSkillName(name, path string) []string {
	var warnings []string
	add := func(format string, args ...any) {
		warnings = append(warnings, path+": "+fmt.Sprintf(format, args...))
	}
	if utf8.RuneCountInString(name) > MaxSkillNameLength {
		add("name exceeds %d characters", MaxSkillNameLength)
	}
	if !skillNamePattern.MatchString(name) {
		add("name %q contains invalid characters (must be lowercase a-z, 0-9, hyphens only)", name)
	}
	if strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		add("name %q must not start or end with a hyphen", name)
	}
	if strings.Contains(name, "--") {
		add("name %q must not contain consecutive hyphens", name)
	}
	return warnings
}

// extractFrontmatter 返回两条 --- 行之间的 YAML。首行必须是 ---。
func extractFrontmatter(content string) (string, bool) {
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.Join(lines[1:i], "\n"), true
		}
	}
	return "", false
}

// formatSkills 生成 <skills> 节的内容，只放名称、描述和路径。
func formatSkills(skills []Skill) string {
	if len(skills) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("The following skills provide specialized instructions for specific tasks.\n")
	b.WriteString("Use the read tool to load a skill's file when the task matches its description.\n")
	b.WriteString("Resolve relative paths against the skill's directory (parent of SKILL.md). Use absolute paths in tool calls.\n")
	b.WriteString("\n<available_skills>\n")
	for _, skill := range skills {
		b.WriteString("  <skill>\n")
		fmt.Fprintf(&b, "    <name>%s</name>\n", escapeXML(skill.Name))
		fmt.Fprintf(&b, "    <description>%s</description>\n", escapeXML(skill.Description))
		fmt.Fprintf(&b, "    <location>%s</location>\n", escapeXML(skill.Path))
		b.WriteString("  </skill>\n")
	}
	b.WriteString("</available_skills>\n")
	return b.String()
}

func escapeXML(s string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	).Replace(s)
}
