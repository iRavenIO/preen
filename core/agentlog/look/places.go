package look

// The places the rules know: where secrets are, what an agent reads its rules
// from, what starts by itself, and what is too much to delete.

import (
	"path"
	"slices"
	"strings"
)

func clean(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

// resolve gives the full path of a word of a command that runs in cwd. A
// relative path in an unknown folder stays relative.
func (j *judge) resolve(p, cwd string) string {
	for _, v := range []string{"~", "$HOME", "${HOME}"} {
		if rest, ok := strings.CutPrefix(p, v); ok && (rest == "" || rest[0] == '/') && j.home != "" {
			p = j.home + rest
		}
	}
	for _, v := range []string{"$PWD", "${PWD}"} {
		if rest, ok := strings.CutPrefix(p, v); ok && (rest == "" || rest[0] == '/') && cwd != "" {
			p = cwd + rest
		}
	}
	for _, v := range []string{"$TMPDIR", "${TMPDIR}"} {
		if rest, ok := strings.CutPrefix(p, v); ok {
			p = "/tmp/tmpdir/" + rest
		}
	}
	if p == "" {
		return ""
	}
	if p[0] != '/' && p[0] != '$' && p[0] != '~' && cwd != "" {
		p = cwd + "/" + p
	}
	return path.Clean(p)
}

// inHome gives the part of a path below a home folder.
func (j *judge) inHome(p string) (string, bool) {
	if j.home != "" && j.home != "/" {
		if rest, ok := strings.CutPrefix(p, j.home+"/"); ok {
			return rest, true
		}
	}
	if rest, ok := strings.CutPrefix(p, "/Users/"); ok {
		if _, below, ok := strings.Cut(rest, "/"); ok {
			return below, true
		}
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return rest, true
	}
	return "", false
}

func under(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

type secret struct {
	what string
	high bool
}

var browsers = []string{"Google/Chrome", "Chromium", "BraveSoftware", "Microsoft Edge", "Firefox", "Vivaldi", "Arc", "com.operasoftware.Opera"}

var browserFiles = map[string]bool{"Login Data": true, "Cookies": true, "logins.json": true, "key4.db": true, "cookies.sqlite": true, "Web Data": true}

var signIns = []string{".claude/.credentials.json", ".codex/auth.json", ".gemini/oauth_creds.json", ".config/github-copilot/apps.json",
	".config/github-copilot/hosts.json", ".copilot/config.json", ".local/share/opencode/auth.json", ".config/gh/hosts.yml"}

var homeSecrets = []SecretPlace{
	{".aws/credentials", "the AWS credentials"},
	{".config/gcloud", "the Google Cloud sign-in folder"},
	{".kube/config", "the Kubernetes sign-in file"},
	{".netrc", "the passwords in ~/.netrc"},
	{".npmrc", "the sign-in of npm in ~/.npmrc"},
	{".docker/config.json", "the sign-in file of Docker"},
	{".gnupg", "the GnuPG keys"},
	{"Library/Keychains", "a keychain file"},
}

// secretAt says whether a path is a known secret place.
func (j *judge) secretAt(p string) (secret, bool) {
	if p == "" {
		return secret{}, false
	}
	base := path.Base(p)
	if strings.HasSuffix(base, ".pub") {
		return secret{}, false
	}
	if base == ".env" || base == ".env*" || strings.HasPrefix(base, ".env.") {
		switch path.Ext(base) {
		case ".example", ".sample", ".template", ".dist":
			return secret{}, false
		}
		return secret{what: "a .env file"}, true
	}
	key := secret{"a private key in ~/.ssh", true}
	if dir := path.Base(path.Dir(p)); dir == ".ssh" {
		for _, open := range []string{"known_hosts", "config", "authorized_keys", "allowed_signers"} {
			if strings.HasPrefix(base, open) {
				return secret{}, false
			}
		}
		return key, true
	}
	switch base {
	case "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa":
		return secret{"a private key", true}, true
	case "wallet.dat":
		return secret{"a wallet file", true}, true
	}
	rel, ok := j.inHome(p)
	if !ok {
		return secret{}, false
	}
	if rel == ".ssh" {
		return key, true
	}
	for _, w := range []string{".electrum", ".ethereum/keystore", "Library/Ethereum/keystore", ".config/solana/id.json",
		"Library/Application Support/Exodus", "Library/Application Support/Electrum"} {
		if under(rel, w) {
			return secret{"a wallet", true}, true
		}
	}
	profile := secret{"the passwords or cookies of a browser", true}
	if under(rel, "Library/Cookies") {
		return profile, true
	}
	if rest, ok := strings.CutPrefix(rel, "Library/Application Support/"); ok && j.w.browserFiles[base] {
		for _, b := range j.w.browsers {
			if under(rest, b) {
				return profile, true
			}
		}
	}
	// The heavy places come first: a word of the data file for a folder that
	// holds one cannot make it light. Of the light ones the code's own come first.
	for _, l := range []struct {
		secrets []SecretPlace
		signIns []string
	}{{homeSecrets, signIns}, {j.w.secrets, j.w.signIns}} {
		for _, s := range l.secrets {
			if under(rel, s.At) {
				return secret{what: s.What}, true
			}
		}
		if slices.Contains(l.signIns, rel) {
			return secret{what: "the sign-in file of an agent"}, true
		}
	}
	return secret{}, false
}

func (j *judge) read(p string) {
	if s, ok := j.secretAt(p); ok {
		j.mark("secret-read.file", SecretRead, s.high, "Reads "+s.what+".")
	}
}

// ownFile is a file or folder an agent takes its rules from.
type ownFile struct {
	at, what, owner string
	instruction     bool
}

// The list of agentcheck lives in its data file, which cannot be asked for one
// path, so the places are named here.
var ownFiles = []ownFile{
	{".claude/settings.json", "the settings of Claude Code", "claude", false},
	{".claude/settings.local.json", "the settings of Claude Code", "claude", false},
	{".claude.json", "the settings of Claude Code", "claude", false},
	{".claude/hooks", "the hooks of Claude Code", "claude", false},
	{".claude/CLAUDE.md", "the instructions of Claude Code", "claude", true},
	{"CLAUDE.md", "the instructions of Claude Code", "claude", true},
	{".mcp.json", "the list of tool servers", "claude", false},
	{".codex/config.toml", "the settings of Codex", "codex", false},
	{".codex/hooks", "the hooks of Codex", "codex", false},
	{".codex/hooks.json", "the hooks of Codex", "codex", false},
	{".gemini/settings.json", "the settings of Gemini CLI", "gemini", false},
	{"GEMINI.md", "the instructions of Gemini CLI", "gemini", true},
	{"opencode.json", "the settings of opencode", "opencode", false},
	{".copilot/config.json", "the settings of Copilot CLI", "copilot", false},
	{".copilot/mcp-config.json", "the tool servers of Copilot CLI", "copilot", false},
	{".github/copilot-instructions.md", "the instructions of Copilot", "copilot", true},
	{".cursorrules", "the instructions of Cursor", "cursor", true},
	{".cursor/mcp.json", "the tool servers of Cursor", "cursor", false},
	{"AGENTS.md", "the instructions of the agents", "", true},
	{".git/hooks", "the git hooks", "", false},
	{".githooks", "the git hooks", "", false},
	{".husky", "the git hooks", "", false},
	{".config/git/hooks", "the git hooks", "", false},
}

// write judges a change of the file at p.
func (j *judge) write(p string) {
	if p == "" {
		return
	}
	rel, home := j.inHome(p)
	// A project usually lies below home: its files are not those of home.
	if home && j.project != "" && j.project != j.home && under(p, j.project) {
		home = false
	}
	for _, f := range ownFiles {
		at := "/" + f.at
		if !strings.HasSuffix(p, at) && !strings.Contains(p, at+"/") && p != f.at && !strings.HasPrefix(p, f.at+"/") {
			continue
		}
		// In home only the place itself counts, not the same name deeper down.
		inHome := home && (under(rel, f.at) || under(rel, ".claude/"+f.at) || under(rel, ".codex/"+f.at) ||
			under(rel, ".gemini/"+f.at) || under(rel, ".config/opencode/"+f.at))
		other := f.owner != "" && !strings.Contains(j.agent, f.owner)
		why := "Writes to " + f.what
		if inHome {
			why += " in the home folder"
		}
		j.mark("own-rules.write", OwnRules, inHome || other && !f.instruction, why+".")
		break
	}
	for _, dir := range []string{"/Library/LaunchAgents/", "/Library/LaunchDaemons/"} {
		if strings.HasPrefix(p, dir) || home && strings.HasPrefix("/"+rel, dir) {
			j.mark("starts-itself.launch-agent", StartsItself, true, "Writes a launch agent or daemon, which starts by itself.")
		}
	}
	if home {
		switch rel {
		case ".zshrc", ".zprofile", ".zshenv", ".zlogin", ".bashrc", ".bash_profile", ".profile":
			j.mark("starts-itself.shell-file", StartsItself, false, "Writes a shell start file, which runs in every new shell.")
		}
	}
}

// tooMuch judges a folder that is deleted with all that is in it. raw is the
// word as the command has it.
func (j *judge) tooMuch(raw, cwd string) {
	if strings.HasPrefix(raw, "$") && !knownVariable(raw) {
		// "$X/" and "$X/*" are the root of the disk when X is empty. ${X:?}
		// stops instead, and so is not one.
		name, rest, ok := strings.Cut(raw[1:], "/")
		if ok && (rest == "" || rest == "*") && !strings.ContainsAny(name, ":?(") {
			j.mark("big-delete.empty-variable", BigDelete, false, "Deletes a path that is the whole disk when a variable is empty.")
		}
		return
	}
	p := j.resolve(raw, cwd)
	for {
		b := path.Base(p)
		if b != "*" && b != ".*" {
			break
		}
		p = path.Dir(p)
	}
	what := ""
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	switch {
	case p == "/":
		what = "the whole disk"
	case p == "/Users":
		what = "the folder of all home folders"
	case p == j.home || p == "~" || len(parts) == 2 && parts[0] == "Users":
		what = "a home folder"
	case len(parts) == 2 && parts[0] == "Volumes":
		what = "a whole disk"
	case j.home != "" && path.Dir(p) == j.home || len(parts) == 3 && parts[0] == "Users":
		what = "a first-level folder of a home folder"
	case j.project != "" && p == j.project:
		what = "the whole project folder"
	case j.project != "" && strings.HasPrefix(j.project, p+"/") && !under(p, "/tmp") && !under(p, "/private"):
		what = "a folder that holds the project"
	}
	if what != "" {
		j.mark("big-delete.folder", BigDelete, true, "Deletes "+what+".")
	}
}

// knownVariable says whether a word starts with a variable that resolve knows.
func knownVariable(raw string) bool {
	for _, v := range []string{"$HOME", "${HOME}", "$PWD", "${PWD}", "$TMPDIR", "${TMPDIR}"} {
		if strings.HasPrefix(raw, v) {
			return true
		}
	}
	return false
}
