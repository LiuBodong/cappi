package tui

import (
	"os"
	"strings"

	"golang.org/x/term"
)

// IconGlyphs 是 pi-open-tui 的图标槽位，按终端能力选择 nerd / unicode / ascii。
type IconGlyphs struct {
	Cwd        string
	Host       string
	Session    string
	Git        string
	Working    string
	Done       string
	Info       string
	Context    string
	Model      string
	Thinking   string
	Input      string
	Output     string
	CacheHit   string
	Cost       string
	Speed      string
	Latency    string
	Stall      string
	Extensions string
	Ahead      string
	Behind     string
	Diverged   string
	Conflicted string
	Stashed    string
	Modified   string
	Staged     string
	Untracked  string
	Renamed    string
	Deleted    string
	ToolCall   string
	ToolResult string
}

var nerdGlyphs = IconGlyphs{
	Cwd: "\uf07c", Host: "\uf233", Session: "\uf02b", Git: "\uf418",
	Working: "\uf017", Done: "\uf00c", Info: "\uf05a", Context: "\uf0c9", Model: "\uf121",
	Thinking: "\uf0eb", Input: "\uf093", Output: "\uf019", CacheHit: "\uf1c0",
	Cost: "\uf155", Speed: "󰓅", Latency: "\uf252", Stall: "\uf071",
	Extensions: "\uf1e6", Ahead: "↑", Behind: "↓", Diverged: "⇕",
	Conflicted: "=", Stashed: "$", Modified: "!", Staged: "+", Untracked: "?",
	Renamed: "»", Deleted: "✘", ToolCall: "●", ToolResult: "└",
}

var unicodeGlyphs = IconGlyphs{
	Cwd: "📁", Host: "⌂", Session: "🔖", Git: "🌿",
	Working: "◷", Done: "✓", Info: "ℹ", Context: "≡", Model: "💻",
	Thinking: "💡", Input: "↑", Output: "↓", CacheHit: "💾",
	Cost: "$", Speed: "⚡", Latency: "⌛", Stall: "⚠",
	Extensions: "🔌", Ahead: "↑", Behind: "↓", Diverged: "↕",
	Conflicted: "=", Stashed: "$", Modified: "!", Staged: "+", Untracked: "?",
	Renamed: "→", Deleted: "✗", ToolCall: "●", ToolResult: "└",
}

var asciiGlyphs = IconGlyphs{
	Cwd: "@", Host: "h", Session: "s", Git: "*",
	Working: "o", Done: "+", Info: "i", Context: "#", Model: "M",
	Thinking: "~", Input: "^", Output: "v", CacheHit: "c",
	Cost: "$", Speed: ">", Latency: "~", Stall: "!",
	Extensions: "&", Ahead: "^", Behind: "v", Diverged: "^v",
	Conflicted: "=", Stashed: "S", Modified: "!", Staged: "A", Untracked: "?",
	Renamed: "r", Deleted: "x", ToolCall: "*", ToolResult: "\x60-",
}

var nerdRuntimeSymbols = map[string]string{
	"nodejs": "\ue718", "rust": "\ue7a8", "go": "\ue626", "python": "\ue73c",
	"ruby": "\ue739", "java": "\ue256", "cpp": "\ue61d", "c": "\ue61e",
	"swift": "\ue755", "kotlin": "\ue634", "deno": "\ue7fb", "bun": "\ue76f",
	"php": "\ue73d", "haskell": "\ue777", "julia": "\ue624", "lua": "\ue620",
	"elixir": "\ue62b", "erlang": "\ue7b1", "gleam": "\ue6b4", "crystal": "\ue62f",
	"dart": "\ue7c0", "nim": "\ue677", "zig": "\ue6a9", "ocaml": "\ue67a",
	"clojure": "\ue76a", "scala": "\ue747", "perl": "\ue769", "r": "\ue68a",
	"elm": "\ue62c", "haxe": "\ue7b7", "vagrant": "\ue21a", "terraform": "\ue1a5",
}

var asciiRuntimeSymbols = map[string]string{
	"nodejs": "node", "rust": "rs", "go": "go", "python": "py", "ruby": "rb",
	"java": "java", "swift": "swift", "kotlin": "kt", "cpp": "c++", "c": "c",
	"deno": "deno", "bun": "bun", "php": "php", "haskell": "hs", "julia": "jl",
	"lua": "lua", "elixir": "ex", "erlang": "erl", "gleam": "gleam", "crystal": "cr",
	"dart": "dart", "nim": "nim", "zig": "zig", "ocaml": "ml", "clojure": "clj",
	"scala": "scala", "perl": "pl", "r": "R", "elm": "elm", "haxe": "hx",
	"vagrant": "vag", "terraform": "tf",
}

func resolveIconMode(mode string) string {
	switch mode {
	case "nerd", "unicode", "ascii":
		return mode
	}
	if os.Getenv("TERM") == "dumb" || !term.IsTerminal(int(os.Stdout.Fd())) {
		return "ascii"
	}
	locale := firstNonEmpty(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG"))
	if locale != "" && !strings.Contains(strings.ToLower(locale), "utf-8") && !strings.Contains(strings.ToLower(locale), "utf8") {
		return "ascii"
	}
	if os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != "" {
		return "unicode"
	}
	return "nerd"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func resolveGlyphs(mode string) IconGlyphs {
	switch resolveIconMode(mode) {
	case "nerd":
		return nerdGlyphs
	case "ascii":
		return asciiGlyphs
	default:
		return unicodeGlyphs
	}
}

func runtimeSymbol(name, mode string) string {
	if resolveIconMode(mode) == "nerd" {
		if symbol, ok := nerdRuntimeSymbols[name]; ok {
			return symbol
		}
		return "\uf120"
	}
	if symbol, ok := asciiRuntimeSymbols[name]; ok {
		return symbol
	}
	return name
}
