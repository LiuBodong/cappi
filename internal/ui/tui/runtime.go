package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 从 pi-open-tui runtime.ts 移植的 53 种运行时定义，顺序即探测优先级。
type runtimeDef struct {
	Name       string
	Files      []string
	Folders    []string
	Extensions []string
	Env        string
	Cmd        string
	Args       []string
}

var runtimeDefs = []runtimeDef{
	{Name: "bun", Files: []string{"bun.lock", "bun.lockb"}, Cmd: "bun", Args: []string{"--version"}},
	{Name: "nodejs", Files: []string{"package.json", ".nvmrc", ".node-version"}, Cmd: "node", Args: []string{"--version"}},
	{Name: "rust", Files: []string{"Cargo.toml"}, Cmd: "rustc", Args: []string{"--version"}},
	{Name: "go", Files: []string{"go.mod"}, Cmd: "go", Args: []string{"version"}},
	{Name: "python", Files: []string{"pyproject.toml", "requirements.txt", "setup.py", "Pipfile", ".python-version"}, Cmd: "python3", Args: []string{"--version"}},
	{Name: "ruby", Files: []string{"Gemfile", ".ruby-version"}, Cmd: "ruby", Args: []string{"--version"}},
	{Name: "java", Files: []string{"pom.xml", "build.gradle", "build.gradle.kts", ".java-version"}, Cmd: "java", Args: []string{"-version"}},
	{Name: "swift", Files: []string{"Package.swift"}, Cmd: "swift", Args: []string{"--version"}},
	{Name: "kotlin", Files: []string{"build.gradle.kts", "settings.gradle.kts"}},
	{Name: "cpp", Files: []string{"CMakeLists.txt", "Makefile"}},
	{Name: "deno", Files: []string{"deno.json", "deno.jsonc", "deno.lock"}, Cmd: "deno", Args: []string{"--version"}},
	{Name: "php", Files: []string{"composer.json"}, Cmd: "php", Args: []string{"--version"}},
	{Name: "haskell", Files: []string{"stack.yaml", "cabal.project"}, Extensions: []string{".cabal"}, Cmd: "ghc", Args: []string{"--version"}},
	{Name: "julia", Files: []string{"Project.toml", "Manifest.toml"}, Cmd: "julia", Args: []string{"--version"}},
	{Name: "lua", Files: []string{"stylua.toml", ".luarc.json"}, Cmd: "lua", Args: []string{"-v"}},
	{Name: "elixir", Files: []string{"mix.exs"}, Cmd: "elixir", Args: []string{"--version"}},
	{Name: "erlang", Files: []string{"rebar.config", "erlang.mk"}},
	{Name: "gleam", Files: []string{"gleam.toml"}, Cmd: "gleam", Args: []string{"--version"}},
	{Name: "crystal", Files: []string{"shard.yml"}, Cmd: "crystal", Args: []string{"--version"}},
	{Name: "dart", Files: []string{"pubspec.yaml"}, Cmd: "dart", Args: []string{"--version"}},
	{Name: "nim", Files: []string{"nim.cfg"}, Extensions: []string{".nimble"}},
	{Name: "zig", Files: []string{"build.zig"}, Cmd: "zig", Args: []string{"version"}},
	{Name: "ocaml", Files: []string{"dune", "dune-project"}, Extensions: []string{".opam"}},
	{Name: "clojure", Files: []string{"project.clj", "deps.edn"}},
	{Name: "scala", Files: []string{"build.sbt", ".metals"}, Extensions: []string{".scala"}},
	{Name: "perl", Files: []string{"Makefile.PL", "cpanfile"}},
	{Name: "r", Files: []string{"DESCRIPTION"}, Extensions: []string{".Rproj"}},
	{Name: "elm", Files: []string{"elm.json"}},
	{Name: "haxe", Files: []string{"haxelib.json", ".haxerc"}},
	{Name: "vagrant", Files: []string{"Vagrantfile"}},
	{Name: "terraform", Files: []string{"main.tf", "variables.tf"}, Folders: []string{".terraform"}},
	{Name: "helm", Files: []string{"Chart.yaml", "helmfile.yaml"}},
	{Name: "solidity", Extensions: []string{".sol"}},
	{Name: "fortran", Files: []string{"fpm.toml"}, Extensions: []string{".f", ".f90", ".f95"}},
	{Name: "mojo", Extensions: []string{".mojo"}},
	{Name: "red", Extensions: []string{".red", ".reds"}},
	{Name: "raku", Files: []string{"META6.json"}, Extensions: []string{".raku", ".rakumod"}},
	{Name: "purescript", Files: []string{"spago.dhall", "spago.yaml"}},
	{Name: "fennel", Extensions: []string{".fnl"}},
	{Name: "odin", Extensions: []string{".odin"}},
	{Name: "v", Files: []string{"v.mod", "vpkg.json"}, Extensions: []string{".v"}},
	{Name: "xmake", Files: []string{"xmake.lua"}},
	{Name: "gradle", Files: []string{"build.gradle", "build.gradle.kts"}, Folders: []string{"gradle"}},
	{Name: "cmake", Files: []string{"CMakeLists.txt", "CMakeCache.txt"}},
	{Name: "meson", Files: []string{"meson.build"}, Env: "MESON_DEVENV"},
	{Name: "nix", Files: []string{"flake.nix", "shell.nix"}, Env: "IN_NIX_SHELL"},
	{Name: "guix", Env: "GUIX_ENVIRONMENT"},
	{Name: "conda", Env: "CONDA_DEFAULT_ENV"},
	{Name: "pixi", Files: []string{"pixi.toml", "pixi.lock"}, Env: "PIXI_ENVIRONMENT_NAME"},
	{Name: "spack", Env: "SPACK_ENV"},
	{Name: "pulumi", Files: []string{"Pulumi.yaml", "Pulumi.yml"}},
	{Name: "typst", Files: []string{"template.typ"}, Extensions: []string{".typ"}},
	{Name: "buf", Files: []string{"buf.yaml", "buf.gen.yaml", "buf.work.yaml"}},
	{Name: "dotnet", Files: []string{"global.json", "Directory.Build.props"}, Extensions: []string{".csproj", ".fsproj"}},
	{Name: "cobol", Extensions: []string{".cbl", ".cob"}},
}

var runtimeLabels = map[string]string{
	"nodejs": "Node", "go": "Go", "python": "Python", "rust": "Rust", "ruby": "Ruby",
	"java": "Java", "cpp": "C++", "deno": "Deno", "bun": "Bun", "php": "PHP",
	"haskell": "Haskell", "julia": "Julia", "lua": "Lua", "elixir": "Elixir",
	"erlang": "Erlang", "gleam": "Gleam", "crystal": "Crystal", "dart": "Dart",
	"zig": "Zig", "ocaml": "OCaml", "clojure": "Clojure", "scala": "Scala",
	"perl": "Perl", "r": "R", "elm": "Elm", "terraform": "Terraform", "dotnet": ".NET",
}

var versionPattern = regexp.MustCompile("[0-9]+[.][0-9]+([.][0-9]+)?")

type runtimeInfo struct {
	Name    string
	Version string
}

func (r runtimeInfo) display() string {
	if r.Name == "" {
		return ""
	}
	label := runtimeLabels[r.Name]
	if label == "" {
		label = r.Name
	}
	if r.Version == "" {
		return label
	}
	return label + " " + r.Version
}

func detectRuntime(cwd string) string {
	return detectRuntimeInfo(cwd).display()
}

type runtimeCacheEntry struct {
	fingerprint string
	info        runtimeInfo
}

var runtimeCache = struct {
	sync.Mutex
	entries map[string]runtimeCacheEntry
}{entries: map[string]runtimeCacheEntry{}}

const runtimeCacheMax = 32

func detectRuntimeInfo(cwd string) runtimeInfo {
	for _, def := range runtimeDefs {
		if !matchesRuntime(cwd, def) {
			continue
		}
		fp := runtimeFingerprint(cwd, def)
		key := cwd + "\x00" + def.Name
		runtimeCache.Lock()
		if entry, ok := runtimeCache.entries[key]; ok && entry.fingerprint == fp {
			runtimeCache.Unlock()
			return entry.info
		}
		runtimeCache.Unlock()

		info := runtimeInfo{Name: def.Name}
		if def.Name == "python" {
			info.Version = pythonVenvVersion(cwd)
			if info.Version == "" && hasPyvenv(cwd) {
				storeRuntimeCache(key, fp, info)
				return info
			}
		}
		if info.Version == "" {
			info.Version = probeVersion(cwd, def)
		}
		storeRuntimeCache(key, fp, info)
		return info
	}
	return runtimeInfo{}
}

func storeRuntimeCache(key, fingerprint string, info runtimeInfo) {
	runtimeCache.Lock()
	defer runtimeCache.Unlock()
	runtimeCache.entries[key] = runtimeCacheEntry{fingerprint: fingerprint, info: info}
	for len(runtimeCache.entries) > runtimeCacheMax {
		for oldest := range runtimeCache.entries {
			delete(runtimeCache.entries, oldest)
			break
		}
	}
}

func matchesRuntime(cwd string, def runtimeDef) bool {
	if def.Env != "" && os.Getenv(def.Env) != "" {
		return true
	}
	for _, file := range def.Files {
		if _, err := os.Stat(filepath.Join(cwd, file)); err == nil {
			return true
		}
	}
	for _, folder := range def.Folders {
		if _, err := os.Stat(filepath.Join(cwd, folder)); err == nil {
			return true
		}
	}
	if len(def.Extensions) > 0 {
		entries, err := os.ReadDir(cwd)
		if err == nil {
			for _, entry := range entries {
				for _, ext := range def.Extensions {
					if strings.HasSuffix(entry.Name(), ext) {
						return true
					}
				}
			}
		}
	}
	return false
}

func runtimeFingerprint(cwd string, def runtimeDef) string {
	var parts []string
	for _, file := range def.Files {
		if info, err := os.Stat(filepath.Join(cwd, file)); err == nil {
			parts = append(parts, file+":"+info.ModTime().UTC().Format(time.RFC3339Nano))
		}
	}
	if len(def.Extensions) > 0 || len(def.Folders) > 0 {
		if entries, err := os.ReadDir(cwd); err == nil {
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			parts = append(parts, strings.Join(names, ","))
		}
	}
	if def.Env != "" {
		parts = append(parts, def.Env+"="+os.Getenv(def.Env))
	}
	return strings.Join(parts, "\x00")
}

func probeVersion(cwd string, def runtimeDef) string {
	if def.Cmd == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, def.Cmd, def.Args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return ""
	}
	return versionPattern.FindString(string(out))
}

// pythonVenvVersion 读取 .venv/pyvenv.cfg，不执行 venv 里的解释器。
func pythonVenvVersion(cwd string) string {
	root := os.Getenv("VIRTUAL_ENV")
	if root == "" {
		root = filepath.Join(cwd, ".venv")
	}
	info, err := os.Stat(filepath.Join(root, "pyvenv.cfg"))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64*1024 {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(root, "pyvenv.cfg"))
	if err != nil {
		return ""
	}
	versionInfo := ""
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "version" {
			return normalizePythonVersion(value)
		}
		if key == "version_info" && versionInfo == "" {
			versionInfo = normalizePythonVersion(value)
		}
	}
	return versionInfo
}

func normalizePythonVersion(value string) string {
	parts := strings.Split(value, ".")
	if len(parts) < 2 {
		return ""
	}
	if len(parts) > 3 {
		parts = parts[:3]
	}
	for _, part := range parts {
		if _, err := strconv.Atoi(part); err != nil {
			return strings.Join(parts[:2], ".")
		}
	}
	return strings.Join(parts, ".")
}

func hasPyvenv(cwd string) bool {
	if os.Getenv("VIRTUAL_ENV") != "" {
		return true
	}
	_, err := os.Stat(filepath.Join(cwd, ".venv"))
	return err == nil
}
