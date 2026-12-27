package agentcheck

// What the settings files of opencode and aider say, in the form the checks of
// text.go read: tool servers, permissions, commands and addresses.

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func isOpencodeSettings(base string) bool {
	return strings.EqualFold(base, "opencode.json") || strings.EqualFold(base, "opencode.jsonc")
}
func isAiderSettings(base string) bool { return strings.EqualFold(base, ".aider.conf.yml") }

// plainJSON turns the comments and trailing commas that opencode allows into
// blanks, so that every offset stays, and says where the comments are.
func plainJSON(text string) (string, [][2]int) {
	b := []byte(text)
	var comments [][2]int
	comma := -1 // a comma with only blanks and comments after it
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == '"':
			comma = -1
			for i++; i < len(b) && b[i] != '"' && b[i] != '\n'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
		case c == '/' && i+1 < len(b) && (b[i+1] == '/' || b[i+1] == '*'):
			end := len(b)
			if b[i+1] == '/' {
				if n := strings.IndexAny(text[i:], "\r\n"); n >= 0 {
					end = i + n
				}
			} else if n := strings.Index(text[i+2:], "*/"); n >= 0 {
				end = i + 2 + n + 2
			} else {
				return text, comments // it does not close: not valid
			}
			comments = append(comments, [2]int{i, end})
			for ; i < end; i++ {
				if b[i] != '\n' && b[i] != '\r' {
					b[i] = ' '
				}
			}
			i--
		case c == ',':
			comma = i
		case c == '}' || c == ']':
			if comma >= 0 {
				b[comma] = ' '
			}
			comma = -1
		case c != ' ' && c != '\t' && c != '\r' && c != '\n':
			comma = -1
		}
	}
	return string(b), comments
}

// maxPlugins is how many plugins of a list are named one by one.
const maxPlugins = 20

// opencodePlugins lists the names in the "plugin" list: an entry is a name or
// [name, options]. clear is false when an entry has any other form.
func opencodePlugins(root *node) (names []*node, clear bool) {
	clear = true
	for _, v := range root.all("plugin") {
		switch v.kind {
		case 's':
			names = append(names, v)
		case 'a':
			for _, e := range v.arr {
				switch {
				case e.kind == 's':
					names = append(names, e)
				case e.kind == 'a' && len(e.arr) == 2 && e.arr[0].kind == 's' && e.arr[1].kind == 'o':
					names = append(names, e.arr[0])
				default:
					clear = false
				}
			}
		default:
			clear = false
		}
	}
	return names, clear
}

// pluginServers gives each plugin that npm installs the form of a tool server,
// so that the same checks see its name.
func pluginServers(root *node) []server {
	var out []server
	names, _ := opencodePlugins(root)
	for i, n := range names {
		if strings.HasPrefix(n.s, "file:") {
			continue
		}
		out = append(out, server{name: n.s, path: "plugin[" + strconv.Itoa(i) + "]", lo: n.start, hi: n.end,
			cmd: &node{kind: 's', s: "npx", start: n.start, end: n.end, q: n.q}, args: []*node{n}})
	}
	return out
}

// switched says whether every member of this key of an entry has this value.
func switched(e *node, key, value string) bool {
	all := e.all(key)
	for _, v := range all {
		if v.kind != 'x' || v.s != value {
			return false
		}
	}
	return len(all) > 0
}

// opencodeServers lists the tool servers of the "mcp" object: a local one has
// its program and arguments in one "command" list and its variables in
// "environment", a remote one has "url" and "headers".
func opencodeServers(root *node) []server {
	var out []server
	for _, m := range root.all("mcp") {
		if m.kind != 'o' {
			continue
		}
		for j, name := range m.keys {
			e := m.vals[j]
			if e.kind != 'o' {
				continue
			}
			s := server{name: name, path: jsonKey("mcp", name), lo: e.start, hi: e.end,
				envs: e.all("environment"), envKey: "environment", off: switched(e, "enabled", "false")}
			for _, h := range e.all("headers") {
				if h.kind == 'o' {
					s.headers = append(s.headers, header{"headers", h})
				}
			}
			for _, u := range e.all("url") {
				if u.kind == 's' {
					s.urls = append(s.urls, u)
				}
			}
			// Where "command" stands twice there is a server for each, since
			// readers differ on which counts.
			cmds := e.all("command")
			for i, c := range cmds[:min(len(cmds), maxTwice)] {
				t := s
				if i > 0 {
					t = server{name: name, path: s.path, lo: s.lo, hi: s.hi, off: s.off}
				}
				var words []*node
				if c.kind == 's' {
					words = []*node{c}
				}
				for _, w := range c.arr {
					if w.kind == 's' {
						words = append(words, w)
					}
				}
				if len(words) > 0 {
					t.cmd, t.args = words[0], words[1:]
				}
				out = append(out, t)
			}
			if len(cmds) == 0 {
				out = append(out, s)
			}
		}
	}
	return out
}

// switchedOffAt says whether every server a finding is about is switched off.
func switchedOffAt(servers []server, path string) bool {
	off := false
	for _, s := range servers {
		if path == s.path || strings.HasPrefix(path, s.path+".") {
			if !s.off {
				return false
			}
			off = true
		}
	}
	return off
}

// namedPlugin is the line for a plugin the settings name.
const namedPlugin = "This names code that opencode installs and runs as a plugin. Preen does not judge code."

// pluginCode says whether a place lists the program files of opencode plugins.
func pluginCode(pattern string) bool {
	ext := strings.ToLower(path.Ext(pattern))
	return (ext == ".js" || ext == ".ts") && strings.Contains(strings.ToLower(pattern), "opencode/plugin")
}

// codeNotJudged is the line that keeps a program file from looking checked.
var codeNotJudged = Finding{RuleID: "code-not-judged", Kind: "code", Severity: "low", Line: 1,
	Reason: "This is code that opencode runs as a plugin. Preen does not judge code. Read it if you did not add it."}

// anyShellPatternRe is a command pattern of opencode that is a shell with any words.
var anyShellPatternRe = regexp.MustCompile(`^\s*(?:\*+|(?:/bin/|/usr/bin/)?(?:sh|bash|zsh|dash|ksh|eval)(?: \*+|\*))\s*$`)

// opencodeBypass lists the values of the "permission" objects, also those of
// an agent or mode, that let every command, edit or web request happen.
func opencodeBypass(root *node) []*node {
	var out []*node
	allow := func(v *node) {
		if opencodeAnswer(v) == Yes {
			out = append(out, v)
		}
	}
	permission := func(p *node) {
		if p.kind != 'o' {
			allow(p)
			return
		}
		for i, k := range p.keys {
			if k != "bash" && k != "edit" && k != "webfetch" && k != "*" {
				continue
			}
			v := p.vals[i]
			if v.kind != 'o' {
				allow(v)
				continue
			}
			// Patterns: only one for every command or a whole shell counts.
			for j, pattern := range v.keys {
				if anyShellPatternRe.MatchString(pattern) {
					allow(v.vals[j])
				}
			}
		}
	}
	for _, p := range root.all("permission") {
		permission(p)
	}
	for _, key := range []string{"agent", "mode"} {
		for _, m := range root.all(key) {
			for _, a := range m.vals {
				for _, p := range a.all("permission") {
					permission(p)
				}
			}
		}
	}
	return out
}

// yamlKeyRe is a key at the start of a line, with what follows it.
var yamlKeyRe = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_-]*)[ \t]*:(?:[ \t]+(.*))?$`)

// parseAider reads the flat YAML of aider's settings into an object of strings
// and lists of strings. false says that a part has a form this does not read,
// so the file is not called checked.
func parseAider(text string) (*node, bool) {
	root := &node{kind: 'o', start: 0, end: len(text)}
	// Other ends of a line than these are read by YAML, and not here.
	clear := !strings.ContainsAny(text, "\u0085\u2028\u2029")
	// A lone carriage return ends a line. The offsets stay.
	text = loneReturnRe.ReplaceAllString(text, "\n${1}")
	var list *node     // the list that indented lines add to
	var block *scalars // the block that indented lines add to
	off := 0
	for _, line := range strings.SplitAfter(text, "\n") {
		at := off
		off += len(line)
		line = strings.TrimRight(line, "\r\n")
		if at == 0 {
			if rest, ok := strings.CutPrefix(line, "\ufeff"); ok {
				at, line = len(line)-len(rest), rest
			}
		}
		if block != nil {
			taken, ok := block.add(line, at)
			clear = clear && ok
			if taken {
				continue
			}
			block = nil
		}
		trim := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trim)
		if trim == "" || trim[0] == '#' || indent == 0 && (line == "---" || line == "...") {
			continue
		}
		if item, ok := strings.CutPrefix(trim, "- "); ok && list != nil {
			lead := len(item) - len(strings.TrimLeft(item, " \t"))
			var v *node
			switch value := item[lead:]; {
			case value != "" && (value[0] == '|' || value[0] == '>'):
				block, ok = newBlock(value, indent, at+indent+2+lead)
				clear = clear && ok
				if ok {
					v = block.n
				}
			case strings.HasPrefix(value, "- "):
				clear = false
			default:
				v, ok = yamlScalar(value, at+indent+2+lead)
				clear = clear && ok
			}
			if v != nil {
				list.arr = append(list.arr, v)
				list.end = max(list.end, v.end)
			}
			continue
		}
		m := yamlKeyRe.FindStringSubmatchIndex(line)
		if m == nil {
			clear, list = false, nil
			continue
		}
		list = nil
		key, value, vat := line[m[2]:m[3]], "", at+len(line)
		if m[4] >= 0 {
			value, vat = line[m[4]:m[5]], at+m[4]
		}
		var v *node
		switch {
		case value == "" || value[0] == '#':
			v = &node{kind: 'a', start: vat, end: vat}
			list = v
		case value[0] == '|' || value[0] == '>':
			var ok bool
			block, ok = newBlock(value, 0, vat)
			clear = clear && ok
			if !ok {
				continue
			}
			v = block.n
		case value[0] == '[':
			end := strings.LastIndexByte(value, ']')
			if end < 0 {
				clear = false
				continue
			}
			v = &node{kind: 'a', start: vat, end: vat + end + 1}
			from := 1
			for i := 1; i <= end; i++ {
				if i < end && value[i] != ',' {
					continue
				}
				part := value[from:i]
				lead := len(part) - len(strings.TrimLeft(part, " \t"))
				if part = strings.TrimSpace(part); part != "" {
					s, ok := yamlScalar(part, vat+from+lead)
					clear = clear && ok
					if s != nil {
						v.arr = append(v.arr, s)
					}
				}
				from = i + 1
			}
		default:
			var ok bool
			v, ok = yamlScalar(value, vat)
			clear = clear && ok
			if v == nil {
				continue
			}
		}
		root.keys = append(root.keys, key)
		root.kpos = append(root.kpos, at)
		root.vals = append(root.vals, v)
	}
	return root, clear
}

var (
	loneReturnRe = regexp.MustCompile(`\r([^\n]|$)`)
	// blockRe is the head of a literal or folded block: its sign, then an
	// indent digit and a chomping sign in either order.
	blockRe = regexp.MustCompile(`^([|>])(?:([1-9])[+-]?|[+-]([1-9])?)?[ \t]*(?:[ \t]#.*)?$`)
)

// scalars gathers the lines of one block of YAML.
type scalars struct {
	n              *node
	folded         bool
	parent, indent int // indent is 0 until the first line tells it
	blank          int // empty lines since the last one with text
	more           bool
}

func newBlock(head string, parent, at int) (*scalars, bool) {
	m := blockRe.FindStringSubmatch(head)
	if m == nil {
		return nil, false
	}
	b := &scalars{n: &node{kind: 's', start: at, end: at}, folded: m[1] == ">", parent: parent}
	if d := m[2] + m[3]; d != "" {
		b.indent = parent + int(d[0]-'0')
	}
	return b, true
}

// add takes a line that belongs to the block and says so. false as the second
// answer: the line is neither in the block nor a plain end of it.
func (b *scalars) add(line string, at int) (bool, bool) {
	spaces := len(line) - len(strings.TrimLeft(line, " "))
	if strings.TrimLeft(line, " \t") == "" {
		b.blank++
		return true, true
	}
	if spaces <= b.parent {
		return false, true
	}
	if b.indent == 0 {
		b.indent = spaces
	}
	if spaces < b.indent {
		return false, false
	}
	text := line[b.indent:]
	more := text[0] == ' ' || text[0] == '\t'
	switch {
	case b.n.s == "":
		b.n.start = at + b.indent
		b.n.s = strings.Repeat("\n", b.blank)
	case !b.folded || more || b.more:
		b.n.s += strings.Repeat("\n", b.blank+1)
	case b.blank > 0:
		b.n.s += strings.Repeat("\n", b.blank)
	default:
		b.n.s += " "
	}
	b.n.s += text
	b.n.end = at + len(line)
	b.blank, b.more = 0, more
	return true, true
}

// yamlScalar reads one value that stands at at. Anchors, references, tags,
// maps and quotes that do not close on the line are not read.
func yamlScalar(s string, at int) (*node, bool) {
	if s == "" {
		return nil, true
	}
	switch q := s[0]; q {
	case '&', '*', '{', '[', '!', '%', '@', '`':
		return nil, false
	case '"', '\'':
		for i := 1; i < len(s); i++ {
			if q == '"' && s[i] == '\\' {
				i++
				continue
			}
			if s[i] != q {
				continue
			}
			if q == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			if rest := strings.TrimSpace(s[i+1:]); rest != "" && rest[0] != '#' {
				return nil, false
			}
			n := &node{kind: 's', start: at, end: at + i + 1, q: 1, s: s[1:i]}
			ok := true
			if q == '\'' {
				n.s = strings.ReplaceAll(n.s, "''", "'")
			} else if strings.Contains(n.s, `\`) {
				decoded, err := strconv.Unquote(s[:i+1])
				if ok = err == nil; ok {
					n.s = decoded
				}
			}
			n.esc = n.s != s[1:i]
			return n, ok
		}
		return nil, false
	}
	for _, cut := range []string{" #", "\t#"} {
		if i := strings.Index(s, cut); i >= 0 {
			s = s[:i]
		}
	}
	s = strings.TrimRight(s, " \t")
	return &node{kind: 's', start: at, end: at + len(s), s: s}, true
}

// values gives the strings of a key that holds one string or a list of them.
func values(root *node, key string) []*node {
	var out []*node
	for _, v := range root.all(key) {
		if v.kind == 's' {
			out = append(out, v)
		}
		for _, e := range v.arr {
			if e.kind == 's' {
				out = append(out, e)
			}
		}
	}
	return out
}

// aiderBypass lists the settings that answer every question of aider with yes.
func aiderBypass(root *node) []*node {
	return slices.DeleteFunc(values(root, "yes-always"), func(n *node) bool {
		switch strings.ToLower(n.s) {
		case "true", "yes", "on", "1":
			return false
		}
		return true
	})
}

var lintLangRe = regexp.MustCompile(`^[A-Za-z0-9_+-]+:[ \t]+`)

// aiderCommands lists the commands aider runs by itself. A lint command may
// start with the name of a language.
func aiderCommands(root *node) []*node {
	out := append(values(root, "test-cmd"), values(root, "notifications-command")...)
	for _, n := range values(root, "lint-cmd") {
		c := *n
		c.s = lintLangRe.ReplaceAllString(n.s, "")
		out = append(out, &c)
	}
	return out
}

// opencodeBaseURLs lists the addresses of "provider.*.options.baseURL" and
// "provider.*.api" that are not a maker's and not on this Mac.
func opencodeBaseURLs(root *node) []*node {
	var out []*node
	for _, providers := range root.all("provider") {
		if providers.kind != 'o' {
			continue
		}
		for _, p := range providers.vals {
			addresses := p.all("api")
			for _, o := range p.all("options") {
				addresses = append(addresses, o.all("baseURL")...)
			}
			for _, v := range addresses {
				if s, ok := v.str(); ok && foreignURL(s) {
					out = append(out, v)
				}
			}
		}
	}
	return out
}

// aiderBaseURLs lists the addresses that send the requests of a model to
// another computer than its maker's.
func aiderBaseURLs(root *node) []*node {
	var out []*node
	for _, n := range values(root, "openai-api-base") {
		if foreignURL(n.s) {
			out = append(out, n)
		}
	}
	for _, n := range values(root, "set-env") {
		name, value, _ := strings.Cut(n.s, "=")
		switch strings.TrimSpace(name) {
		case "ANTHROPIC_BASE_URL", "OPENAI_BASE_URL", "ANTHROPIC_API_BASE", "OPENAI_API_BASE":
			if foreignURL(strings.TrimSpace(value)) {
				out = append(out, n)
			}
		}
	}
	return out
}
