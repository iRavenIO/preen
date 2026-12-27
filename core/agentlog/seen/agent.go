package seen

import (
	"path/filepath"
	"slices"
	"strings"
)

// The agents, by the names core/agentlog gives them.
const (
	claudeCode = "Claude Code"
	codex      = "Codex"
	geminiCLI  = "Gemini CLI"
	copilotCLI = "Copilot CLI"
	opencode   = "opencode"
)

// programs are the names of program files. The case counts: "Claude" is the
// Claude app, which only holds an agent.
var programs = map[string]string{
	"claude": claudeCode, "codex": codex, "gemini": geminiCLI, "copilot": copilotCLI, "opencode": opencode,
	// The names of the program files that Codex is released as.
	"codex-aarch64-apple-darwin": codex, "codex-x86_64-apple-darwin": codex,
}

// scripts are the names a script has in a bin folder.
var scripts = []string{"claude", "codex", "gemini", "copilot", "opencode"}

// packages are the folders of the packages a script of an agent lies in.
var packages = []struct{ folder, agent string }{
	{"@openai/codex", codex},
	{"@google/gemini-cli", geminiCLI},
	{"@anthropic-ai/claude-code", claudeCode},
	{"@github/copilot", copilotCLI},
	{"opencode-ai", opencode},
}

// takesValue are the flags of node, bun and deno whose value is the next
// argument, so that the value is not taken for the script.
var takesValue = []string{
	"-r", "--require", "--import", "--loader", "--experimental-loader", "-C", "--conditions",
	"--title", "--env-file", "--env-file-if-exists", "--input-type", "--inspect-port",
	"--disable-warning", "--openssl-config", "--icu-data-dir", "--cpu-prof-dir", "--report-dir",
	"--redirect-warnings", "--trace-event-categories", "--experimental-config-file", "--watch-path",
	"--preload", "--cwd", "-c", "--config", "--import-map", "--lock", "--cert", "--location",
}

// runsText are the flags that give the program as text: there is no script.
var runsText = []string{"-e", "--eval", "-p", "--print"}

func interpreter(path string) bool {
	switch filepath.Base(path) {
	case "node", "bun", "deno":
		return true
	}
	return false
}

func packageOf(path string) (string, bool) {
	p := "/" + path + "/"
	for _, k := range packages {
		if strings.Contains(p, "/"+k.folder+"/") {
			return k.agent, true
		}
	}
	return "", false
}

// AgentOf says which agent the program at path with the arguments args is.
// args are only looked at for node, bun and deno.
func AgentOf(path string, args []string) (name string, ok bool) {
	if interpreter(path) {
		return scriptAgent(filepath.Base(path), args)
	}
	base := filepath.Base(path)
	if name, ok := programs[base]; ok {
		return name, true
	}
	// Claude Code installs itself as claude/versions/<version>.
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "versions" && filepath.Base(filepath.Dir(dir)) == "claude" {
		return claudeCode, true
	}
	// Its package can ship a program of its own.
	if a, ok := packageOf(path); ok && a == claudeCode && base == "claude.exe" {
		return a, true
	}
	return "", false
}

func scriptAgent(by string, args []string) (string, bool) {
	// An agent that gave its process a title wrote it over its arguments, so
	// the script is gone and the title is all there is.
	if len(args) > 0 && slices.Contains(scripts, args[0]) {
		return programs[args[0]], true
	}
	sub := by != "node"
	for i := 1; i < len(args); i++ {
		a := args[i]
		flag, _, _ := strings.Cut(a, "=")
		switch {
		case slices.Contains(runsText, flag):
			return "", false
		case a == "--":
			if i+1 < len(args) {
				return script(args[i+1])
			}
			return "", false
		case strings.HasPrefix(a, "-"):
			if slices.Contains(takesValue, a) {
				i++
			}
		case sub && (a == "run" || a == "x"):
			sub = false
		default:
			return script(a)
		}
	}
	return "", false
}

func script(path string) (string, bool) {
	if a, ok := packageOf(path); ok {
		return a, true
	}
	base := filepath.Base(path)
	if filepath.Base(filepath.Dir(path)) == "bin" && slices.Contains(scripts, base) {
		return programs[base], true
	}
	return "", false
}
