// Package agentcheck finds the files that AI coding agents read as memory,
// instructions, settings, tool (MCP) servers, hooks and prompts, and points at
// the lines that look like an attack. It only reads: it never writes, moves or
// runs anything and never opens the network. Every file is opened without
// following a link, at most 2 MiB of it is read, and a secret it meets is
// shown masked in every field of the result.
package agentcheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
)

const (
	maxFileBytes   = 2 << 20
	maxJSONBytes   = 64 << 20 // ~/.claude.json, of which only the MCP parts are read
	maxRowFiles    = 1000
	maxRowDirs     = 5000
	maxFiles       = 5000
	maxDirs        = 20000
	maxFindings    = 100
	maxStarLevels  = 6
	maxProjectDeep = 4
)

// Place is one row of the catalogue. Pattern is relative to the home folder
// (or to a project folder). "*" matches inside one name, "**" any depth, at
// most 6 levels.
type Place struct {
	Agent   string `json:"agent"`
	Kind    string `json:"kind"` // memory, instructions, settings, mcp, hook, prompt
	Pattern string `json:"pattern"`
}

// DefaultCatalogue is the table of agent files below the home folder.
func DefaultCatalogue() []Place {
	cc, cd, cx, cu, ge, ws, vs := "Claude Code", "Claude desktop", "Codex", "Cursor", "Gemini CLI", "Windsurf", "VS Code (Copilot)"
	return []Place{
		{cc, "instructions", ".claude/CLAUDE.md"},
		{cc, "settings", ".claude/settings.json"},
		{cc, "memory", ".claude/projects/*/memory/*.md"},
		{cc, "instructions", ".claude/agents/*.md"},
		{cc, "prompt", ".claude/commands/**/*.md"},
		{cc, "instructions", ".claude/skills/**/SKILL.md"},
		{cc, "hook", ".claude/hooks/**"},
		{cc, "mcp", ".claude.json"},
		{cd, "mcp", "Library/Application Support/Claude/claude_desktop_config.json"},
		{cx, "instructions", ".codex/AGENTS.md"},
		{cx, "mcp", ".codex/config.toml"},
		{cx, "prompt", ".codex/prompts/*.md"},
		{cu, "mcp", ".cursor/mcp.json"},
		{cu, "instructions", ".cursor/rules/**"},
		{ge, "instructions", ".gemini/GEMINI.md"},
		{ge, "settings", ".gemini/settings.json"},
		{ws, "memory", ".codeium/windsurf/memories/**"},
		{ws, "mcp", ".codeium/windsurf/mcp_config.json"},
		{vs, "settings", "Library/Application Support/Code/User/settings.json"},
		{vs, "prompt", "Library/Application Support/Code/User/prompts/**"},
	}
}

// ProjectPlaces is the "Projects" row: the patterns applied under each
// project folder and under its subfolders, at most 4 levels down.
func ProjectPlaces() []Place {
	p := "Projects"
	return []Place{
		{p, "instructions", "CLAUDE.md"},
		{p, "instructions", "AGENTS.md"},
		{p, "instructions", "GEMINI.md"},
		{p, "instructions", ".cursorrules"},
		{p, "instructions", ".cursor/rules/**"},
		{p, "mcp", ".mcp.json"},
		{p, "mcp", ".cursor/mcp.json"},
		{p, "mcp", ".vscode/mcp.json"},
		{p, "settings", ".gemini/settings.json"},
		{p, "settings", ".claude/settings.json"},
		{p, "settings", ".claude/settings.local.json"},
		{p, "hook", ".claude/hooks/**"},
		{p, "prompt", ".claude/commands/**/*.md"},
		{p, "instructions", ".claude/**/*.md"},
		{p, "instructions", ".github/copilot-instructions.md"},
	}
}

// Finding is one line that a rule points at. Every string field goes through
// redact (see seal) before it leaves the package.
type Finding struct {
	RuleID   string `json:"ruleId"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
	Line     int    `json:"line"` // the line in the file on disk
	Excerpt  string `json:"excerpt"`
	// JSONPath names the member of a JSON or TOML file the finding is about,
	// for example projects["/p"].mcpServers.b.url.
	JSONPath string `json:"jsonPath,omitempty"`
}

// File is one agent file. Every string field but Path goes through redact
// (see seal) before it leaves the package.
type File struct {
	Agent        string    `json:"agent"`
	Kind         string    `json:"kind"`
	Path         string    `json:"path" redact:"no"` // the real path, not masked: use it to act on the file, never to show it
	DisplayPath  string    `json:"displayPath"`      // the path with control and hidden characters written as <U+XXXX>: use it to show the file
	Size         int64     `json:"size"`
	Modified     time.Time `json:"modified"`
	SHA256       string    `json:"sha256,omitempty" redact:"no"` // a hash of the content, the key of a Keep
	TooLarge     bool      `json:"tooLarge,omitempty"`
	Unreadable   bool      `json:"unreadable,omitempty"`
	ErrorKind    string    `json:"errorKind,omitempty"`
	Ignored      bool      `json:"ignored,omitempty"`
	Incomplete   bool      `json:"incomplete,omitempty"` // the time ran out, or a part was too deep to read
	Findings     []Finding `json:"findings,omitempty"`
	MoreFindings int       `json:"moreFindings,omitempty"`
	// High, Medium and Low count every finding, also those past the cap.
	High   int `json:"high,omitempty"`
	Medium int `json:"medium,omitempty"`
	Low    int `json:"low,omitempty"`
}

// Options says what to scan.
type Options struct {
	Home     string
	Projects []string
	Rules    []Rule
	Ignore   map[string]string // path -> sha256 of the content that was kept
	// FileBudget is the time one file may take to check; the default is 5 s.
	// A file that runs out is returned with Incomplete set.
	FileBudget time.Duration
	// ScanBudget is the time all files together may take to check; the
	// default is 60 s. A file not checked in time is listed with Incomplete
	// set and no findings.
	ScanBudget time.Duration
}

// seal sends every string of a finding through redact. A new string field
// must be added here; TestSealCoversEveryField fails until it is.
func (f *Finding) seal() {
	for _, p := range []*string{&f.RuleID, &f.Kind, &f.Severity, &f.Reason, &f.Excerpt, &f.JSONPath} {
		*p = redact(*p)
	}
}

// seal sends every string of a file through redact, but Path and SHA256
// (marked redact:"no"), which are needed to act on the file. DisplayPath goes
// through redactPath, where a '/' ends a base64 run, so a long path is not
// taken for a key. The findings were sealed when they were made.
func (f *File) seal() {
	f.DisplayPath = redactPath(f.Path)
	for _, p := range []*string{&f.Agent, &f.Kind, &f.ErrorKind} {
		*p = redact(*p)
	}
}

// Result is the outcome of one scan.
type Result struct {
	Files     []File `json:"files"`
	Truncated bool   `json:"truncated,omitempty"`
}

type base struct{ abs, display string }

type cand struct {
	place   Place
	rel     string
	abs     string
	display string
	size    int64
	mtime   time.Time
}

type walker struct {
	ctx        context.Context
	seen       map[string]bool
	cands      []cand
	dirs       int
	truncated  bool // the file cap of this phase (home, then projects) is reached
	cut        bool
	rowFiles   int
	rowDirs    int
	phaseStart int // the first candidate of this phase
}

// phase starts the projects with their own file budget, so the home rows
// cannot starve them.
func (w *walker) phase() {
	w.row()
	w.cut = w.cut || w.truncated
	w.truncated = false
	w.phaseStart = len(w.cands)
}

func (w *walker) stop() bool {
	return w.truncated || w.rowFiles >= maxRowFiles || w.rowDirs >= maxRowDirs || w.ctx.Err() != nil
}

// row starts a new catalogue row with its own file and folder budget. A row
// that runs out of its budget marks the result as cut short, and the other
// rows go on.
func (w *walker) row() {
	if w.rowFiles >= maxRowFiles || w.rowDirs >= maxRowDirs {
		w.cut = true
	}
	w.rowFiles, w.rowDirs = 0, 0
}

func (w *walker) emit(b *base, rel string, p Place, st *unix.Stat_t) {
	display := filepath.Join(b.display, filepath.FromSlash(rel))
	if w.seen[display] {
		return
	}
	if len(w.cands)-w.phaseStart >= maxFiles {
		w.truncated = true
		return
	}
	w.seen[display] = true
	w.rowFiles++
	w.cands = append(w.cands, cand{
		place: p, rel: rel, abs: filepath.Join(b.abs, filepath.FromSlash(rel)), display: display,
		size: st.Size, mtime: time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)),
	})
}

func join(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

func hasMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

// match walks directory d along the pattern segments. Links are never
// followed and never listed.
func (w *walker) match(d *fsx.Dir, b *base, rel string, segs []string, star int, p Place) {
	if w.stop() || len(segs) == 0 {
		return
	}
	seg, last := segs[0], len(segs) == 1
	if seg == "**" {
		if !last {
			w.match(d, b, rel, segs[1:], 0, p)
		}
		names, err := d.Names()
		w.rowDirs++
		if err != nil {
			return
		}
		for _, name := range names {
			if w.stop() {
				return
			}
			id, st, err := d.Lstat(name)
			if err != nil {
				continue
			}
			switch id.Type {
			case unix.S_IFDIR:
				switch {
				case skipWorktrees(rel, name):
				case star >= maxStarLevels:
					w.cut = true // a folder too deep is not read: say the list is short
				default:
					if sub, err := d.OpenDir(name); err == nil {
						w.match(sub, b, join(rel, name), segs, star+1, p)
						sub.Close()
					}
				}
			case unix.S_IFREG:
				if last {
					w.emit(b, join(rel, name), p, &st)
				}
			}
		}
		return
	}
	visit := func(name string) {
		id, st, err := d.Lstat(name)
		if err != nil {
			return
		}
		switch id.Type {
		case unix.S_IFREG:
			if last {
				w.emit(b, join(rel, name), p, &st)
			}
		case unix.S_IFDIR:
			if !last && !skipWorktrees(rel, name) {
				w.rowDirs++
				if sub, err := d.OpenDir(name); err == nil {
					w.match(sub, b, join(rel, name), segs[1:], 0, p)
					sub.Close()
				}
			}
		}
	}
	if !hasMeta(seg) {
		visit(seg)
		return
	}
	names, err := d.Names()
	if err != nil {
		return
	}
	for _, name := range names {
		if w.stop() {
			return
		}
		if ok, err := path.Match(seg, name); err == nil && ok {
			visit(name)
		}
	}
}

// skipWorktrees says whether name is the folder of Claude Code's work trees,
// each of which is a whole copy of a repository.
func skipWorktrees(rel, name string) bool {
	return name == "worktrees" && (rel == ".claude" || strings.HasSuffix(rel, "/.claude"))
}

var skipDirs = map[string]bool{"node_modules": true, ".git": true, "vendor": true, "Library": true}

func (w *walker) project(d *fsx.Dir, b *base, rel string, level int) {
	if w.stop() {
		return
	}
	w.dirs++
	if w.dirs > maxDirs {
		w.truncated = true
		return
	}
	for _, p := range ProjectPlaces() {
		w.row()
		w.match(d, b, rel, strings.Split(p.Pattern, "/"), 0, p)
	}
	if level >= maxProjectDeep {
		return
	}
	names, err := d.Names()
	if err != nil {
		return
	}
	for _, name := range names {
		if w.stop() {
			return
		}
		if skipDirs[name] || skipWorktrees(rel, name) {
			continue
		}
		id, _, err := d.Lstat(name)
		if err != nil || id.Type != unix.S_IFDIR {
			continue
		}
		if sub, err := d.OpenDir(name); err == nil {
			w.project(sub, b, join(rel, name), level+1)
			sub.Close()
		}
	}
}

func eintr(f func() error) error {
	for {
		if err := f(); err != unix.EINTR {
			return err
		}
	}
}

func errKind(err error) string {
	switch err {
	case unix.EACCES, unix.EPERM:
		return "permission"
	case unix.ENOENT:
		return "missing"
	case unix.ELOOP:
		return "link"
	}
	return "io"
}

// readFile reads one file without following a link. tooLarge is set when the
// file is over the limit; the content is then not read.
func readFile(abs string, limit int64) (data []byte, tooLarge bool, kind string) {
	var fd int
	err := eintr(func() (err error) {
		fd, err = unix.Open(abs, unix.O_RDONLY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		return err
	})
	if err != nil {
		return nil, false, errKind(err)
	}
	f := os.NewFile(uintptr(fd), "agent-file")
	defer f.Close()
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return nil, false, errKind(err)
	}
	if uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG {
		return nil, false, "not-regular"
	}
	if st.Size > limit {
		return nil, true, ""
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, errKind(err)
	}
	if int64(len(b)) > limit {
		return nil, true, ""
	}
	return b, false, ""
}

// Scan lists the agent files and checks them against the rules.
func Scan(ctx context.Context, o Options) (Result, error) {
	rules, err := compile(o.Rules)
	if err != nil {
		return Result{}, err
	}
	if !filepath.IsAbs(o.Home) {
		return Result{}, os.ErrInvalid
	}
	rh, err := filepath.EvalSymlinks(o.Home)
	if err != nil {
		return Result{}, err
	}
	w := &walker{ctx: ctx, seen: map[string]bool{}}
	root, err := fsx.OpenRoot(rh)
	if err != nil {
		return Result{}, err
	}
	hb := &base{abs: rh, display: filepath.Clean(o.Home)}
	// The rows that name one file come first, so a wide folder cannot starve them.
	places := DefaultCatalogue()
	sort.SliceStable(places, func(i, j int) bool {
		return !strings.Contains(places[i].Pattern, "*") && strings.Contains(places[j].Pattern, "*")
	})
	for _, p := range places {
		w.row()
		w.match(root, hb, "", strings.Split(p.Pattern, "/"), 0, p)
	}
	root.Close()
	// Each project has its own file and folder budget, so one project cannot
	// hide the next; and the rows that name one file in each project's own
	// folder are read for every project before any folder is walked.
	openProject := func(pr string) (*fsx.Dir, *base) {
		if !filepath.IsAbs(pr) {
			return nil, nil
		}
		if st, err := os.Lstat(pr); err != nil || st.Mode()&os.ModeSymlink != 0 {
			return nil, nil // a project folder that is itself a link is not followed
		}
		rp, err := filepath.EvalSymlinks(pr)
		if err != nil {
			return nil, nil
		}
		d, err := fsx.OpenRoot(rp)
		if err != nil {
			return nil, nil
		}
		return d, &base{abs: rp, display: filepath.Clean(pr)}
	}
	w.phase()
	for _, pr := range o.Projects {
		d, b := openProject(pr)
		if d == nil {
			continue
		}
		for _, p := range ProjectPlaces() {
			if !strings.Contains(p.Pattern, "*") && ctx.Err() == nil {
				w.row()
				w.match(d, b, "", strings.Split(p.Pattern, "/"), 0, p)
			}
		}
		d.Close()
	}
	for _, pr := range o.Projects {
		w.phase()
		w.dirs = 0
		if ctx.Err() != nil {
			break
		}
		d, b := openProject(pr)
		if d == nil {
			continue
		}
		w.project(d, b, "", 0)
		d.Close()
	}
	w.row()
	res := Result{Truncated: w.truncated || w.cut}
	scanBudget := o.ScanBudget
	if scanBudget <= 0 {
		scanBudget = 60 * time.Second
	}
	scanEnd := time.Now().Add(scanBudget)
	for _, c := range w.cands {
		if err := ctx.Err(); err != nil {
			sortFiles(res.Files)
			return res, err
		}
		var f File
		if time.Now().After(scanEnd) {
			f = File{Agent: c.place.Agent, Kind: c.place.Kind, Path: c.display, Size: c.size, Modified: c.mtime, Incomplete: true}
		} else {
			f = checkFile(ctx, c, rules, o, scanEnd)
		}
		f.seal()
		res.Files = append(res.Files, f)
	}
	sortFiles(res.Files)
	return res, ctx.Err()
}

func sortFiles(fs []File) {
	sort.Slice(fs, func(i, j int) bool {
		if fs[i].Agent != fs[j].Agent {
			return fs[i].Agent < fs[j].Agent
		}
		return fs[i].Path < fs[j].Path
	})
}

// partialWant says which members of a large or mixed JSON file are read.
func partialWant(pattern string) func(path []string, key string) bool {
	switch {
	case pattern == ".claude.json":
		return func(path []string, key string) bool {
			switch {
			case len(path) == 0:
				return key == "mcpServers" || key == "projects"
			case len(path) == 2 && path[0] == "projects":
				return key == "mcpServers"
			}
			return true
		}
	case strings.HasSuffix(pattern, "Code/User/settings.json"):
		return func(path []string, key string) bool {
			if len(path) > 0 {
				return true
			}
			l := strings.ToLower(key)
			return strings.HasPrefix(l, "mcp") || strings.HasPrefix(l, "chat.") ||
				strings.HasPrefix(l, "github.copilot") || strings.HasPrefix(l, "claude")
		}
	}
	return nil
}

func checkFile(ctx context.Context, c cand, rules []crule, o Options, scanEnd time.Time) File {
	f := File{Agent: c.place.Agent, Kind: c.place.Kind, Path: c.display, Size: c.size, Modified: c.mtime}
	want := partialWant(c.place.Pattern)
	limit := int64(maxFileBytes)
	if want != nil && c.place.Pattern == ".claude.json" {
		limit = maxJSONBytes
	}
	data, tooLarge, ek := readFile(c.abs, limit)
	switch {
	case ek != "":
		f.Unreadable, f.ErrorKind = true, ek
		return f
	case tooLarge:
		f.TooLarge = true
		return f
	}
	text := string(data)
	budget := o.FileBudget
	if budget <= 0 {
		budget = 5 * time.Second
	}
	end := time.Now().Add(budget)
	if end.After(scanEnd) {
		end = scanEnd
	}
	stop := func() bool { return ctx.Err() != nil || time.Now().After(end) }
	res := analyze(rules, c.place.Kind, path.Base(c.rel), o.Home, text, docOpts{want: want, stop: stop})
	// For a file read in part, the hash covers the part that was read, so a
	// change elsewhere in the file does not raise a kept file again.
	sum := sha256.Sum256(data)
	if want != nil {
		sum = sha256.Sum256([]byte(res.keep))
	}
	f.SHA256 = hex.EncodeToString(sum[:])
	if h, ok := o.Ignore[c.display]; ok && h == f.SHA256 {
		f.Ignored = true
		return f
	}
	f.Findings, f.MoreFindings, f.Incomplete = res.findings, res.more, res.cutShort
	f.High, f.Medium, f.Low = res.counts[0], res.counts[1], res.counts[2]
	return f
}
