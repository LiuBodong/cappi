package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAgents(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("root rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "AGENTS.md"), []byte("sub rule"), 0o644); err != nil {
		t.Fatal(err)
	}

	instructions, warnings := loadAgents(sub, "", "")
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(instructions) != 2 {
		t.Fatalf("instructions = %d", len(instructions))
	}
	if instructions[0].Path != filepath.Join(root, "AGENTS.md") || instructions[0].Content != "root rule" {
		t.Fatalf("first = %+v", instructions[0])
	}
	if instructions[1].Path != filepath.Join(sub, "AGENTS.md") || instructions[1].Content != "sub rule" {
		t.Fatalf("second = %+v", instructions[1])
	}
}

// 全局文件先于项目文件：~/.agents/AGENTS.md、cappi 配置目录，再到项目根和 cwd。
func TestLoadAgentsGlobalFirst(t *testing.T) {
	root := t.TempDir()
	userHome := filepath.Join(root, "home")
	cappiHome := filepath.Join(root, "cappi")
	project := filepath.Join(root, "project")
	sub := filepath.Join(project, "sub")
	for _, dir := range []string{
		filepath.Join(userHome, ".agents"),
		cappiHome,
		sub,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(userHome, ".agents", "AGENTS.md"): "global agents",
		filepath.Join(cappiHome, "AGENTS.md"):           "global cappi",
		filepath.Join(project, "AGENTS.md"):             "project root",
		filepath.Join(sub, "AGENTS.md"):                 "project sub",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	instructions, warnings := loadAgents(sub, userHome, cappiHome)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	want := []string{"global agents", "global cappi", "project root", "project sub"}
	if len(instructions) != len(want) {
		t.Fatalf("instructions = %+v", instructions)
	}
	for i, content := range want {
		if instructions[i].Content != content {
			t.Fatalf("instructions[%d] = %q, want %q", i, instructions[i].Content, content)
		}
	}
}

// LoadAgents 从用户目录和 cappi 配置目录（CAPPI_HOME 优先）解析全局文件。
func TestLoadAgentsResolvesHomes(t *testing.T) {
	root := t.TempDir()
	userHome := filepath.Join(root, "home")
	cappiHome := filepath.Join(root, "cappi-env")
	if err := os.MkdirAll(filepath.Join(userHome, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cappiHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userHome, ".agents", "AGENTS.md"), []byte("global agents"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cappiHome, "AGENTS.md"), []byte("global cappi"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", userHome)
	t.Setenv("CAPPI_HOME", cappiHome)

	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	instructions, warnings := LoadAgents(project)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(instructions) != 2 || instructions[0].Content != "global agents" || instructions[1].Content != "global cappi" {
		t.Fatalf("instructions = %+v", instructions)
	}
}

func TestLoadAgentsTruncates(t *testing.T) {
	root := t.TempDir()
	large := strings.Repeat("x", MaxAgentFileBytes+100)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(large), 0o644); err != nil {
		t.Fatal(err)
	}

	instructions, _ := loadAgents(root, "", "")
	if len(instructions) != 1 || !instructions[0].Truncated {
		t.Fatalf("instructions = %+v", instructions)
	}
	if len(instructions[0].Content) > MaxAgentFileBytes+len("\n[truncated]") {
		t.Fatalf("content bytes = %d", len(instructions[0].Content))
	}
}

func TestLoadAgentsTotalLimit(t *testing.T) {
	root := t.TempDir()
	dir := root
	for i := 0; i < 3; i++ {
		dir = filepath.Join(dir, "d")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(strings.Repeat("y", MaxAgentFileBytes)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	instructions, _ := loadAgents(dir, "", "")
	if len(instructions) > 2 {
		t.Fatalf("instructions = %d", len(instructions))
	}
	total := 0
	for _, instruction := range instructions {
		total += len(instruction.Content)
	}
	if total > MaxAgentTotalBytes+2*len("\n[truncated]") {
		t.Fatalf("total bytes = %d", total)
	}
}

func TestLoadAgentsReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode 000 files")
	}
	root := t.TempDir()
	path := filepath.Join(root, "AGENTS.md")
	if err := os.WriteFile(path, []byte("secret"), 0o000); err != nil {
		t.Fatal(err)
	}
	instructions, warnings := loadAgents(root, "", "")
	if len(instructions) != 0 || len(warnings) == 0 {
		t.Fatalf("instructions=%v warnings=%v", instructions, warnings)
	}
}

func TestBuildProjectContext(t *testing.T) {
	text := Build(nil, []ProjectInstructions{{
		Path:    "/x/AGENTS.md",
		Content: "rule",
	}}, nil, nil)
	for _, want := range []string{"<project_context>", "path=\"/x/AGENTS.md\"", "rule", "</project_context>"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
}
