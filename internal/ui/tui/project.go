package tui

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type gitState struct {
	Branch    string
	Head      string
	Tag       string
	Detached  bool
	Ahead     int
	Behind    int
	Staged    int
	Modified  int
	Deleted   int
	Renamed   int
	Untracked int
	Conflicts int
	Stash     int
}

func (g *gitState) dirty() bool {
	if g == nil {
		return false
	}
	return g.Staged+g.Modified+g.Untracked+g.Conflicts > 0
}

type projectState struct {
	Git         *gitState
	Runtime     string
	RuntimeName string
}

func loadProjectState(cwd string) projectState {
	info := detectRuntimeInfo(cwd)
	return projectState{Git: readGitState(cwd), Runtime: info.display(), RuntimeName: info.Name}
}

func readGitState(cwd string) *gitState {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain=v2", "--branch")
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	state := parseGitStatus(string(out))
	if state != nil {
		loadGitExtras(cwd, state)
	}
	return state
}

func loadGitExtras(cwd string, state *gitState) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	stash := exec.CommandContext(ctx, "git", "rev-list", "--walk-reflogs", "--count", "refs/stash")
	stash.Dir = cwd
	stash.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	if out, err := stash.Output(); err == nil {
		state.Stash, _ = strconv.Atoi(strings.TrimSpace(string(out)))
	}
	if !state.Detached {
		return
	}
	tag := exec.CommandContext(ctx, "git", "describe", "--tags", "--exact-match", "HEAD")
	tag.Dir = cwd
	tag.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	if out, err := tag.Output(); err == nil {
		state.Tag = strings.TrimSpace(string(out))
	}
}

func parseGitStatus(out string) *gitState {
	state := &gitState{}
	seen := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, "# branch.oid "):
			seen = true
			state.Head = strings.TrimSpace(strings.TrimPrefix(line, "# branch.oid "))
		case strings.HasPrefix(line, "# branch.head "):
			seen = true
			head := strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
			if head == "(detached)" {
				state.Detached = true
			} else {
				state.Branch = head
			}
		case strings.HasPrefix(line, "# branch.ab "):
			seen = true
			for _, field := range strings.Fields(strings.TrimPrefix(line, "# branch.ab ")) {
				switch {
				case strings.HasPrefix(field, "+"):
					state.Ahead, _ = strconv.Atoi(field[1:])
				case strings.HasPrefix(field, "-"):
					state.Behind, _ = strconv.Atoi(field[1:])
				}
			}
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "):
			seen = true
			if xy := entryXY(line); xy != "" {
				if xy[0] != '.' {
					state.Staged++
				}
				if xy[1] != '.' {
					state.Modified++
				}
				if xy[0] == 'D' || xy[1] == 'D' {
					state.Deleted++
				}
				if xy[0] == 'R' || xy[1] == 'R' || xy[0] == 'C' || xy[1] == 'C' {
					state.Renamed++
				}
			}
		case strings.HasPrefix(line, "u "):
			seen = true
			state.Conflicts++
		case strings.HasPrefix(line, "? "):
			seen = true
			state.Untracked++
		}
	}
	if !seen {
		return nil
	}
	return state
}

func entryXY(line string) string {
	// "1 XY sub ..." / "2 XY sub ..."：XY 在第 3、4 个字符。
	if len(line) >= 4 {
		return line[2:4]
	}
	return ""
}
