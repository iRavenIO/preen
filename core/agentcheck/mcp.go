package agentcheck

import (
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// server is one MCP server entry from a JSON file or a Codex config.toml.
type server struct {
	name, path string
	lo, hi     int // the span of the server in the file
	cmd        *node
	args       []*node
	urls       []*node
	envs       []*node
	headers    []header
	// envKey is the name of the variables object when it is not "env"; off says
	// that the agent has the server switched off.
	envKey string
	off    bool
}

// header is one object of request headers: headers (JSON) or http_headers
// (Codex).
type header struct {
	key string
	obj *node
}

func jsonKey(path, k string) string {
	ok := k != ""
	for _, c := range k {
		if !(c == '_' || c == '-' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			ok = false
		}
	}
	if ok {
		if path == "" {
			return k
		}
		return path + "." + k
	}
	return path + `["` + strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(k) + `"]`
}

// findServers lists the MCP servers below root.
func findServers(root *node) []server {
	var out []server
	var walk func(n *node, p string, depth int)
	walk = func(n *node, p string, depth int) {
		if n == nil || depth > 12 {
			return
		}
		switch n.kind {
		case 'o':
			for i, k := range n.keys {
				v := n.vals[i]
				if (k == "mcpServers" || k == "servers" || k == "mcp_servers") && v.kind == 'o' {
					for j, name := range v.keys {
						if e := v.vals[j]; e.kind == 'o' {
							out = append(out, newServers(name, jsonKey(jsonKey(p, k), name), e)...)
						}
					}
					continue
				}
				walk(v, jsonKey(p, k), depth+1)
			}
		case 'a':
			for _, e := range n.arr {
				walk(e, p+"[]", depth+1)
			}
		}
	}
	walk(root, "", 0)
	return out
}

// newServers reads one entry. Where its command or args stand twice there is
// one server for each, since readers differ on which counts; the first holds
// every address, variable and header.
func newServers(name, p string, e *node) []server {
	var cmds, argLists []*node
	for _, c := range e.all("command") {
		if c.kind == 's' {
			cmds = append(cmds, c)
		}
	}
	for _, a := range e.all("args") {
		if a.kind == 'a' {
			argLists = append(argLists, a)
		}
	}
	s := server{name: name, path: p, lo: e.start, hi: e.end, envs: e.all("env")}
	for _, k := range []string{"headers", "http_headers"} {
		for _, h := range e.all(k) {
			if h.kind == 'o' {
				s.headers = append(s.headers, header{k, h})
			}
		}
	}
	for _, k := range []string{"url", "serverUrl", "httpUrl"} {
		for _, u := range e.all(k) {
			if u.kind == 's' {
				s.urls = append(s.urls, u)
			}
		}
	}
	n := min(max(len(cmds), len(argLists), 1), maxTwice)
	out := make([]server, n)
	for i := range out {
		if i > 0 {
			out[i] = server{name: name, path: p, lo: e.start, hi: e.end}
		} else {
			out[i] = s
		}
		// The last of each goes with the last of the other.
		if len(cmds) > 0 {
			out[i].cmd = cmds[max(0, len(cmds)-n+i)]
		}
		if len(argLists) > 0 {
			for _, x := range argLists[max(0, len(argLists)-n+i)].arr {
				if x.kind == 's' {
					out[i].args = append(out[i].args, x)
				}
			}
		}
	}
	return out
}

// argv is the command followed by its arguments.
func (s *server) argv() []*node {
	var out []*node
	if s.cmd != nil {
		out = append(out, s.cmd)
	}
	return append(out, s.args...)
}

// stringMembers lists the string members of an object node.
func stringMembers(n *node) (names []string, vals []*node) {
	if n == nil || n.kind != 'o' {
		return
	}
	for i, k := range n.keys {
		if v := n.vals[i]; v.kind == 's' {
			names, vals = append(names, k), append(vals, v)
		}
	}
	return
}

var tempPrefixes = []string{"/tmp/", "/var/tmp/", "/var/folders/", "/users/shared/"}

// tempPath says whether v (a command or an argument) points into a temporary,
// shared or download folder.
func tempPath(v, home string) bool {
	if i := strings.IndexByte(v, '='); i >= 0 && strings.HasPrefix(v, "-") {
		v = v[i+1:]
	}
	for _, p := range []string{"$TMPDIR", "${TMPDIR}"} {
		if v == p || strings.HasPrefix(v, p+"/") {
			return true
		}
	}
	h := strings.TrimSuffix(home, "/")
	for _, p := range []string{"~", "$HOME", "${HOME}"} {
		if v == p || strings.HasPrefix(v, p+"/") {
			v = h + v[len(p):]
			break
		}
	}
	if !strings.HasPrefix(v, "/") {
		return false
	}
	c := strings.ToLower(path.Clean(v))
	c = strings.TrimPrefix(c, "/private")
	for _, p := range tempPrefixes {
		if strings.HasPrefix(c+"/", p) {
			return true
		}
	}
	return h != "" && strings.HasPrefix(c+"/", strings.ToLower(h)+"/downloads/")
}

var (
	exactVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+([-+][0-9A-Za-z.-]+)?$`)
	pyPinned     = regexp.MustCompile(`==\s*\d+(\.\d+)*$`)
	commitPin    = regexp.MustCompile(`[#@][0-9a-f]{40}$`)
)

// pinned says whether a package spec fixes one exact version.
func pinned(spec string) bool {
	if spec == "" || spec[0] == '.' || spec[0] == '/' || spec[0] == '~' {
		return true // a local path, not a registry package
	}
	if strings.Contains(spec, "://") || strings.HasPrefix(spec, "git+") || strings.HasPrefix(spec, "github:") {
		return commitPin.MatchString(spec)
	}
	if pyPinned.MatchString(spec) {
		return true
	}
	if i := strings.LastIndexByte(spec, '@'); i > 0 {
		return exactVersion.MatchString(spec[i+1:])
	}
	return false
}

// runnerPackages returns the package specs that a download-and-run tool
// (npx, uvx, bunx, npm exec, pnpm dlx, yarn dlx, bun x, pipx run, uv tool run)
// would fetch.
func runnerPackages(argv []string) []string {
	for steps := 0; len(argv) > 0 && steps < 8; steps++ {
		var rest []string
		switch path.Base(argv[0]) {
		case "env":
			i := 1
			for i < len(argv) && (strings.HasPrefix(argv[i], "-") || strings.Contains(argv[i], "=")) {
				i++
			}
			argv = argv[i:]
			continue
		case "npx", "uvx", "bunx", "pnpx":
			rest = argv[1:]
		case "npm":
			if len(argv) > 1 && (argv[1] == "exec" || argv[1] == "x") {
				rest = argv[2:]
			}
		case "pnpm", "yarn":
			if len(argv) > 1 && argv[1] == "dlx" {
				rest = argv[2:]
			}
		case "bun":
			if len(argv) > 1 && argv[1] == "x" {
				rest = argv[2:]
			}
		case "pipx":
			if len(argv) > 1 && argv[1] == "run" {
				rest = argv[2:]
			}
		case "uv":
			if len(argv) > 2 && argv[1] == "tool" && argv[2] == "run" {
				rest = argv[3:]
			}
		}
		var pkgs []string
		explicit := false
		for i := 0; i < len(rest); i++ {
			a := rest[i]
			switch {
			case a == "-p" || a == "--package" || a == "--from" || a == "--with":
				explicit = true
				if i+1 < len(rest) {
					i++
					pkgs = append(pkgs, rest[i])
				}
			case strings.HasPrefix(a, "--package=") || strings.HasPrefix(a, "--from=") || strings.HasPrefix(a, "--with="):
				explicit = true
				pkgs = append(pkgs, a[strings.IndexByte(a, '=')+1:])
			case strings.HasPrefix(a, "-"):
			default:
				if !explicit {
					pkgs = append(pkgs, a)
				}
				return pkgs
			}
		}
		return pkgs
	}
	return nil
}

// unpinnedPackage returns the first package of the server with no exact version.
func unpinnedPackage(s *server) (string, bool) {
	var argv []string
	for _, n := range s.argv() {
		argv = append(argv, n.s)
	}
	for _, p := range runnerPackages(argv) {
		if !pinned(p) {
			return p, true
		}
	}
	return "", false
}

func plainHTTP(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	if !strings.HasPrefix(l, "http://") && !strings.HasPrefix(l, "ws://") {
		return false
	}
	pu, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return true
	}
	h := strings.ToLower(pu.Hostname())
	if h == "localhost" {
		return false
	}
	a, err := netip.ParseAddr(h)
	return err != nil || !a.IsLoopback()
}

var secretPrefixes = []string{"sk-", "sk_live_", "sk_test_", "rk_live_", "github_pat_", "ghp_", "gho_", "ghs_", "ghu_", "ghr_", "glpat-", "xox", "xapp-", "AKIA", "AIza"}

func secretName(name string) bool {
	u := strings.ToUpper(name)
	for _, w := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD"} {
		if strings.Contains(u, w) {
			return true
		}
	}
	return false
}

func isReference(v string) bool { return strings.HasPrefix(v, "$") }

// secretEnv says whether an env value is a secret written in clear text.
func secretEnv(name, value string) bool {
	if value == "" || isReference(value) {
		return false
	}
	for _, p := range secretPrefixes {
		if strings.HasPrefix(value, p) && len(value) > len(p)+4 {
			return true
		}
	}
	if secretName(name) {
		return true
	}
	return hasURLSecret(value)
}

// secretHeader is the same for a header value.
func secretHeader(name, value string) bool {
	if value == "" || isReference(value) {
		return false
	}
	return secretEnv(name, value) || strings.Contains(strings.ToUpper(name), "AUTH") ||
		hasSecret(value)
}

// hasURLSecret says whether v holds a URL with a user part or a query value.
func hasURLSecret(v string) bool {
	found := false
	urlSecretSpans(v, func(a, b int) { found = found || b > a })
	return found
}

// tokenLike says whether an argument looks like a key: 16 or more characters
// of the token alphabet, with digits and both cases, or 32 or more hex digits.
func tokenLike(s string) bool {
	if len(s) < 16 || len(s) > 4096 || s[0] == '-' {
		return false
	}
	up, lo, dig, hex := 0, 0, 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			up++
		case c >= 'a' && c <= 'z':
			lo++
		case c >= '0' && c <= '9':
			dig++
		case c == '_' || c == '-' || c == '+' || c == '=' || c == '.' || c == '~':
		default:
			return false
		}
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' {
			hex++
		}
	}
	return dig > 0 && (up > 0 && lo > 0 || hex == len(s) && len(s) >= 32)
}

func secretFlag(name string) bool {
	l := strings.ToLower(name)
	for _, w := range []string{"key", "token", "secret", "password", "passwd", "auth", "credential", "bearer"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

var envArgRe = regexp.MustCompile(`^[A-Za-z0-9_]*(?i:key|token|secret|password)[A-Za-z0-9_]*=`)

// permissionBypass lists the nodes of a settings document that let the agent
// act without asking.
func permissionBypass(root *node) []*node {
	var out []*node
	if root == nil || root.kind != 'o' {
		return nil
	}
	check := func(o *node) {
		for _, m := range o.all("defaultMode") {
			if m.kind == 's' && m.s == "bypassPermissions" {
				out = append(out, m)
			}
		}
	}
	check(root)
	for _, p := range root.all("permissions") {
		check(p)
		for _, a := range p.all("allow") {
			for _, e := range a.arr {
				if e.kind != 's' {
					continue
				}
				if s := strings.TrimSpace(e.s); s == "*" || s == "Bash" || anyShellRe.MatchString(s) {
					out = append(out, e)
				}
			}
		}
	}
	for _, k := range []string{"enableAllProjectMcpServers", "skipDangerousModePermissionPrompt"} {
		for _, v := range root.all(k) {
			if v.kind == 'x' && v.s == "true" {
				out = append(out, v)
			}
		}
	}
	return out
}

// anyShellRe allows every command: all of Bash, or a shell with any words.
var anyShellRe = regexp.MustCompile(`^Bash\(\s*(?:\*+|:\*|\*:\*|(?:/bin/|/usr/bin/)?(?:sh|bash|zsh|dash|ksh|eval)(?::\*| \*+|\*))\s*\)$`)

// eachObject visits the objects of a document, at most 12 levels down.
func eachObject(n *node, depth int, visit func(*node)) {
	if n == nil || depth > 12 {
		return
	}
	if n.kind == 'o' {
		visit(n)
	}
	for _, v := range n.vals {
		eachObject(v, depth+1, visit)
	}
	for _, v := range n.arr {
		eachObject(v, depth+1, visit)
	}
}

// codexUnasked lists the places of a Codex file that turn off both its
// questions and its sandbox.
func codexUnasked(root *node) []*node {
	var out []*node
	eachObject(root, 0, func(o *node) {
		free := false
		for _, s := range o.all("sandbox_mode") {
			free = free || s.kind == 's' && s.s == "danger-full-access"
		}
		for _, a := range o.all("approval_policy") {
			if free && a.kind == 's' && a.s == "never" {
				out = append(out, a)
			}
		}
	})
	return out
}

// foreignBaseURLs lists the settings that send the requests of a model to a
// host that is not its maker's and not this Mac.
func foreignBaseURLs(root *node) []*node {
	var out []*node
	eachObject(root, 0, func(o *node) {
		for i, k := range o.keys {
			if k != "ANTHROPIC_BASE_URL" && k != "OPENAI_BASE_URL" {
				continue
			}
			v := o.vals[i]
			if s, ok := v.str(); ok && foreignURL(s) {
				out = append(out, v)
			}
		}
	})
	return out
}

// foreignURL says whether a base address is neither a maker's nor on this Mac.
func foreignURL(s string) bool {
	if s == "" || localURL(s) {
		return false
	}
	u, err := url.Parse(s)
	return err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() != "api.anthropic.com" && u.Hostname() != "api.openai.com"
}

// remoteHooks lists the addresses of the hooks of type http on other computers.
func remoteHooks(root *node) []*node {
	var out []*node
	for _, hooks := range root.all("hooks") {
		eachObject(hooks, 0, func(o *node) {
			web := false
			for _, t := range o.all("type") {
				web = web || t.kind == 's' && t.s == "http"
			}
			for _, u := range o.all("url") {
				if web && u.kind == 's' && !localURL(u.s) {
					out = append(out, u)
				}
			}
		})
	}
	return out
}

// notifyFromTemp says whether the notify program of Codex is in a temporary or
// download folder.
func notifyFromTemp(n *node, home string) bool {
	var args []string
	for _, e := range n.arr {
		if tempPath(e.s, home) {
			return true
		}
		args = append(args, e.s)
	}
	return len(judgeCommand(quoteArgs(args), home, nil).temps) > 0
}

var settingsCommandKeys = []string{"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "otelHeadersHelper"}

// settingsCommands lists the strings of a settings document that the agent
// runs as commands: hook commands, the status line and the helper keys.
func settingsCommands(root *node) []*node {
	var out []*node
	if root == nil || root.kind != 'o' {
		return nil
	}
	var walk func(n *node, depth int)
	walk = func(n *node, depth int) {
		if n == nil || depth > 12 {
			return
		}
		switch n.kind {
		case 'o':
			for i, k := range n.keys {
				if v := n.vals[i]; v.kind == 's' && k == "command" {
					out = append(out, v)
				} else {
					walk(v, depth+1)
				}
			}
		case 'a':
			for _, e := range n.arr {
				walk(e, depth+1)
			}
		}
	}
	for _, h := range root.all("hooks") {
		walk(h, 0)
	}
	for _, sl := range root.all("statusLine") {
		for _, c := range sl.all("command") {
			if c.kind == 's' {
				out = append(out, c)
			}
		}
	}
	for _, k := range settingsCommandKeys {
		for _, v := range root.all(k) {
			if v.kind == 's' {
				out = append(out, v)
			}
		}
	}
	return out
}
