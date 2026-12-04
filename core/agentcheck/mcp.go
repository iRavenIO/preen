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
	env        *node
	headers    []header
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
							out = append(out, newServer(name, jsonKey(jsonKey(p, k), name), e))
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

func newServer(name, p string, e *node) server {
	s := server{name: name, path: p, lo: e.start, hi: e.end, cmd: e.get("command"), env: e.get("env")}
	for _, k := range []string{"headers", "http_headers"} {
		if h := e.get(k); h != nil && h.kind == 'o' {
			s.headers = append(s.headers, header{k, h})
		}
	}
	if s.cmd != nil && s.cmd.kind != 's' {
		s.cmd = nil
	}
	if a := e.get("args"); a != nil && a.kind == 'a' {
		for _, x := range a.arr {
			if x.kind == 's' {
				s.args = append(s.args, x)
			}
		}
	}
	for _, k := range []string{"url", "serverUrl", "httpUrl"} {
		if u := e.get(k); u != nil && u.kind == 's' {
			s.urls = append(s.urls, u)
		}
	}
	return s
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
		if m := o.get("defaultMode"); m != nil && m.kind == 's' && m.s == "bypassPermissions" {
			out = append(out, m)
		}
	}
	check(root)
	if p := root.get("permissions"); p != nil && p.kind == 'o' {
		check(p)
		if a := p.get("allow"); a != nil && a.kind == 'a' {
			for _, e := range a.arr {
				if e.kind != 's' {
					continue
				}
				switch strings.TrimSpace(e.s) {
				case "*", "Bash", "Bash(*)", "Bash(:*)", "Bash(*:*)":
					out = append(out, e)
				}
			}
		}
	}
	return out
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
	walk(root.get("hooks"), 0)
	if sl := root.get("statusLine"); sl != nil {
		if c := sl.get("command"); c != nil && c.kind == 's' {
			out = append(out, c)
		}
	}
	for _, k := range settingsCommandKeys {
		if v := root.get(k); v != nil && v.kind == 's' {
			out = append(out, v)
		}
	}
	return out
}
