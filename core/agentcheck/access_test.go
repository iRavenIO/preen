package agentcheck

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

// Invented settings only.

const (
	axHome    = ".claude/settings.json"
	axSecret  = "sk-proj-Zx81QmVb7TnR4cKpL9aWd2EfGh5JuYi3o"
	axProject = "work/app"
)

// accessOf scans a home of the test's own, with work/app as a project.
func accessOf(t *testing.T, files map[string]string) map[string]Access {
	t.Helper()
	home := testHome(t)
	put(t, home, axProject+"/README", "x")
	for rel, text := range files {
		put(t, home, rel, text)
	}
	res := scan(t, Options{Home: home, Projects: []string{home + "/" + axProject}})
	out := map[string]Access{}
	for _, a := range res.Access {
		out[a.Agent] = a
	}
	return out
}

// answers lists the facts of one permission as "answer scope", with a star on a
// default.
func answers(a Access, perm string) string {
	var out []string
	for _, f := range a.Permissions {
		if f.Permission != perm {
			continue
		}
		s := f.Answer
		if f.Default {
			s += "*"
		}
		if f.Scope != "" {
			s += " " + f.Scope
		}
		if f.Profile != "" {
			s += " " + f.Profile
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func all4(a Access) string {
	var out []string
	for _, p := range permNames {
		out = append(out, answers(a, p))
	}
	return strings.Join(out, " | ")
}

func asJSON(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAccessReadsNoFileTwice(t *testing.T) {
	// The reader of access opens nothing: it imports nothing that could.
	f, err := parser.ParseFile(token.NewFileSet(), "access.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range f.Imports {
		if !slices.Contains([]string{`"net/url"`, `"path"`, `"slices"`, `"sort"`, `"strings"`}, i.Path.Value) {
			t.Errorf("access.go imports %s", i.Path.Value)
		}
	}
	seen := map[string]int{}
	reading = func(abs string) { seen[abs]++ }
	defer func() { reading = nil }()
	a := accessOf(t, map[string]string{
		axHome:               `{"permissions":{"allow":["Bash"]}}`,
		".codex/config.toml": "approval_policy = \"never\"\n",
		".claude.json":       `{"mcpServers":{"a":{"command":"x"}}}`,
	})
	if len(a) != 2 || len(seen) != 3 {
		t.Fatalf("agents %v, read %v", a, seen)
	}
	for p, n := range seen {
		if n != 1 {
			t.Errorf("%s read %d times", p, n)
		}
	}
}

func TestServersNameOnlyProgramOrHost(t *testing.T) {
	a := accessOf(t, map[string]string{
		".claude.json": `{"mcpServers":{
			"files":{"command":"/opt/bin/fsserver","args":["--root","/x"]},
			"web":{"type":"http","url":"https://bob:hunter2@mcp.example.com:8443/p/a?key=abc123#f"},
			"line":{"command":"/usr/bin/npx -y pkg --token zzz"},
			"env":{"command":"API=abc run"},
			"cut":{"url":"https://admin:12/34@host.example"}}}`,
		".codex/config.toml":                    "[mcp_servers.off]\ncommand = \"uvx\"\nenabled = false\n[mcp_servers.on]\ncommand = \"uvx\"\n",
		".config/opencode/opencode.json":        `{"mcp":{"l":{"type":"local","command":["/a/b/bun","run","x"],"enabled":false},"r":{"type":"remote","url":"https://r.example.org/sse"}}}`,
		axProject + "/.mcp.json":                `{"mcpServers":{"p":{"command":"node"}}}`,
		".codeium/windsurf/mcp_config.json":     `{"mcpServers":{"w":{"command":"node","disabled":true}}}`,
		".claude/plugins/cache/m/p/1/.mcp.json": `{"plug":{"command":"deno"}}`,
	})
	got := map[string]string{}
	for agent, x := range a {
		for _, s := range x.Servers {
			got[agent+"/"+s.Name] = fmt.Sprintf("%s|%s|%s|%v", s.Program, s.Host, s.Scope, s.Off)
		}
	}
	want := map[string]string{
		"Claude Code/files": "fsserver||user|false",
		"Claude Code/web":   "|mcp.example.com|user|false",
		"Claude Code/line":  "npx||user|false",
		"Claude Code/env":   "||user|false",
		"Claude Code/cut":   "||user|false",
		"Claude Code/p":     "node||project|false",
		"Claude Code/plug":  "deno||plugin|false",
		"Codex/off":         "uvx||user|true",
		"Codex/on":          "uvx||user|false",
		"opencode/l":        "bun||user|true",
		"opencode/r":        "|r.example.org|user|false",
		"Windsurf/w":        "node||user|true",
	}
	if asJSON(t, got) != asJSON(t, want) {
		t.Errorf("got  %s\nwant %s", asJSON(t, got), asJSON(t, want))
	}
}

func TestNoArgumentSecretOrHeaderLeaves(t *testing.T) {
	a := accessOf(t, map[string]string{
		".claude.json": `{"mcpServers":{"` + axSecret + `":{"command":"run","args":["ARGMARK"],"env":{"K":"ENVMARK"},
			"headers":{"H":"HEADMARK"}},"u":{"url":"https://USERMARK:PASSMARK@h.example/PATHMARK?q=QUERYMARK"},
			"l":{"command":"run ARGMARK"},"e":{"command":"K=ENVMARK run"}}}`,
		".codex/config.toml": "[mcp_servers.c]\nurl = \"https://h.example/PATHMARK\"\nhttp_headers = { H = \"HEADMARK\" }\n",
		axHome: `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"ARGMARK"}]}]},"env":{"K":"ENVMARK"},
			"permissions":{"allow":["Bash(ARGMARK)"]}}`,
	})
	out := asJSON(t, a)
	for _, bad := range []string{axSecret, "ARGMARK", "ENVMARK", "HEADMARK", "USERMARK", "PASSMARK", "PATHMARK", "QUERYMARK"} {
		if strings.Contains(out, bad) {
			t.Errorf("%s left: %s", bad, out)
		}
	}
	if !strings.Contains(out, `"Stop"`) {
		t.Errorf("hooks lost: %s", out)
	}
}

func TestClaudePermissions(t *testing.T) {
	for text, want := range map[string]string{
		`{}`: "no* | no* | unknown | yes*",
		`{"permissions":{"defaultMode":"bypassPermissions"}}`:           "yes user | yes user | yes user | yes*",
		`{"defaultMode":"bypassPermissions"}`:                           "yes user | yes user | yes user | yes*",
		`{"permissions":{"defaultMode":"acceptEdits"}}`:                 "no user | yes user | unknown | yes*",
		`{"permissions":{"defaultMode":"plan"}}`:                        "no user | no user | unknown | yes*",
		`{"permissions":{"allow":["Bash"]}}`:                            "yes user | no* | yes user | yes*",
		`{"permissions":{"allow":["Bash(*)","Edit","WebFetch"]}}`:       "yes user | yes user | yes user | yes*",
		`{"permissions":{"allow":["Bash(ls:*)"]}}`:                      "no* | no* | unknown | yes*",
		`{"sandbox":{"enabled":true}}`:                                  "yes user | no* | unknown | no user",
		`{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":false}}`: "no* | no* | unknown | no user",
		`{"sandbox":{"enabled":true,"excludedCommands":["git"]}}`:       "yes user | no* | unknown | yes user",
		`{"sandbox":{"enabled":false}}`:                                 "no* | no* | unknown | yes user",
	} {
		if got := all4(accessOf(t, map[string]string{axHome: text})[agentClaude]); got != want {
			t.Errorf("%s\n got %s\nwant %s", text, got, want)
		}
	}
	a := accessOf(t, map[string]string{axHome: `{"skipDangerousModePermissionPrompt":true,"permissions":{"allow":["a","b"],"ask":["c"],"deny":[]}}`})[agentClaude]
	if len(a.Settings) != 1 || a.Settings[0].Allow != 2 || a.Settings[0].Ask != 1 || a.Settings[0].Deny != 0 || !a.Settings[0].SkipsWarning {
		t.Errorf("notes %+v", a.Settings)
	}
}

func TestCodexPermissions(t *testing.T) {
	for text, want := range map[string]string{
		"": "unknown | unknown | unknown | unknown",
		"approval_policy=\"never\"\nsandbox_mode=\"danger-full-access\"\n":                   "yes user | yes user | yes user | yes user",
		"approval_policy=\"on-request\"\nsandbox_mode=\"workspace-write\"\n":                 "yes user | yes user | no user | no user",
		"approval_policy=\"untrusted\"\nsandbox_mode=\"read-only\"\n":                        "no user | no user | no user | no user",
		"approval_policy=\"never\"\n":                                                        "yes user | unknown user | unknown | unknown",
		"sandbox_mode=\"workspace-write\"\n[sandbox_workspace_write]\nnetwork_access=true\n": "unknown | unknown user | yes user | no user",
		"[profiles.wild]\napproval_policy=\"never\"\nsandbox_mode=\"danger-full-access\"\n":  "yes user wild, unknown | yes user wild, unknown | yes user wild, unknown | yes user wild, unknown",
	} {
		if got := all4(accessOf(t, map[string]string{".codex/config.toml": text})[agentCodex]); got != want {
			t.Errorf("%q\n got %s\nwant %s", text, got, want)
		}
	}
	a := accessOf(t, map[string]string{".codex/config.toml": "[projects.\"/a\"]\ntrust_level=\"trusted\"\n[projects.\"/b\"]\ntrust_level=\"untrusted\"\n"})
	if s := a[agentCodex].Settings; len(s) != 1 || s[0].Trusted != 1 {
		t.Errorf("trusted %+v", s)
	}
}

func TestGeminiAndOpencodePermissions(t *testing.T) {
	const g, o = ".gemini/settings.json", ".config/opencode/opencode.json"
	for _, c := range []struct{ file, agent, text, want string }{
		{g, agentGemini, `{}`, "no* | no* | unknown | yes*"},
		{g, agentGemini, `{"general":{"defaultApprovalMode":"auto_edit"}}`, "no user | yes user | unknown | yes*"},
		{g, agentGemini, `{"tools":{"sandbox":"docker","allowed":["run_shell_command"]}}`, "yes user | no* | yes user | no user"},
		{g, agentGemini, `{"tools":{"sandbox":false}}`, "no* | no* | unknown | yes user"},
		{o, agentOpencode, `{}`, "yes* | yes* | yes* | yes*"},
		{o, agentOpencode, `{"permission":"ask"}`, "no user | no user | no user | yes*"},
		{o, agentOpencode, `{"permission":{"bash":{"*":"ask","git *":"allow"},"edit":"deny"}}`, "no user | no user | yes* | yes*"},
		{o, agentOpencode, `{"permission":{"bash":{"rm *":"deny"}}}`, "yes user | yes* | yes* | yes*"},
	} {
		if got := all4(accessOf(t, map[string]string{c.file: c.text})[c.agent]); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.text, got, c.want)
		}
	}
}

func TestUnknownIsNeverNo(t *testing.T) {
	for name, c := range map[string]struct{ file, agent, text string }{
		"mode type":    {axHome, agentClaude, `{"permissions":{"defaultMode":1}}`},
		"mode word":    {axHome, agentClaude, `{"permissions":{"defaultMode":"newMode"}}`},
		"perms type":   {axHome, agentClaude, `{"permissions":[]}`},
		"allow type":   {axHome, agentClaude, `{"permissions":{"allow":"Bash"}}`},
		"cut":          {axHome, agentClaude, `{"permissions":{"allow":[`},
		"not object":   {axHome, agentClaude, `[1]`},
		"too deep":     {axHome, agentClaude, `{"x":` + strings.Repeat("[", 80) + strings.Repeat("]", 80) + `}`},
		"too large":    {axHome, agentClaude, `{"a":"` + strings.Repeat("a", maxFileBytes) + `"}`},
		"codex word":   {".codex/config.toml", agentCodex, "approval_policy=3\nsandbox_mode=true\n"},
		"codex broken": {".codex/config.toml", agentCodex, "approval_policy = \n[[[\n"},
		"opencode":     {".config/opencode/opencode.json", agentOpencode, `{"permission":7}`},
		"gemini":       {".gemini/settings.json", agentGemini, `{"general":{"defaultApprovalMode":false}}`},
	} {
		a := accessOf(t, map[string]string{c.file: c.text})[c.agent]
		for _, p := range []string{PermCommands, PermEdits} {
			if got := answers(a, p); !strings.Contains(got, Unknown) || saysNo(got) {
				t.Errorf("%s: %s is %q", name, p, got)
			}
		}
	}
	// A settings folder behind a link is not opened, so no default is certain.
	home := testHome(t)
	put(t, home, "else/settings.json", `{"permissions":{"defaultMode":"bypassPermissions"}}`)
	if err := os.Symlink(home+"/else", home+"/.claude"); err != nil {
		t.Fatal(err)
	}
	res := scan(t, Options{Home: home})
	if len(res.Access) != 1 || saysNo(all4(res.Access[0])) || !strings.Contains(all4(res.Access[0]), Unknown) {
		t.Errorf("link: %+v", res.Access)
	}
}

// saysNo says whether any answer in s is no.
func saysNo(s string) bool {
	return slices.ContainsFunc(strings.Fields(strings.NewReplacer("|", " ", ",", " ").Replace(s)),
		func(w string) bool { return w == "no" || w == "no*" })
}

func TestProjectAndUserAreBothTold(t *testing.T) {
	a := accessOf(t, map[string]string{
		axHome:                   `{"permissions":{"defaultMode":"bypassPermissions"}}`,
		axProject + "/" + axHome: `{"permissions":{"defaultMode":"default"}}`,
	})[agentClaude]
	if got := answers(a, PermCommands); got != "yes user, no project" && got != "no project, yes user" {
		t.Errorf("commands %q", got)
	}
	// A project's word does not stand for the folders it says nothing about.
	a = accessOf(t, map[string]string{axProject + "/" + axHome: `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":false}}`})[agentClaude]
	if got := answers(a, PermSandbox); got != "no project, yes*" {
		t.Errorf("sandbox %q", got)
	}
}

func TestDoubledKeyTakesTheRiskierReading(t *testing.T) {
	for _, text := range []string{
		`{"permissions":{"defaultMode":"bypassPermissions","defaultMode":"default"}}`,
		`{"permissions":{"defaultMode":"bypassPermissions"},"permissions":{"defaultMode":"default"}}`,
		`{"permissions":{"allow":["Bash"],"allow":[]}}`,
		`{"sandbox":{"enabled":false,"enabled":true}}`,
	} {
		got := all4(accessOf(t, map[string]string{axHome: text})[agentClaude])
		if !strings.Contains(got, "yes user") {
			t.Errorf("%s: %s", text, got)
		}
	}
	a := accessOf(t, map[string]string{".codex/config.toml": "approval_policy=\"never\"\napproval_policy=\"untrusted\"\n[mcp_servers.s]\ncommand=\"a\"\nenabled=false\nenabled=true\n"})[agentCodex]
	if answers(a, PermCommands) != "yes user" || len(a.Servers) != 1 || a.Servers[0].Off {
		t.Errorf("%s %+v", all4(a), a.Servers)
	}
}

func TestHostileSettings(t *testing.T) {
	name := "a\u202eb\u200b\x1b[2J" + strings.Repeat("n", 5000)
	quoted := asJSON(t, name)
	a := accessOf(t, map[string]string{
		axHome:                  `{"mcpServers":{` + quoted + `:{"command":` + quoted + `}},"hooks":{` + quoted + `:[{}],"bad":5}}`,
		".codex/config.toml":    "approval_policy=\"untrusted\"\n",
		".cursor/mcp.json":      `{"mcpServers":5}`,
		".gemini/settings.json": strings.Repeat("{\"a\":", 100000),
	})
	s := a[agentClaude].Servers
	if len(s) != 1 || len(s[0].Name) > 400 || len(s[0].Program) > 400 {
		t.Fatalf("servers %+v", s)
	}
	for _, x := range []string{s[0].Name, s[0].Program, a[agentClaude].Hooks[0].Events[0]} {
		if strings.ContainsAny(x, "\u202e\u200b\x1b") {
			t.Errorf("hidden character in %q", x)
		}
	}
	if !a[agentClaude].Hooks[0].Unknown {
		t.Error("a hook of another form is not told")
	}
	if len(a[agentCursor].NotRead) != 1 || len(a[agentGemini].NotRead) != 1 {
		t.Errorf("not read: %+v %+v", a[agentCursor], a[agentGemini])
	}
	// Only the broken entry changes.
	if got := answers(a[agentCodex], PermCommands); got != "no user" {
		t.Errorf("codex %q", got)
	}
}

func TestAccessIsBounded(t *testing.T) {
	var servers, events []string
	for i := range 300 {
		servers = append(servers, fmt.Sprintf(`"s%d":{"command":"x"}`, i))
		events = append(events, fmt.Sprintf(`"e%d":[{}]`, i))
	}
	a := accessOf(t, map[string]string{axHome: `{"mcpServers":{` + strings.Join(servers, ",") + `},"hooks":{` + strings.Join(events, ",") + `}}`})[agentClaude]
	if len(a.Servers) != 200 || len(a.Hooks) != 1 || len(a.Hooks[0].Events) != 50 || !a.Cut {
		t.Errorf("servers %d, hooks %+v, cut %v", len(a.Servers), a.Hooks, a.Cut)
	}
	// 100 sources at most; after that no default is certain.
	l := newAccessList(nil)
	for i := range 150 {
		c := cand{place: Place{Root: RootProject, Kind: "settings", Pattern: axHome}, rel: axHome, abs: fmt.Sprintf("/p%d/%s", i, axHome)}
		l.add(c, File{DisplayPath: c.abs}, `{"permissions":{"allow":["a"]}}`, true)
	}
	got := l.result(false)
	if len(l.sources) != 100 || len(got) != 1 || !got[0].Cut || len(got[0].Settings) != 100 || saysNo(all4(got[0])) {
		t.Errorf("sources %d, %+v", len(l.sources), got)
	}
}

func TestAgentWithoutAPlaceIsLeftOut(t *testing.T) {
	a := accessOf(t, map[string]string{
		".copilot/config.json":   `{"a":1}`,
		".claude/CLAUDE.md":      "Use tabs.\n",
		".aider.conf.yml":        "yes-always: true\n",
		axProject + "/AGENTS.md": "Use tabs.\n",
	})
	var names []string
	for n := range a {
		names = append(names, n)
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "Claude Code,aider" {
		t.Errorf("agents %v", names)
	}
	if got := all4(a[agentAider]); got != "yes user | yes user | yes user | unknown" {
		t.Errorf("aider %s", got)
	}
}

func TestAccessCarriesTheFinding(t *testing.T) {
	a := accessOf(t, map[string]string{axHome: `{"permissions":{"defaultMode":"bypassPermissions"},"mcpServers":{"s":{"command":"/tmp/x"}},"hooks":{"Stop":[{}]}}`})[agentClaude]
	want := &FindingRef{Level: "high"}
	for _, f := range []*FindingRef{a.Permissions[0].Finding, a.Servers[0].Finding, a.Hooks[0].Finding} {
		if f == nil || f.Level != want.Level || f.ID == "" {
			t.Errorf("finding %+v", f)
		}
	}
}

func FuzzAccessReader(f *testing.F) {
	f.Add(0, `{"permissions":{"allow":["Bash"]},"hooks":{"Stop":[{"hooks":[{}]}]},"sandbox":{"enabled":1}}`)
	f.Add(1, "approval_policy=\"never\"\n[profiles.a]\nsandbox_mode=1\n[mcp_servers.x]\nurl=\"https://u:p@h/\"\n")
	f.Add(2, `{"permission":{"bash":{"*":[]}},"mcp":{"a":{"command":[1]}}}`)
	f.Add(3, `{"tools":{"allowed":[1],"sandbox":[]},"general":{},"mcpServers":{"a":{"command":""}}}`)
	places := []struct{ agent, rel string }{{agentClaude, axHome}, {agentCodex, ".codex/config.toml"},
		{agentOpencode, ".config/opencode/opencode.json"}, {agentGemini, ".gemini/settings.json"}}
	f.Fuzz(func(t *testing.T, which int, text string) {
		p := places[uint(which)%uint(len(places))]
		l := newAccessList(nil)
		c := cand{place: Place{Agent: p.agent, Root: RootHome, Kind: "settings", Pattern: p.rel}, rel: p.rel}
		l.add(c, File{DisplayPath: p.rel}, text, true)
		for _, a := range l.result(false) {
			if len(a.Servers) > maxAccessServers || len(events(a)) > maxAccessEvents {
				t.Fatalf("over the bounds: %+v", a)
			}
			for _, fact := range a.Permissions {
				if fact.Answer != Yes && fact.Answer != No && fact.Answer != Unknown {
					t.Fatalf("answer %q", fact.Answer)
				}
			}
		}
	})
}

// events are the distinct hook events of one entry.
func events(a Access) map[string]bool {
	out := map[string]bool{}
	for _, h := range a.Hooks {
		for _, e := range h.Events {
			out[e] = true
		}
	}
	return out
}

// "yes-always" answers for commands, edits and the network. Without it, or with
// a no, nothing is certain; a file that is not read in full is never a no.
func TestAccessOfAider(t *testing.T) {
	for text, want := range map[string]string{
		"yes-always: false\n":          "unknown | unknown | unknown | unknown",
		"model: x\n":                   "unknown | unknown | unknown | unknown",
		"yes-always: maybe\n":          "unknown user | unknown user | unknown user | unknown",
		"yes-always: \"True\" # go\n":  "yes user | yes user | yes user | unknown",
		"a: &x true\nyes-always: *x\n": "unknown user | unknown user | unknown user | unknown user",
		"{yes-always: true}\n":         "unknown user | unknown user | unknown user | unknown user",
	} {
		a := accessOf(t, map[string]string{".aider.conf.yml": text, ".claude/CLAUDE.md": "Use tabs.\n"})[agentAider]
		if got := all4(a); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}
