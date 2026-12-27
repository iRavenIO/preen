// Package agentcheck finds the files that AI coding agents read as memory,
// instructions, settings, tool (MCP) servers, hooks and prompts, and points at
// the lines that look like an attack. It only reads: it never writes or moves
// anything and never opens the network. Every file is opened without
// following a link, at most 2 MiB of it is read, and a secret it meets is
// shown masked in every field of the result. It also lists the jobs that run
// by themselves (see Job); to read the cron table it runs one fixed program,
// /usr/bin/crontab -l.
package agentcheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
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
	maxProjectDeep = 12
	// The most one result holds, which is what a client takes of each.
	maxResultFiles = 20000
	maxResultJobs  = 5000
)

// Place is one row of the catalogue. Pattern is relative to the home folder
// or to a project folder, as Root says. "*" matches inside one name, "**" any
// depth, at most 6 levels. A project place is applied under each project
// folder and under its subfolders, at most 12 levels down.
type Place struct {
	Agent   string `json:"agent"`
	Kind    string `json:"kind"` // memory, instructions, settings, mcp, hook, prompt, task
	Pattern string `json:"pattern"`
	Root    string `json:"root"` // home or project
}

// ErrNoRules says that a scan was asked for without rules or places. A check
// with nothing to look for must not say that nothing was found.
var ErrNoRules = errors.New("agentcheck: the rules are missing")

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
	// InFile is set on a finding of a job that the list of its file already
	// holds: a total counts it there and not again.
	InFile bool `json:"inFile,omitempty"`
}

// File is one agent file. Every string field but Path goes through redact
// (see seal) before it leaves the package.
type File struct {
	Agent       string `json:"agent"`
	Kind        string `json:"kind"`
	Path        string `json:"path" redact:"no"` // where the agent looks for it, not masked: use it to act on the file, never to show it
	DisplayPath string `json:"displayPath"`      // the path with control and hidden characters written as <U+XXXX>: use it to show the file
	// RealPath is set when the file was read behind a link, ImportedBy when it
	// is listed only because an @ line of that file names it. Both are only
	// for showing.
	RealPath     string    `json:"realPath,omitempty"`
	ImportedBy   string    `json:"importedBy,omitempty"`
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
	// AlsoAt names, for showing, the marketplace copies with the same content.
	AlsoAt []string `json:"alsoAt,omitempty"`
}

// Options says what to scan.
type Options struct {
	Home     string
	Projects []string
	Rules    []Rule
	Places   []Place           // from the data file, see ParseData
	Ignore   map[string]string // path -> sha256 of the content that was kept
	// FileBudget is the time one file may take to check; the default is 5 s.
	// A file that runs out is returned with Incomplete set.
	FileBudget time.Duration
	// ScanBudget is the time all files together may take to check; the
	// default is 60 s. A file not checked in time is listed with Incomplete
	// set and no findings.
	ScanBudget time.Duration
	// Programs are the names of the agents' programs, from the data file. Jobs
	// are listed only when it is set.
	Programs []string
	// LaunchFolders are the folders of launchd jobs; nil means the person's and
	// the system's LaunchAgents and LaunchDaemons.
	LaunchFolders []string
	// Crontab lists the person's cron table; nil means /usr/bin/crontab.
	Crontab CronRunner
	// clock measures ScanBudget and FileBudget; nil means time.Now. A test
	// sets one that counts looks, so that a busy Mac does not change the result.
	clock func() time.Time
}

func (o Options) now() time.Time {
	if o.clock != nil {
		return o.clock()
	}
	return time.Now()
}

// seal sends every string of a finding through redact. A new string field
// must be added here; TestSealCoversEveryField fails until it is.
func (f *Finding) seal() {
	for _, p := range []*string{&f.RuleID, &f.Kind, &f.Severity, &f.Reason, &f.JSONPath} {
		*p = Shown(redact(*p))
	}
	f.Excerpt = redact(f.Excerpt) // an excerpt has its own limit
}

// maxCommandShown is the most characters of a job's command, which is what the
// person judges.
const maxCommandShown = 1000

// maxShown is the most characters of any other shown string. A client refuses an
// answer with a longer text, so one long name would hide the whole check.
const maxShown = 300

// Shown cuts a string that is only shown, at a character border. Cut after the
// masking, so that a cut never shows half a secret.
func Shown(s string) string { return cutShown(s, maxShown) }

func cutShown(s string, most int) string {
	if at := byteOfRune(s, most); at < len(s) {
		return s[:at] + "…"
	}
	return s
}

// seal sends every string of a file through redact, but Path and SHA256
// (marked redact:"no"), which are needed to act on the file. DisplayPath goes
// through redactPath, where a '/' ends a base64 run, so a long path is not
// taken for a key. The findings were sealed when they were made.
func (f *File) seal() {
	f.DisplayPath = Shown(redactPath(f.Path))
	for i, p := range f.AlsoAt {
		f.AlsoAt[i] = Shown(redactPath(p))
	}
	for _, p := range []*string{&f.RealPath, &f.ImportedBy} {
		*p = Shown(redactPath(*p))
	}
	for _, p := range []*string{&f.Agent, &f.Kind, &f.ErrorKind} {
		*p = Shown(redact(*p))
	}
}

// Result is the outcome of one scan.
type Result struct {
	Files     []File `json:"files"`
	Jobs      []Job  `json:"jobs,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	// Access is what each agent may do, from the same files (access.go).
	Access []Access `json:"access,omitempty"`
}

type base struct{ abs, display string }

type cand struct {
	skip    string // why it is listed and not read, or empty
	place   Place
	rel     string
	abs     string
	display string
	size    int64
	mtime   time.Time
	dev     uint64
	ino     uint64
	target  *target // set when the file is read behind a link or an import
	real    string  // the path it was read at, when that is not display
	by      string  // the file that names it with @, when only that lists it
}

type walker struct {
	ctx        context.Context
	clock      func() time.Time
	home       string // resolved
	shownHome  string
	own        []string // the folders the check reads: the home, then the projects
	seen       map[string]bool
	cands      []cand
	dirs       int
	truncated  bool // the file cap of this phase (home, then projects) is reached
	cut        bool
	rowFiles   int
	rowDirs    int
	phaseStart int // the first candidate of this phase
	inProjects []Place
	end        time.Time // when the walk gives up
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
	if !w.end.IsZero() && w.clock().After(w.end) {
		w.cut = true
		return true
	}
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
		dev: uint64(st.Dev), ino: st.Ino,
	})
}

// skipped lists a file or folder of a place that could not be looked into, with
// the reason. An agent reads such a file all the same, so leaving it out without
// a word would let the check say that nothing was found.
func (w *walker) skipped(b *base, rel string, p Place, why string) {
	n := len(w.cands)
	w.emit(b, rel, p, &unix.Stat_t{})
	if len(w.cands) > n {
		w.cands[n].skip = why
	}
}

// skippedErr is skipped for an error. What is not there is not missed.
func (w *walker) skippedErr(b *base, rel string, p Place, err error) {
	if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) {
		w.skipped(b, rel, p, errKind(err))
	}
}

// skippedLink lists a link that leads to a folder, or to a file when a file is
// looked for. Only the type of its target is asked for.
func (w *walker) skippedLink(b *base, rel string, p Place, wantFile bool) {
	_, st, why := follow(filepath.Join(b.abs, filepath.FromSlash(rel)), w.own)
	kind := uint32(st.Mode) & unix.S_IFMT
	switch {
	case why == "missing":
	case why == "permission":
		w.skipped(b, rel, p, why)
	// What was not touched is of no known type, so it is listed.
	case why != "", wantFile && kind == unix.S_IFREG, !wantFile && kind == unix.S_IFDIR:
		w.skipped(b, rel, p, "link")
	}
}

// linked lists a link where a file is looked for: the file behind it when that
// may be read, and else the link as not checked.
func (w *walker) linked(b *base, rel string, p Place) {
	abs := filepath.Join(b.abs, filepath.FromSlash(rel))
	t, st, why := resolveTarget(abs, w.own, strings.EqualFold(rel, ".claude.json"))
	if why != "" {
		w.skippedLink(b, rel, p, true)
		return
	}
	n := len(w.cands)
	w.emit(b, rel, p, &st)
	if len(w.cands) > n {
		w.cands[n].target = &t
		w.cands[n].real = filepath.Join(w.shownHome, t.rel)
	}
}

func join(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

func hasMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

// match walks directory d along the pattern segments. Links are never
// followed; one that an agent would follow is listed as not checked.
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
			w.skippedErr(b, rel, p, err)
			return
		}
		for _, name := range names {
			if w.stop() {
				return
			}
			if secretStore(name) {
				w.skippedSecret(d, b, rel, name, p, last, true)
				continue
			}
			id, st, err := d.Lstat(name)
			if err != nil {
				w.skippedErr(b, join(rel, name), p, err)
				continue
			}
			if id.Type != unix.S_IFREG && skipCode(rel, name) {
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
					} else {
						w.skippedErr(b, join(rel, name), p, err)
					}
				}
			case unix.S_IFLNK:
				w.skippedLink(b, join(rel, name), p, false)
				if last {
					w.linked(b, join(rel, name), p)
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
		if secretStore(name) {
			w.skippedSecret(d, b, rel, name, p, last, !last)
			return
		}
		id, st, err := d.Lstat(name)
		if err != nil {
			w.skippedErr(b, join(rel, name), p, err)
			return
		}
		if id.Type != unix.S_IFREG && skipCode(rel, name) {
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
				} else {
					w.skippedErr(b, join(rel, name), p, err)
				}
			}
		case unix.S_IFLNK:
			if last {
				w.linked(b, join(rel, name), p)
			} else {
				w.skippedLink(b, join(rel, name), p, false)
			}
		}
	}
	if !hasMeta(seg) {
		visit(seg)
		return
	}
	names, err := d.Names()
	if err != nil {
		w.skippedErr(b, rel, p, err)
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

// skippedSecret lists a name of a place that is not opened because it is the
// name of a secret file or folder: an agent reads it all the same. file and
// folder say which of the two the place would take.
func (w *walker) skippedSecret(d *fsx.Dir, b *base, rel, name string, p Place, file, folder bool) {
	id, _, err := d.Lstat(name)
	if err != nil {
		w.skippedErr(b, join(rel, name), p, err)
		return
	}
	if file && id.Type == unix.S_IFREG || folder && id.Type == unix.S_IFDIR {
		w.skipped(b, join(rel, name), p, "secret")
	}
}

// skipWorktrees says whether name is the folder of Claude Code's work trees,
// each of which is a whole copy of a repository.
func skipWorktrees(rel, name string) bool {
	return name == "worktrees" && (rel == ".claude" || strings.HasSuffix(rel, "/.claude"))
}

// skipCode says whether name is a folder of other people's code inside a skill
// or an installed plugin, which is left out as in a project.
func skipCode(rel, name string) bool {
	if name != "node_modules" && name != ".git" && name != "vendor" {
		return false
	}
	parts := strings.Split(rel, "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] != ".claude" {
			continue
		}
		// Below one skill, or below one version of one plugin.
		if parts[i+1] == "skills" && len(parts) > i+2 || parts[i+1] == "plugins" && len(parts) > i+5 {
			return true
		}
	}
	return false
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
	for _, p := range w.inProjects {
		w.row()
		w.match(d, b, rel, strings.Split(p.Pattern, "/"), 0, p)
	}
	// Links of a project's own folders are not listed: they are no place of an
	// agent, and what they lead to is mostly in the project already.
	folder := Place{Agent: projectAgent, Kind: "instructions", Root: RootProject}
	names, err := d.Names()
	if err != nil {
		w.skippedErr(b, rel, folder, err)
		return
	}
	for _, name := range names {
		if w.stop() {
			return
		}
		if skipDirs[name] || secretStore(name) || skipWorktrees(rel, name) {
			continue
		}
		id, _, err := d.Lstat(name)
		if err != nil {
			w.skippedErr(b, join(rel, name), folder, err)
			continue
		}
		if id.Type != unix.S_IFDIR {
			continue
		}
		if level >= maxProjectDeep {
			w.cut = true // a folder too deep is not read: say the list is short
			return
		}
		if sub, err := d.OpenDir(name); err == nil {
			w.project(sub, b, join(rel, name), level+1)
			sub.Close()
		} else {
			w.skippedErr(b, join(rel, name), folder, err)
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
	switch {
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return "permission"
	case errors.Is(err, unix.ENOENT):
		return "missing"
	case errors.Is(err, unix.ELOOP):
		return "link"
	}
	return "io"
}

// reading, when set by a test, is told every file that is opened by its path.
var reading func(abs string)

// readFile reads one file without following a link. tooLarge is set when the
// file is over the limit; the content is then not read.
func readFile(abs string, limit int64) (data []byte, tooLarge bool, kind string) {
	if reading != nil {
		reading(abs)
	}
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
	if len(rules) == 0 || len(o.Places) == 0 {
		return Result{}, ErrNoRules
	}
	if err := checkPlaces(o.Places); err != nil {
		return Result{}, err
	}
	if !filepath.IsAbs(o.Home) {
		return Result{}, os.ErrInvalid
	}
	rh, err := filepath.EvalSymlinks(o.Home)
	if err != nil {
		return Result{}, err
	}
	scanBudget := o.ScanBudget
	if scanBudget <= 0 {
		scanBudget = 60 * time.Second
	}
	// The walk has its own time, so a huge tree of folders ends too.
	w := &walker{ctx: ctx, seen: map[string]bool{}, clock: o.now, end: o.now().Add(scanBudget)}
	root, err := fsx.OpenRoot(rh)
	if err != nil {
		return Result{}, err
	}
	hb := &base{abs: rh, display: filepath.Clean(o.Home)}
	w.home, w.shownHome = rh, hb.display
	w.own = []string{rh}
	var places []Place
	for _, p := range o.Places {
		if p.Root == RootProject {
			w.inProjects = append(w.inProjects, p)
		} else {
			places = append(places, p)
		}
	}
	// The rows that name one file come first, so a wide folder cannot starve them.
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
		w.own = append(w.own, rp)
		return d, &base{abs: rp, display: filepath.Clean(pr)}
	}
	w.phase()
	homeFiles := len(w.cands)
	for _, pr := range o.Projects {
		d, b := openProject(pr)
		if d == nil {
			continue
		}
		for _, p := range w.inProjects {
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
	if len(w.cands) > maxResultFiles {
		w.cands, res.Truncated = w.cands[:maxResultFiles], true
	}
	scanEnd := o.now().Add(scanBudget)
	var jc *jobCheck
	if len(o.Programs) > 0 {
		jc = &jobCheck{rules: rules, o: o}
	}
	access := newAccessList(o.Places)
	done := func(err error) (Result, error) {
		res.Access = access.result(res.Truncated || err != nil)
		res.Files = mergeCopies(res.Files)
		sortFiles(res.Files)
		var cut bool
		res.Jobs, cut = capJobs(res.Jobs)
		res.Truncated = res.Truncated || cut
		sortJobs(res.Jobs)
		for i := range res.Jobs {
			res.Jobs[i].seal()
		}
		return res, err
	}
	// The home comes first. Each project then has a fair share of the time
	// that is left: what one does not use goes to those after it.
	groupOf := func(c cand, i int) string {
		best := ""
		if i >= homeFiles {
			for _, pr := range o.Projects {
				if p := filepath.Clean(pr); len(p) > len(best) && strings.HasPrefix(c.display, p+"/") {
					best = p
				}
			}
		}
		return best
	}
	groups, unread := make([]string, len(w.cands)), map[string]int{}
	for i, c := range w.cands {
		if groups[i] = groupOf(c, i); groups[i] != "" {
			unread[groups[i]]++
		}
	}
	used := map[string]time.Duration{}
	// check reads one file of a group and returns the names it loads with @.
	check := func(c cand, group string) []string {
		var f File
		var jobs []Job
		var cut bool
		var names []string
		var text string
		read := false
		if c.skip != "" {
			f = File{Agent: c.place.Agent, Kind: c.place.Kind, Path: c.display, Unreadable: true, ErrorKind: c.skip}
		} else if now := o.now(); now.After(scanEnd) {
			f = File{Agent: c.place.Agent, Kind: c.place.Kind, Path: c.display, Size: c.size, Modified: c.mtime, Incomplete: true}
		} else {
			until := scanEnd
			if group != "" {
				share := (scanEnd.Sub(now)+used[group])/time.Duration(max(1, len(unread))) - used[group]
				until = now.Add(max(0, share))
			}
			f, jobs, cut, text = checkFile(ctx, c, rules, o, until, jc)
			used[group] += o.now().Sub(now)
			read = !f.Unreadable && !f.TooLarge
			var more bool
			names, more = importNames(text)
			// Too many names matter only in a file whose names are followed.
			res.Truncated = res.Truncated || cut || more && followsImports(c)
		}
		f.RealPath, f.ImportedBy = c.real, c.by
		f.seal()
		access.add(c, f, text, read)
		res.Files = append(res.Files, f)
		markInFile(jobs, f)
		res.Jobs = append(res.Jobs, jobs...)
		return names
	}
	names := make([][]string, len(w.cands))
	for i, c := range w.cands {
		if err := ctx.Err(); err != nil {
			return done(err)
		}
		names[i] = check(c, groups[i])
		if g := groups[i]; g != "" {
			if unread[g]--; unread[g] == 0 {
				delete(unread, g)
			}
		}
	}
	// The imports, nearest first, so that the depth of a file is its shortest
	// one. A file that is listed already is followed and not listed again.
	type from struct{ at, deep int }
	var queue []from
	visited := map[int]bool{}
	byID, byPath := map[[2]uint64]int{}, map[string]int{}
	for i, c := range w.cands {
		byPath[c.display] = i
		if c.ino != 0 {
			byID[[2]uint64{c.dev, c.ino}] = i
		}
		if followsImports(c) {
			queue, visited[i] = append(queue, from{i, 0}), true
		}
	}
	added := 0
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if x.deep >= maxImportDeep {
			continue
		}
		for _, name := range names[x.at] {
			if err := ctx.Err(); err != nil {
				return done(err)
			}
			if o.now().After(scanEnd) {
				res.Truncated = true
				queue = nil
				break
			}
			c, ok := importCand(hb.display, rh, w.own, w.cands[x.at], name)
			if !ok {
				continue
			}
			at, listed := byPath[c.display]
			if !listed && c.ino != 0 {
				at, listed = byID[[2]uint64{c.dev, c.ino}]
			}
			if !listed {
				if added == maxImports || len(w.cands) >= maxResultFiles {
					res.Truncated = true
					continue
				}
				added++
				at = len(w.cands)
				w.cands = append(w.cands, c)
				byPath[c.display] = at
				if c.ino != 0 {
					byID[[2]uint64{c.dev, c.ino}] = at
				}
				groups = append(groups, groups[x.at])
				names = append(names, check(c, groups[x.at]))
			}
			if !visited[at] {
				queue, visited[at] = append(queue, from{at, x.deep + 1}), true
			}
		}
	}
	if jc != nil && ctx.Err() == nil {
		// The jobs have their own time, so many files cannot starve them.
		jc.end = o.now().Add(scanBudget)
		launch, cutLaunch := jc.launchJobs(ctx, launchFolders(o, rh))
		cron, cutCron := jc.cronJobs(ctx)
		res.Jobs = append(append(res.Jobs, launch...), cron...)
		res.Truncated = res.Truncated || cutLaunch || cutCron
	}
	return done(ctx.Err())
}

// capJobs leaves out the jobs over the limit, those with the highest findings
// last.
func capJobs(js []Job) ([]Job, bool) {
	if len(js) <= maxResultJobs {
		return js, false
	}
	rank := func(j Job) int {
		r := 3
		for _, f := range j.Findings {
			r = min(r, sevIndex(f.Severity))
		}
		return r
	}
	sort.SliceStable(js, func(a, b int) bool { return rank(js[a]) < rank(js[b]) })
	return js[:maxResultJobs], true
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
func partialWant(rel string) func(path []string, key string) bool {
	switch {
	case rel == ".claude.json":
		return func(path []string, key string) bool {
			switch {
			case len(path) == 0:
				return key == "mcpServers" || key == "projects"
			case len(path) == 2 && path[0] == "projects":
				return key == "mcpServers"
			}
			return true
		}
	case strings.HasSuffix(strings.ToLower(rel), "code/user/settings.json"):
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

func checkFile(ctx context.Context, c cand, rules []crule, o Options, scanEnd time.Time, jc *jobCheck) (File, []Job, bool, string) {
	f := File{Agent: c.place.Agent, Kind: c.place.Kind, Path: c.display, Size: c.size, Modified: c.mtime}
	// By the name found, not the pattern: a pattern in other letter case or
	// with a wildcard must not open the whole of ~/.claude.json.
	name := c.rel
	if strings.EqualFold(name, ".claude.json") {
		name = ".claude.json"
	}
	want := partialWant(name)
	limit := int64(maxFileBytes)
	if want != nil && name == ".claude.json" {
		limit = maxJSONBytes
	}
	var data []byte
	var tooLarge bool
	var ek string
	if c.target != nil {
		data, tooLarge, ek = c.target.read(limit)
	} else {
		data, tooLarge, ek = readFile(c.abs, limit)
	}
	switch {
	case ek != "":
		f.Unreadable, f.ErrorKind = true, ek
		return f, nil, false, ""
	case tooLarge:
		f.TooLarge = true
		return f, nil, false, ""
	}
	text := string(data)
	budget := o.FileBudget
	if budget <= 0 {
		budget = 5 * time.Second
	}
	end := o.now().Add(budget)
	if end.After(scanEnd) {
		end = scanEnd
	}
	stop := func() bool { return ctx.Err() != nil || o.now().After(end) }
	res := analyze(rules, c.place.Kind, path.Base(c.rel), o.Home, text, docOpts{want: want, stop: stop})
	// For a file read in part, the hash covers the part that was read, so a
	// change elsewhere in the file does not raise a kept file again.
	sum := sha256.Sum256(data)
	if want != nil {
		sum = sha256.Sum256([]byte(res.keep))
	}
	f.SHA256 = hex.EncodeToString(sum[:])
	// The jobs of a file come from the bytes read here, never from a second read.
	jobs := func(f File) (File, []Job, bool, string) {
		if jc == nil {
			return f, nil, false, text
		}
		jc.end = end
		js, cut := jc.fileJobs(ctx, f, path.Base(c.rel), text)
		return f, js, cut, text
	}
	if h, ok := o.Ignore[c.display]; ok && h == f.SHA256 {
		f.Ignored = true
		return jobs(f)
	}
	f.Findings, f.MoreFindings, f.Incomplete = res.findings, res.more, res.cutShort
	f.High, f.Medium, f.Low = res.counts[0], res.counts[1], res.counts[2]
	if pluginCode(c.place.Pattern) {
		f.Findings = append(f.Findings, codeNotJudged)
		f.Low++
	}
	return jobs(f)
}
