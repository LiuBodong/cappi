package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkillFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skillMarkdown(name, description string) string {
	var b strings.Builder
	b.WriteString("---\n")
	if name != "" {
		b.WriteString("name: " + name + "\n")
	}
	b.WriteString("description: " + description + "\n---\n\n# Skill\n")
	return b.String()
}

func skillNames(skills []Skill) []string {
	names := make([]string, len(skills))
	for i, skill := range skills {
		names[i] = skill.Name
	}
	return names
}

func TestLoadSkillsDiscovery(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(project, ".agents", "skills")
	writeSkillFile(t, filepath.Join(root, "alpha", "SKILL.md"), skillMarkdown("alpha", "Alpha skill. Use for alpha."))
	writeSkillFile(t, filepath.Join(root, "group", "beta", "SKILL.md"), skillMarkdown("", "Beta skill. Use for beta."))
	writeSkillFile(t, filepath.Join(root, "outer", "SKILL.md"), skillMarkdown("outer", "Outer skill."))
	writeSkillFile(t, filepath.Join(root, "outer", "inner", "SKILL.md"), skillMarkdown("inner", "Inner skill."))
	writeSkillFile(t, filepath.Join(root, ".hidden", "SKILL.md"), skillMarkdown("hidden", "Hidden skill."))
	writeSkillFile(t, filepath.Join(root, "node_modules", "pkg", "SKILL.md"), skillMarkdown("pkg", "Pkg skill."))
	writeSkillFile(t, filepath.Join(home, ".agents", "skills", "gamma", "SKILL.md"), skillMarkdown("gamma", "Gamma skill."))

	res := loadSkills(project, home)

	want := []string{"alpha", "beta", "outer", "gamma"}
	got := skillNames(res.Skills)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("skills = %v, want %v (warnings: %v)", got, want, res.Warnings)
	}
	for _, skill := range res.Skills {
		if !filepath.IsAbs(skill.Path) {
			t.Fatalf("skill path is not absolute: %s", skill.Path)
		}
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}
}

func TestLoadSkillsStopsAtGitRoot(t *testing.T) {
	home := t.TempDir()
	base := t.TempDir()
	writeSkillFile(t, filepath.Join(base, ".agents", "skills", "outside", "SKILL.md"), skillMarkdown("outside", "Outside the repo."))

	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkillFile(t, filepath.Join(repo, ".agents", "skills", "rooted", "SKILL.md"), skillMarkdown("rooted", "Inside the repo."))

	res := loadSkills(filepath.Join(repo, "pkg", "cmd"), home)

	got := skillNames(res.Skills)
	if strings.Join(got, ",") != "rooted" {
		t.Fatalf("skills = %v, want [rooted]", got)
	}
}

func TestLoadSkillsPrecedence(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	projectSkill := filepath.Join(project, ".agents", "skills", "dup", "SKILL.md")
	userSkill := filepath.Join(home, ".agents", "skills", "dup", "SKILL.md")
	writeSkillFile(t, projectSkill, skillMarkdown("dup", "Project version."))
	writeSkillFile(t, userSkill, skillMarkdown("dup", "User version."))

	res := loadSkills(project, home)

	if len(res.Skills) != 1 {
		t.Fatalf("skills = %v, want one", skillNames(res.Skills))
	}
	if res.Skills[0].Path != projectSkill {
		t.Fatalf("kept %s, want %s", res.Skills[0].Path, projectSkill)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "collision") {
		t.Fatalf("warnings = %v, want collision warning", res.Warnings)
	}
}

func TestLoadSkillsValidation(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(project, ".agents", "skills")

	writeSkillFile(t, filepath.Join(root, "nodesc", "SKILL.md"), "---\nname: nodesc\n---\n\n# No description\n")
	writeSkillFile(t, filepath.Join(root, "badyaml", "SKILL.md"), "---\ndescription: [unclosed\n---\n")
	writeSkillFile(t, filepath.Join(root, "nofront", "SKILL.md"), "# Just text\n")
	writeSkillFile(t, filepath.Join(root, "badname", "SKILL.md"), skillMarkdown("Bad_Name", "Invalid name."))
	writeSkillFile(t, filepath.Join(root, "longdesc", "SKILL.md"),
		skillMarkdown("longdesc", strings.Repeat("x", MaxSkillDescriptionLength+1)))
	writeSkillFile(t, filepath.Join(root, "colon", "SKILL.md"), "---\nname: colon\ndescription: \"Use when: reading PDFs\"\n---\n")
	writeSkillFile(t, filepath.Join(root, "folded", "SKILL.md"), "---\nname: folded\ndescription: >-\n  Folded\n  description.\n---\n")

	res := loadSkills(project, "")

	got := skillNames(res.Skills)
	want := []string{"Bad_Name", "colon", "folded", "longdesc"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("skills = %v, want %v", got, want)
	}

	joined := strings.Join(res.Warnings, "\n")
	for _, want := range []string{
		"nodesc/SKILL.md: description is required",
		"badyaml/SKILL.md: invalid frontmatter",
		"nofront/SKILL.md: missing frontmatter",
		`"Bad_Name" contains invalid characters`,
		"longdesc/SKILL.md: description exceeds",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing warning %q in:\n%s", want, joined)
		}
	}

	for _, skill := range res.Skills {
		if skill.Name == "colon" && skill.Description != "Use when: reading PDFs" {
			t.Fatalf("colon description = %q", skill.Description)
		}
		if skill.Name == "folded" && skill.Description != "Folded description." {
			t.Fatalf("folded description = %q", skill.Description)
		}
	}
}

func TestFormatSkills(t *testing.T) {
	if out := formatSkills(nil); out != "" {
		t.Fatalf("empty format = %q", out)
	}

	out := formatSkills([]Skill{{
		Name:        "pdf<tools>",
		Description: "Extract & convert \"PDFs\"",
		Path:        "/home/user/.agents/skills/pdf-tools/SKILL.md",
	}})

	for _, want := range []string{
		"<available_skills>",
		"<name>pdf&lt;tools&gt;</name>",
		"<description>Extract &amp; convert &quot;PDFs&quot;</description>",
		"<location>/home/user/.agents/skills/pdf-tools/SKILL.md</location>",
		"</available_skills>",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}
