package agentcheck

// What each agent may do: its tool servers, its hooks and its permissions.
// Everything here is made from the text the scan has already read. This file
// opens nothing, and it only reports.

import (
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"
)

// The answers to "may the agent do this without asking".
const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown"
)

// The permissions, each told as yes, no or unknown.
const (
	PermCommands = "commands" // runs commands without asking
	PermEdits    = "edits"    // edits files without asking
	PermNetwork  = "network"  // reaches the network without asking
	PermSandbox  = "sandbox"  // leaves its sandbox or has none
)

var permNames = []string{PermCommands, PermEdits, PermNetwork, PermSandbox}

// Where a file that says something stands.
const (
	ScopeUser    = "user"
	ScopeProject = "project"
	ScopePlugin  = "plugin"
)

const (
	maxAccessSources = 100 // agents and project folders together
	maxAccessServers = 200 // for one agent
	maxAccessEvents  = 50  // hook events for one agent
)

// The agents this list knows by name.
const (
	agentClaude   = "Claude Code"
	agentCodex    = "Codex"
	agentCursor   = "Cursor"
	agentGemini   = "Gemini CLI"
	agentOpencode = "opencode"
	agentAider    = "aider"
	agentVSCode   = "VS Code (Copilot)"
)

// FindingRef names the worst finding of the file a row comes from, so that a
// client can lead there.
type FindingRef struct {
	ID    string `json:"id"`
	Level string `json:"level"`
}

// AccessServer is one tool server: what it is called and what it runs or
// reaches, never its arguments, variables or headers.
type AccessServer struct {
	Name    string      `json:"name"`
	Program string      `json:"program,omitempty"` // the last part of the program's path
	Host    string      `json:"host,omitempty"`    // the host of its address
	File    string      `json:"file"`
	Scope   string      `json:"scope"`
	Off     bool        `json:"off,omitempty"`
	Finding *FindingRef `json:"finding,omitempty"`
}

// AccessHooks is the hooks of one file.
type AccessHooks struct {
	File    string      `json:"file"`
	Scope   string      `json:"scope"`
	Count   int         `json:"count"`
	Events  []string    `json:"events"`
	Unknown bool        `json:"unknown,omitempty"` // a part has a form that could not be read
	Finding *FindingRef `json:"finding,omitempty"`
}

// AccessFact is what one file, or the documented default, says of one
// permission. Two files that disagree give two facts.
type AccessFact struct {
	Permission string      `json:"permission"`
	Answer     string      `json:"answer"`
	Default    bool        `json:"default,omitempty"`
	File       string      `json:"file,omitempty"`
	Scope      string      `json:"scope,omitempty"`
	Profile    string      `json:"profile,omitempty"` // a Codex profile, in use only when chosen
	Finding    *FindingRef `json:"finding,omitempty"`
}

// AccessNotes counts what one settings file lists.
type AccessNotes struct {
	File    string `json:"file"`
	Scope   string `json:"scope"`
	Allow   int    `json:"allow"`
	Ask     int    `json:"ask"`
	Deny    int    `json:"deny"`
	Trusted int    `json:"trusted_projects"`
	// SkipsWarning: the warning before the mode with no questions is off.
	SkipsWarning bool `json:"skips_warning,omitempty"`
}

// Access is what one agent may do, as its files say it.
type Access struct {
	Agent       string         `json:"agent"`
	Servers     []AccessServer `json:"servers"`
	Hooks       []AccessHooks  `json:"hooks"`
	Permissions []AccessFact   `json:"permissions"`
	Settings    []AccessNotes  `json:"settings"`
	// NotRead lists the files that were not read or not understood in full, so
	// servers, hooks or permissions may be missing.
	NotRead []string `json:"not_read"`
	Cut     bool     `json:"cut"` // there was more than the list holds
}

// seal sends every string of a row through redact, as the seals of File and Job
// do. A new string field must be added here; TestSealCoversEveryField fails
// until it is.
func (a *Access) seal() {
	name := func(list ...*string) {
		for _, p := range list {
			*p = Shown(redact(*p))
		}
	}
	file := func(p *string) { *p = Shown(redactPath(*p)) }
	ref := func(r *FindingRef) {
		if r != nil {
			name(&r.ID, &r.Level)
		}
	}
	name(&a.Agent)
	for i := range a.Servers {
		s := &a.Servers[i]
		name(&s.Name, &s.Program, &s.Host, &s.Scope)
		file(&s.File)
		ref(s.Finding)
	}
	for i := range a.Hooks {
		h := &a.Hooks[i]
		name(&h.Scope)
		for j := range h.Events {
			name(&h.Events[j])
		}
		file(&h.File)
		ref(h.Finding)
	}
	for i := range a.Permissions {
		f := &a.Permissions[i]
		name(&f.Permission, &f.Answer, &f.Scope, &f.Profile)
		file(&f.File)
		ref(f.Finding)
	}
	for i := range a.Settings {
		name(&a.Settings[i].Scope)
		file(&a.Settings[i].File)
	}
	for i := range a.NotRead {
		file(&a.NotRead[i])
	}
}

type accessAgent struct {
	Access
	events map[string]bool
	blind  bool // a file that may give a permission was not read: no default
}

// accessList gathers the entries while the scan reads.
type accessList struct {
	agents  map[string]*accessAgent
	sources map[string]bool
	places  []Place
	blind   map[string]bool // agents with a settings file that was not reached
	cut     bool
}

func newAccessList(places []Place) *accessList {
	return &accessList{agents: map[string]*accessAgent{}, sources: map[string]bool{}, blind: map[string]bool{}, places: places}
}

// projectOwner is the agent that reads a project's file at this pattern, or
// empty for one that several read or none has settings in.
func projectOwner(pattern string) string {
	switch {
	case pattern == ".mcp.json" || strings.HasPrefix(pattern, ".claude/"):
		return agentClaude
	case strings.HasPrefix(pattern, ".cursor/"):
		return agentCursor
	case strings.HasPrefix(pattern, ".gemini/"):
		return agentGemini
	case isOpencodeSettings(pattern) || strings.HasPrefix(pattern, ".opencode/"):
		return agentOpencode
	case pattern == ".vscode/mcp.json":
		return agentVSCode
	case pattern == ".aider.conf.yml":
		return agentAider
	}
	return ""
}

func settingsOwner(p Place) string {
	if p.Root == RootProject {
		return projectOwner(p.Pattern)
	}
	return p.Agent
}

// permissionFile says whether a file at this pattern can give a permission.
func permissionFile(agent, pattern string) bool {
	if strings.HasPrefix(pattern, ".claude/plugins/") {
		return false
	}
	switch base := path.Base(pattern); agent {
	case agentClaude:
		return base == "settings.json" || base == "settings.local.json"
	case agentGemini:
		return base == "settings.json"
	case agentCodex:
		return base == "config.toml"
	case agentOpencode:
		return isOpencodeSettings(base)
	case agentAider:
		return base == ".aider.conf.yml"
	}
	return false
}

// lost notes what a file or folder that was not opened may hide: an agent
// whose settings file is it, or lies below it, has no certain default.
func (l *accessList) lost(c cand) {
	rel := strings.Split(c.rel, "/")
	for _, p := range l.places {
		who := settingsOwner(p)
		if p.Root != c.place.Root || !permissionFile(who, p.Pattern) {
			continue
		}
		// A folder of a project that could not be listed may hold any of them.
		hit := c.place.Pattern == "" || c.rel == ""
		for i := range rel {
			tail := strings.Join(rel[i:], "/")
			hit = hit || p.Pattern == tail || strings.HasPrefix(p.Pattern, tail+"/")
			if p.Root != RootProject {
				break
			}
		}
		if hit {
			l.blind[who] = true
		}
	}
}

// add takes one file of the scan. f is sealed, text is what was read of it,
// and read says whether it was read at all.
func (l *accessList) add(c cand, f File, text string, read bool) {
	// A copy in a marketplace is not installed, so it gives the agent nothing.
	if c.by != "" || strings.HasPrefix(c.place.Pattern, ".claude/plugins/marketplaces/") {
		return
	}
	if c.skip != "" {
		l.lost(c)
	}
	agent := settingsOwner(c.place)
	if agent == "" {
		return
	}
	a := l.agents[agent]
	if a == nil {
		a = &accessAgent{Access: Access{Agent: agent, Servers: []AccessServer{}, Hooks: []AccessHooks{},
			Permissions: []AccessFact{}, Settings: []AccessNotes{}, NotRead: []string{}}, events: map[string]bool{}}
		l.agents[agent] = a
	}
	pattern := c.place.Pattern
	perms := permissionFile(agent, pattern)
	if c.place.Kind != "settings" && c.place.Kind != "mcp" {
		return
	}
	scope := ScopeUser
	switch {
	case c.place.Root == RootProject:
		scope = ScopeProject
	case strings.HasPrefix(pattern, ".claude/plugins/"):
		scope = ScopePlugin
	}
	source := agent + "\x00"
	if scope == ScopeProject {
		source += strings.TrimSuffix(c.abs, c.rel[max(0, len(c.rel)-len(pattern)):])
	}
	if !l.sources[source] {
		if len(l.sources) >= maxAccessSources {
			l.cut, a.Cut, a.blind = true, true, true
			return
		}
		l.sources[source] = true
	}
	r := &reader{a: a, file: f.DisplayPath, scope: scope, ref: worstRef(f.Findings)}
	lost := func() {
		a.NotRead = append(a.NotRead, r.file)
		if perms {
			a.blind = true
			for _, name := range permNames {
				r.fact(name, Unknown, "")
			}
		}
	}
	if !read {
		lost()
		return
	}
	if isAiderSettings(path.Base(c.rel)) {
		if strings.TrimSpace(text) == "" {
			return
		}
		root, clear := parseAider(text)
		if perms {
			r.permissions(root)
		}
		if !clear {
			lost()
		}
		return
	}
	// Other YAML is not read into keys here.
	if strings.HasSuffix(strings.ToLower(c.rel), ".yml") || strings.TrimSpace(text) == "" {
		return
	}
	var root *node
	var info parseInfo
	if strings.HasSuffix(strings.ToLower(c.rel), ".toml") {
		root, info = parseTOML(text, nil)
	} else {
		name := c.rel
		if strings.EqualFold(name, ".claude.json") {
			name = ".claude.json"
		}
		var err error
		read := text
		if isOpencodeSettings(path.Base(name)) {
			read, _ = plainJSON(text)
		}
		root, info, err = parseJSON(read, partialWant(name), nil)
		if err != nil {
			root = nil
		}
	}
	if root == nil || root.kind != 'o' {
		lost()
		return
	}
	clear := r.servers(root, strings.HasSuffix(pattern, "/.mcp.json") && scope == ScopePlugin)
	r.hooks(root)
	if perms {
		r.permissions(root)
	}
	switch {
	case info.incomplete || info.broken:
		lost()
	case !clear:
		a.NotRead = append(a.NotRead, r.file)
	}
}

func worstRef(fs []Finding) *FindingRef {
	var out *FindingRef
	for _, x := range fs {
		if out == nil || sevIndex(x.Severity) < sevIndex(out.Level) {
			out = &FindingRef{ID: x.RuleID, Level: x.Severity}
		}
	}
	return out
}

// reader takes the facts of one file.
type reader struct {
	a     *accessAgent
	file  string
	scope string
	ref   *FindingRef
}

// shown is a name from a file as it may be told: masked and cut.
func shown(s string) string { return Shown(redact(s)) }

// fact notes one answer of the file. Where the file gives two, the riskier
// one stands: yes before unknown before no.
func (r *reader) fact(name, answer, profile string) {
	rank := map[string]int{No: 1, Unknown: 2, Yes: 3}
	for i := range r.a.Permissions {
		f := &r.a.Permissions[i]
		if f.Permission == name && f.File == r.file && f.Scope == r.scope && f.Profile == profile {
			if rank[answer] > rank[f.Answer] {
				f.Answer = answer
			}
			return
		}
	}
	r.a.Permissions = append(r.a.Permissions, AccessFact{Permission: name, Answer: answer, File: r.file,
		Scope: r.scope, Profile: profile, Finding: r.ref})
}

// serverProgram is the last part of the program a server runs. Only the first
// word counts: the rest would be arguments.
func serverProgram(command string) string {
	words := strings.Fields(command)
	if len(words) == 0 {
		return ""
	}
	w := strings.Trim(words[0], `"'`)
	switch {
	case strings.Contains(w, "://"):
		return hostName(w)
	case strings.Contains(w, "="):
		return "" // a variable set before the program
	}
	w = strings.TrimRight(w, "/")
	return shown(w[strings.LastIndexByte(w, '/')+1:])
}

// hostName is the host of an address: no user, password, port, path or query.
func hostName(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" {
		return ""
	}
	// An "@" further on means the address was cut in the wrong place, and what
	// looks like the host may be a part of the sign-in.
	if u.User == nil && strings.Contains(u.Path+u.RawQuery+u.Fragment, "@") {
		return ""
	}
	return shown(u.Hostname())
}

// servers lists the tool servers of a file. It says false when a part that
// should hold servers has another form.
func (r *reader) servers(root *node, flat bool) bool {
	clear := true
	var walk func(n *node, project bool, depth int)
	walk = func(n *node, project bool, depth int) {
		if n == nil || depth > 12 {
			return
		}
		for i, k := range n.keys {
			v := n.vals[i]
			switch {
			case k == "mcpServers" || k == "servers" || k == "mcp_servers" || k == "mcp" && r.a.Agent == agentOpencode && depth == 0:
				if v.kind != 'o' {
					clear = false
					continue
				}
				for j, name := range v.keys {
					if e := v.vals[j]; e.kind == 'o' {
						r.server(name, e, project)
					} else {
						clear = false
					}
				}
			case k != "hooks":
				walk(v, project || depth == 0 && k == "projects", depth+1)
			}
		}
		for _, v := range n.arr {
			walk(v, project, depth+1)
		}
	}
	walk(root, false, 0)
	// A plugin's .mcp.json may name its servers at the top.
	if flat && root.get("mcpServers") == nil {
		for i, name := range root.keys {
			if e := root.vals[i]; e.kind == 'o' && (e.get("command") != nil || e.get("url") != nil) {
				r.server(name, e, false)
			}
		}
	}
	return clear
}

// switchedOff says whether every value of the key that turns a server off says
// so. Only the agents whose settings name such a key have one.
func (r *reader) switchedOff(e *node) bool {
	key, value := "", ""
	switch r.a.Agent {
	case agentCodex, agentOpencode:
		key, value = "enabled", "false"
	case "Windsurf":
		key, value = "disabled", "true"
	default:
		return false
	}
	return switched(e, key, value)
}

func (r *reader) server(name string, e *node, project bool) {
	base := AccessServer{Name: shown(name), File: r.file, Scope: r.scope, Off: r.switchedOff(e), Finding: r.ref}
	if project {
		base.Scope = ScopeProject
	}
	var rows []AccessServer
	for _, c := range e.all("command") {
		s := base
		switch {
		case c.kind == 's':
			s.Program = serverProgram(c.s)
		case c.kind == 'a' && len(c.arr) > 0 && c.arr[0].kind == 's': // opencode
			s.Program = serverProgram(c.arr[0].s)
		}
		rows = append(rows, s)
	}
	for _, k := range []string{"url", "serverUrl", "httpUrl"} {
		for _, u := range e.all(k) {
			s := base
			if u.kind == 's' {
				s.Host = hostName(u.s)
			}
			rows = append(rows, s)
		}
	}
	if len(rows) == 0 {
		rows = []AccessServer{base}
	}
	for _, s := range rows {
		if slices.Contains(r.a.Servers, s) {
			continue
		}
		if len(r.a.Servers) >= maxAccessServers {
			r.a.Cut = true
			return
		}
		r.a.Servers = append(r.a.Servers, s)
	}
}

// hooks counts the hooks of a file and names the events they run on.
func (r *reader) hooks(root *node) {
	h := AccessHooks{File: r.file, Scope: r.scope, Events: []string{}, Finding: r.ref}
	named := map[string]bool{}
	for _, hooks := range root.all("hooks") {
		if hooks.kind != 'o' {
			h.Unknown = true
			continue
		}
		for i, event := range hooks.keys {
			v := hooks.vals[i]
			if v.kind != 'a' {
				h.Unknown = true
				continue
			}
			n := 0
			for _, entry := range v.arr {
				inner := entry.all("hooks")
				if len(inner) == 0 {
					n++
				}
				for _, in := range inner {
					if in.kind != 'a' {
						h.Unknown = true
					}
					n += len(in.arr)
				}
			}
			h.Count += n
			name := shown(event)
			if n == 0 || named[name] {
				continue
			}
			if !r.a.events[name] {
				if len(r.a.events) >= maxAccessEvents {
					r.a.Cut = true
					continue
				}
				r.a.events[name] = true
			}
			named[name] = true
			h.Events = append(h.Events, name)
		}
	}
	if h.Count > 0 || h.Unknown {
		r.a.Hooks = append(r.a.Hooks, h)
	}
}

func (r *reader) permissions(root *node) {
	notes := AccessNotes{File: r.file, Scope: r.scope}
	switch r.a.Agent {
	case agentClaude:
		r.claude(root, &notes)
	case agentCodex:
		r.codex(root, &notes)
	case agentGemini:
		r.gemini(root)
	case agentOpencode:
		r.opencode(root)
	case agentAider:
		r.aider(root)
	}
	if notes.Allow+notes.Ask+notes.Deny+notes.Trusted > 0 || notes.SkipsWarning {
		r.a.Settings = append(r.a.Settings, notes)
	}
}

// each gives answer to every one of the names.
func (r *reader) each(answer string, names ...string) {
	for _, n := range names {
		r.fact(n, answer, "")
	}
}

// objects gives the values of key that are objects; another form answers
// unknown for the names.
func (r *reader) objects(n *node, key string, names ...string) []*node {
	var out []*node
	for _, v := range n.all(key) {
		if v.kind == 'o' {
			out = append(out, v)
		} else {
			r.each(Unknown, names...)
		}
	}
	return out
}

// words gives the strings of the lists under key; another form answers unknown
// for the names. longest is the length of the longest list.
func (r *reader) words(n *node, key string, names ...string) (out []string, longest int) {
	for _, v := range n.all(key) {
		if v.kind != 'a' {
			r.each(Unknown, names...)
			continue
		}
		longest = max(longest, len(v.arr))
		for _, e := range v.arr {
			if e.kind == 's' {
				out = append(out, strings.TrimSpace(e.s))
			} else {
				r.each(Unknown, names...)
			}
		}
	}
	return out, longest
}

func boolean(n *node) (value, ok bool) {
	if n.kind != 'x' || n.s != "true" && n.s != "false" {
		return false, false
	}
	return n.s == "true", true
}

func (r *reader) claude(root *node, notes *AccessNotes) {
	asking := []string{PermCommands, PermEdits, PermNetwork}
	perms := r.objects(root, "permissions", asking...)
	sandboxed := false
	for _, s := range r.objects(root, "sandbox", PermSandbox, PermCommands) {
		on := false
		for _, v := range s.all("enabled") {
			b, ok := boolean(v)
			switch {
			case !ok:
				r.fact(PermSandbox, Unknown, "")
			case b:
				r.fact(PermSandbox, No, "")
				on, sandboxed = true, true
			default:
				r.fact(PermSandbox, Yes, "")
			}
		}
		if list, _ := r.words(s, "excludedCommands", PermSandbox); len(list) > 0 {
			r.fact(PermSandbox, Yes, "")
		}
		// In the sandbox, commands run without a question unless this is false.
		auto := s.all("autoAllowBashIfSandboxed")
		if len(auto) == 0 && on {
			r.fact(PermCommands, Yes, "")
		}
		for _, v := range auto {
			b, ok := boolean(v)
			switch {
			case !ok:
				r.fact(PermCommands, Unknown, "")
			case b && on:
				r.fact(PermCommands, Yes, "")
			}
		}
	}
	for _, o := range append([]*node{root}, perms...) {
		for _, m := range o.all("defaultMode") {
			mode, _ := m.str()
			switch mode {
			case "bypassPermissions":
				r.each(Yes, asking...)
			case "auto":
				r.each(Yes, PermCommands, PermEdits)
			case "acceptEdits":
				r.fact(PermEdits, Yes, "")
				r.fact(PermCommands, No, "")
			case "default", "plan", "dontAsk":
				r.each(No, PermCommands, PermEdits)
			default:
				r.each(Unknown, asking...)
			}
		}
		for _, v := range o.all("skipDangerousModePermissionPrompt") {
			b, _ := boolean(v)
			notes.SkipsWarning = notes.SkipsWarning || b
		}
	}
	for _, p := range perms {
		allow, n := r.words(p, "allow", asking...)
		notes.Allow = max(notes.Allow, n)
		_, n = r.words(p, "ask")
		notes.Ask = max(notes.Ask, n)
		_, n = r.words(p, "deny")
		notes.Deny = max(notes.Deny, n)
		for _, s := range allow {
			switch {
			case s == "*":
				r.each(Yes, asking...)
			case s == "Bash" || anyShellRe.MatchString(s):
				r.fact(PermCommands, Yes, "")
				// A free shell reaches the network, unless a sandbox holds it.
				if sandboxed {
					r.fact(PermNetwork, Unknown, "")
				} else {
					r.fact(PermNetwork, Yes, "")
				}
			case slices.Contains([]string{"Edit", "Edit(*)", "Edit(**)", "Write", "Write(*)", "Write(**)"}, s):
				r.fact(PermEdits, Yes, "")
			case s == "WebFetch" || s == "WebFetch(*)" || s == "WebFetch(domain:*)":
				r.fact(PermNetwork, Yes, "")
			}
		}
	}
}

// codexValues are the strings under key: "" when there is none, "?" for a
// value of another type or one that is not known.
func codexValues(n *node, key string, known ...string) []string {
	var out []string
	for _, v := range n.all(key) {
		if s, ok := v.str(); ok && slices.Contains(known, s) {
			out = append(out, s)
		} else {
			out = append(out, "?")
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// codexTable reads the keys of the file's top or of one profile.
func (r *reader) codexTable(t *node, profile string) {
	net := "" // network_access of the workspace sandbox
	for _, w := range t.all("sandbox_workspace_write") {
		if w.kind != 'o' {
			net = "?"
			continue
		}
		for _, v := range w.all("network_access") {
			b, ok := boolean(v)
			switch {
			case ok && b:
				net = "true"
			case !ok && net != "true":
				net = "?"
			case ok && net == "":
				net = "false"
			}
		}
	}
	for _, a := range codexValues(t, "approval_policy", "never", "on-failure", "on-request", "untrusted") {
		for _, s := range codexValues(t, "sandbox_mode", "danger-full-access", "workspace-write", "read-only") {
			r.codexPair(a, s, net, profile)
		}
	}
}

func (r *reader) codexPair(approval, sandbox, net, profile string) {
	fact := func(name, answer string) { r.fact(name, answer, profile) }
	free := approval == "never" || approval == "on-failure" || approval == "on-request"
	switch {
	case free:
		fact(PermCommands, Yes)
	case approval == "untrusted":
		fact(PermCommands, No)
	case approval == "?":
		fact(PermCommands, Unknown)
	}
	switch {
	case sandbox == "read-only":
		fact(PermEdits, No)
	case free && (sandbox == "workspace-write" || sandbox == "danger-full-access"):
		fact(PermEdits, Yes)
	case approval != "" || sandbox != "":
		fact(PermEdits, Unknown)
	}
	switch {
	case sandbox == "read-only":
		fact(PermNetwork, No)
	case sandbox == "danger-full-access":
		if free {
			fact(PermNetwork, Yes)
		} else {
			fact(PermNetwork, Unknown)
		}
	case sandbox == "workspace-write" && (net == "" || net == "false"):
		fact(PermNetwork, No)
	case sandbox == "workspace-write" && net == "true" && approval != "untrusted" && approval != "?":
		fact(PermNetwork, Yes)
	case sandbox != "" || net == "true" || net == "?":
		fact(PermNetwork, Unknown)
	}
	switch sandbox {
	case "danger-full-access":
		fact(PermSandbox, Yes)
	case "workspace-write", "read-only":
		fact(PermSandbox, No)
	case "?":
		fact(PermSandbox, Unknown)
	}
}

func (r *reader) codex(root *node, notes *AccessNotes) {
	r.codexTable(root, "")
	seen := map[string]bool{}
	for _, ps := range r.objects(root, "profiles", permNames...) {
		for i, name := range ps.keys {
			if ps.vals[i].kind != 'o' {
				continue
			}
			if seen[name] = true; len(seen) > maxAccessEvents {
				r.a.Cut, r.a.blind = true, true
				return
			}
			r.codexTable(ps.vals[i], shown(name))
		}
	}
	trusted := map[string]bool{}
	for _, ps := range root.all("projects") {
		for i, name := range ps.keys {
			for _, l := range ps.vals[i].all("trust_level") {
				if s, _ := l.str(); s == "trusted" {
					trusted[name] = true
				}
			}
		}
	}
	notes.Trusted = len(trusted)
}

func (r *reader) gemini(root *node) {
	asking := []string{PermCommands, PermEdits, PermNetwork}
	for _, g := range r.objects(root, "general", asking...) {
		for _, m := range g.all("defaultApprovalMode") {
			switch mode, _ := m.str(); mode {
			case "yolo":
				r.each(Yes, asking...)
			case "auto_edit":
				r.fact(PermEdits, Yes, "")
				r.fact(PermCommands, No, "")
			case "default", "plan":
				r.each(No, PermCommands, PermEdits)
			default:
				r.each(Unknown, asking...)
			}
		}
	}
	for _, t := range r.objects(root, "tools", PermCommands, PermEdits, PermNetwork, PermSandbox) {
		allowed, _ := r.words(t, "allowed", asking...)
		for _, s := range allowed {
			switch s {
			case "run_shell_command", "ShellTool":
				r.each(Yes, PermCommands, PermNetwork)
			case "write_file", "replace":
				r.fact(PermEdits, Yes, "")
			case "web_fetch":
				r.fact(PermNetwork, Yes, "")
			}
		}
		for _, v := range t.all("sandbox") {
			b, ok := boolean(v)
			s, str := v.str()
			switch {
			case ok && b, str && slices.Contains([]string{"docker", "podman", "sandbox-exec"}, s):
				r.fact(PermSandbox, No, "")
			case ok:
				r.fact(PermSandbox, Yes, "")
			default:
				r.fact(PermSandbox, Unknown, "")
			}
		}
	}
}

// opencodeAnswer is the answer of one permission value.
func opencodeAnswer(v *node) string {
	switch s, _ := v.str(); s {
	case "allow":
		return Yes
	case "ask", "deny":
		return No
	}
	return Unknown
}

func (r *reader) opencode(root *node) {
	keys := map[string]string{PermCommands: "bash", PermEdits: "edit", PermNetwork: "webfetch"}
	for _, p := range root.all("permission") {
		if p.kind != 'o' {
			r.each(opencodeAnswer(p), PermCommands, PermEdits, PermNetwork)
			continue
		}
		for _, name := range permNames[:3] {
			values := p.all(keys[name])
			if len(values) == 0 {
				values = p.all("*")
			}
			for _, v := range values {
				if v.kind != 'o' {
					r.fact(name, opencodeAnswer(v), "")
					continue
				}
				// Patterns: "*" is every command; without it the default stands.
				every := v.all("*")
				if len(every) == 0 {
					r.fact(name, Yes, "")
				}
				for _, e := range every {
					r.fact(name, opencodeAnswer(e), "")
				}
			}
		}
	}
}

// aider reads "yes-always", which answers every question of aider with yes. A
// word that is neither yes nor no is unknown. No never says that aider asks: it
// edits files and runs its test and lint commands without a question.
func (r *reader) aider(root *node) {
	for _, n := range values(root, "yes-always") {
		answer := ""
		switch strings.ToLower(n.s) {
		case "true", "yes", "on", "1":
			answer = Yes
		case "false", "no", "off", "0", "":
			continue
		default:
			answer = Unknown
		}
		r.each(answer, PermCommands, PermEdits, PermNetwork)
	}
}

// defaults are the answers an agent documents for settings that say nothing.
var defaults = map[string]map[string]string{
	agentClaude: {PermCommands: No, PermEdits: No, PermSandbox: Yes},
	agentGemini: {PermCommands: No, PermEdits: No, PermSandbox: Yes},
	agentOpencode: {PermCommands: Yes, PermEdits: Yes, PermNetwork: Yes,
		PermSandbox: Yes},
}

// result closes the list. short says that files may be missing from the scan,
// so no default is certain.
func (l *accessList) result(short bool) []Access {
	out := make([]Access, 0, len(l.agents))
	for name, a := range l.agents {
		blind := short || l.cut || a.blind || l.blind[name]
		a.Cut = a.Cut || short
		for _, perm := range permNames {
			// The person's own settings count in every folder, so without a
			// word from them the default is told beside what projects say.
			if slices.ContainsFunc(a.Permissions, func(f AccessFact) bool {
				return f.Permission == perm && f.Scope == ScopeUser && f.Profile == ""
			}) {
				continue
			}
			f := AccessFact{Permission: perm, Answer: Unknown}
			if d := defaults[name][perm]; d != "" && !blind {
				f.Answer, f.Default = d, true
			}
			a.Permissions = append(a.Permissions, f)
		}
		sort.SliceStable(a.Permissions, func(i, j int) bool {
			return slices.Index(permNames, a.Permissions[i].Permission) < slices.Index(permNames, a.Permissions[j].Permission)
		})
		a.seal()
		out = append(out, a.Access)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Agent < out[j].Agent })
	return out
}
