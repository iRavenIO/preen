// Package catalogue holds the rule entries that say which locations a module
// may touch, and the load-time checks that keep those rules safe.
package catalogue

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"gitlab.com/koushamad/preen/core/paths"
)

// Each load-time check wraps its own error, so callers and tests can tell
// them apart with errors.Is.
var (
	ErrDecode       = errors.New("catalogue file cannot be read")
	ErrField        = errors.New("invalid entry field")
	ErrRemovePolicy = errors.New("remove method not allowed for this risk")
	ErrOverlap      = errors.New("unresolvable path overlap")
	ErrProtected    = errors.New("path breaks the protected-path rules")
	ErrOwners       = errors.New("owners required")
	ErrOptions      = errors.New("missing option")
	ErrDescribe     = errors.New("invalid module or group description")
	ErrCommand      = errors.New("invalid owner command")
	ErrTool         = errors.New("invalid tool record")
	ErrApps         = errors.New("invalid application table")
	ErrRoot         = errors.New("invalid root entry")
)

type (
	Risk   string
	Remove string
	Kind   string
	// Scope says which engine scans an entry: the person's own, or the root
	// engine of the helper.
	Scope string
)

const (
	RiskSafe      Risk = "safe"
	RiskReview    Risk = "review"
	RiskNeverAuto Risk = "never-auto"

	RemoveDelete Remove = "delete"
	RemoveTrash  Remove = "trash"
	// RemoveCommand is removal by the command of the tool that owns the data.
	RemoveCommand Remove = "command"

	// ScopePerson is the default: paths below the home, the person's engine.
	ScopePerson Scope = "person"
	// ScopeRoot is for paths outside every home, the root engine. The load
	// checks of checkRootEntry hold it to the root allow-list.
	ScopeRoot Scope = "root"

	KindAny  Kind = "any"
	KindFile Kind = "file"
	KindDir  Kind = "dir"
)

// Groups that carry a rule of their own.
const (
	GroupTrash         = "trash"
	GroupBrowserCaches = "browser-caches"
)

var (
	idRE    = regexp.MustCompile(`^[a-z0-9.-]+$`)
	bundRE  = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	entryFS = "entries"
)

// Entry is one rule. Excludes is filled in by Load: paths that another entry
// claims and that the scanner must leave to that entry.
type Entry struct {
	ID         string
	Module     string
	Group      string
	Title      string
	Paths      []Pattern
	Risk       Risk
	Remove     Remove
	Owners     []string
	Kind       Kind
	Requires   []string
	MinAgeDays int
	Excludes   []Pattern

	// Scope is person (the default) or root. A root entry has absolute Paths
	// inside the root allow-list, removes by trash only, is never preselected,
	// and names ExpectedOwners.
	Scope Scope
	// ExpectedOwners, for a root entry, are the owners an item may have:
	// "root", a system user (user id below 500) such as "_mdnsresponder", or
	// "any" alone. "any" means root, the system accounts (user ids below 500)
	// and the person the engine acts for, never another person's account (user
	// id 501 or more). The load checks the names; the scan must check the
	// owner of every item against this (R4). Empty for a person entry.
	ExpectedOwners []string
	// Tie, for a root entry of the applications module, says by which rule
	// code ties an item to an app: the root scanner offers an item of such an
	// entry only when the rule holds. See checkTie.
	Tie Tie

	// Fields of remove: command entries. Tool is a tool id, Args the fixed
	// argument list with at most one {value} placeholder, ValueFrom the listed
	// field that gives the value and ValuePattern the anchored expression the
	// value must match.
	Tool         string
	Args         []string
	ValueFrom    string
	ValuePattern string
	NeedsRunning bool
	valueRE      *regexp.Regexp

	// List says the items come from a tool's list command. Such an entry has
	// no Paths.
	List *ListRef

	// KeepNewest is for device support: the newest folder is not preselected.
	KeepNewest bool
	// Marker is a file name, or a name with one * such as *.vbox, that must
	// exist inside a found folder. Only data here; the scanner uses it.
	Marker string
	// NoPreselect says the items are never preselected, although the entry is
	// safe. It is set by `preselect: false`, and only safe entries may use it.
	NoPreselect bool
	// OutsideRoot, for a list entry, is the one folder outside the home that
	// listed items may live below (such as /Library/Developer/CoreSimulator).
	// Without it a listed path outside the home is refused.
	OutsideRoot string

	// Found says the items are folders found by searching the folders the
	// person named. Such an entry has no Paths and no List.
	Found *FoundRef

	// CanDeletePermanently says the person may choose to delete this entry's
	// items directly, instead of moving them to the Trash, for one run. It is
	// set by `can_delete_permanently: true`, only on entries that are review
	// and remove: trash, and never in the files or applications module. It
	// only allows the choice; the plan decides again.
	CanDeletePermanently bool

	// Source, when set, names the code that finds the items of this entry (see
	// source.go). Such an entry has no Paths: it claims no path, and the
	// scanner reads it.
	Source string
}

// FoundRef says which folders an entry looks for in the search folders, and
// how a folder shows that it is the kind the entry means. Names are single
// path parts. A name is an item only when one of the Beside markers sits next
// to it in the same folder, or, when Inside is set, that file is inside it.
// A Beside marker is a plain name or one suffix form such as *.xcodeproj.
type FoundRef struct {
	Names  []string
	Beside []string
	Inside string
}

// MatchName reports whether name is one of the folder names. The match is
// exact: a folder called Target is not one called target.
func (f FoundRef) MatchName(name string) bool {
	for _, n := range f.Names {
		if n == name {
			return true
		}
	}
	return false
}

// MatchMarker reports whether name is one of the Beside markers, ignoring
// case. A *.ext marker fits any name that ends in .ext and has more before it.
func (f FoundRef) MatchMarker(name string) bool {
	for _, m := range f.Beside {
		if strings.HasPrefix(m, "*") {
			suf := m[1:]
			if len(name) > len(suf) && strings.EqualFold(name[len(name)-len(suf):], suf) {
				return true
			}
			continue
		}
		if strings.EqualFold(m, name) {
			return true
		}
	}
	return false
}

// ListRef names one list of a tool and the filter that picks the items.
// Filter values are compared with the text of the listed field.
type ListRef struct {
	Tool   string
	Name   string
	Filter map[string]string
}

// ValueRegexp returns the compiled value pattern, or nil when the entry has
// none.
func (e Entry) ValueRegexp() *regexp.Regexp { return e.valueRE }

func (e Entry) clone() Entry {
	e.Paths = append([]Pattern(nil), e.Paths...)
	e.Owners = append([]string(nil), e.Owners...)
	e.ExpectedOwners = append([]string(nil), e.ExpectedOwners...)
	e.Requires = append([]string(nil), e.Requires...)
	e.Excludes = append([]Pattern(nil), e.Excludes...)
	e.Args = append([]string(nil), e.Args...)
	if e.Found != nil {
		f := *e.Found
		f.Names = append([]string(nil), f.Names...)
		f.Beside = append([]string(nil), f.Beside...)
		e.Found = &f
	}
	if e.List != nil {
		l := *e.List
		if l.Filter != nil {
			l.Filter = make(map[string]string, len(e.List.Filter))
			for k, v := range e.List.Filter {
				l.Filter[k] = v
			}
		}
		e.List = &l
	}
	return e
}

// Options injects what the catalogue must not know itself. All three
// functions are required; a nil one makes Load fail rather than skip a check.
type Options struct {
	// Expand turns a "~/..." path into an absolute one.
	Expand func(string) (string, error)
	// CheckItem vets the absolute path of a literal pattern.
	CheckItem func(string) error
	// CheckParent vets the absolute literal prefix of a wildcard pattern.
	// Items sit inside that folder, so the folder itself may be protected.
	CheckParent func(string) error
	// LookupUser gives the user id of an account name, for the owners a root
	// entry expects. Nil means the system's user database.
	LookupUser func(name string) (uid int, ok bool)
}

func (o Options) validate() error {
	switch {
	case o.Expand == nil:
		return fmt.Errorf("%w: Expand", ErrOptions)
	case o.CheckItem == nil:
		return fmt.Errorf("%w: CheckItem", ErrOptions)
	case o.CheckParent == nil:
		return fmt.Errorf("%w: CheckParent", ErrOptions)
	}
	return nil
}

// Catalogue is a validated set of entries.
type Catalogue struct {
	entries    []Entry // sorted by id
	byID       map[string]int
	modules    []Module // in modules.yaml order, without the groups only a root entry uses
	rootGroups []Group  // the groups only entries of scope root use
	tools      []Tool   // in tools.yaml order
	apps       appData
	fileKinds  fileKindData
}

//go:embed entries/*.yaml
var builtinFS embed.FS

// Builtin loads the entries embedded in the binary.
func Builtin(opts Options) (*Catalogue, error) {
	sub, err := fs.Sub(builtinFS, entryFS)
	if err != nil {
		return nil, err
	}
	return Load(sub, opts)
}

type rawEntry struct {
	ID         string   `yaml:"id"`
	Module     string   `yaml:"module"`
	Group      string   `yaml:"group"`
	Title      string   `yaml:"title"`
	Paths      []string `yaml:"paths"`
	Risk       string   `yaml:"risk"`
	Remove     string   `yaml:"remove"`
	Owners     []string `yaml:"owners"`
	Kind       string   `yaml:"kind"`
	Requires   []string `yaml:"requires"`
	MinAgeDays int      `yaml:"min_age_days"`

	Scope          string   `yaml:"scope"`
	ExpectedOwners []string `yaml:"expected_owners"`
	Tie            string   `yaml:"tie"`

	Tool         string   `yaml:"tool"`
	Args         []string `yaml:"args"`
	ValueFrom    string   `yaml:"value_from"`
	ValuePattern string   `yaml:"value_pattern"`
	NeedsRunning bool     `yaml:"needs_running"`
	List         *struct {
		Tool   string            `yaml:"tool"`
		Name   string            `yaml:"name"`
		Filter map[string]string `yaml:"filter"`
	} `yaml:"list"`
	KeepNewest bool   `yaml:"keep_newest"`
	Marker     string `yaml:"marker"`
	Preselect  *bool  `yaml:"preselect"`

	CanDeletePermanently bool   `yaml:"can_delete_permanently"`
	Source               string `yaml:"source"`

	OutsideRoot string `yaml:"outside_root"`

	FoundInRoots *struct {
		Names  []string `yaml:"names"`
		Beside []string `yaml:"beside"`
		Inside string   `yaml:"inside"`
	} `yaml:"found_in_roots"`
}

// Load reads modules.yaml and every other *.yaml file at the top of fsys, in
// name order, and runs all load-time checks. It returns no catalogue when any
// check fails.
func Load(fsys fs.FS, opts Options) (*Catalogue, error) {
	if err := opts.validate(); err != nil {
		return nil, err
	}
	names, err := yamlNames(fsys)
	if err != nil {
		return nil, err
	}
	mods, err := loadDesc(fsys)
	if err != nil {
		return nil, err
	}
	tools, err := loadTools(fsys)
	if err != nil {
		return nil, err
	}
	apps, err := loadApps(fsys, opts)
	if err != nil {
		return nil, err
	}
	fileKinds, err := loadFileKinds(fsys)
	if err != nil {
		return nil, err
	}
	bc := buildCtx{modules: map[string]bool{}, tools: map[string]Tool{}}
	for _, m := range mods {
		bc.modules[m.ID] = true
	}
	for _, t := range tools {
		bc.tools[t.ID] = t
	}
	var entries []Entry
	seen := map[string]string{}
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrDecode, name, err)
		}
		raws, err := decode(name, data)
		if err != nil {
			return nil, err
		}
		for _, r := range raws {
			e, err := buildEntry(name, r, opts, bc)
			if err != nil {
				return nil, err
			}
			if prev, dup := seen[e.ID]; dup {
				return nil, fmt.Errorf("%w: %s: entry %q: id already used in %s", ErrField, name, e.ID, prev)
			}
			seen[e.ID] = name
			entries = append(entries, e)
		}
	}
	if err := checkDesc(mods, entries, len(apps.locations) > 0, len(fileKinds.byEnding) > 0); err != nil {
		return nil, err
	}
	if err := checkSources(entries); err != nil {
		return nil, err
	}
	if err := resolveOverlaps(entries); err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	mods, rootGroups := splitRootGroups(mods, entries, len(apps.locations) > 0)
	c := &Catalogue{entries: entries, byID: make(map[string]int, len(entries)), modules: mods, rootGroups: rootGroups, tools: tools, apps: apps, fileKinds: fileKinds}
	for i, e := range entries {
		c.byID[e.ID] = i
	}
	return c, nil
}

func yamlNames(fsys fs.FS) ([]string, error) {
	if fsys == nil {
		return nil, fmt.Errorf("%w: file system", ErrOptions)
	}
	items, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDecode, err)
	}
	var names []string
	for _, it := range items {
		if !it.IsDir() && path.Ext(it.Name()) == ".yaml" && it.Name() != descFile && it.Name() != toolsFile && it.Name() != appLocationsFile && it.Name() != protectedAppsFile && it.Name() != fileKindsFile {
			names = append(names, it.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

func decode(name string, data []byte) ([]rawEntry, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raws []rawEntry
	if err := dec.Decode(&raws); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrDecode, name, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: more than one YAML document", ErrDecode, name)
	}
	return raws, nil
}

// buildCtx is what an entry is checked against: the described modules and
// the known tools.
type buildCtx struct {
	modules map[string]bool
	tools   map[string]Tool
}

func buildEntry(file string, r rawEntry, opts Options, bc buildCtx) (Entry, error) {
	field := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: entry %q: %s", ErrField, file, r.ID, fmt.Sprintf(format, args...))
	}
	if !idRE.MatchString(r.ID) {
		return Entry{}, field("id must match [a-z0-9.-]+")
	}
	if !bc.modules[r.Module] {
		return Entry{}, field("unknown module %q", r.Module)
	}
	if strings.TrimSpace(r.Group) == "" {
		return Entry{}, field("group is empty")
	}
	if strings.TrimSpace(r.Title) == "" {
		return Entry{}, field("title is empty")
	}
	if len(r.Paths) == 0 && r.List == nil && r.FoundInRoots == nil && r.Source == "" {
		return Entry{}, field("paths is empty")
	}
	e := Entry{
		ID: r.ID, Module: r.Module, Group: r.Group, Title: r.Title,
		Risk: Risk(r.Risk), Remove: Remove(r.Remove), Kind: Kind(r.Kind),
		Owners: r.Owners, Requires: r.Requires, MinAgeDays: r.MinAgeDays,
		KeepNewest: r.KeepNewest, Marker: r.Marker,
		ExpectedOwners: r.ExpectedOwners, Tie: Tie(r.Tie),
	}
	switch Scope(r.Scope) {
	case "", ScopePerson:
		e.Scope = ScopePerson
	case ScopeRoot:
		e.Scope = ScopeRoot
	default:
		return Entry{}, field("scope %q is not person or root", r.Scope)
	}
	switch e.Risk {
	case RiskSafe, RiskReview, RiskNeverAuto:
	default:
		return Entry{}, field("risk %q is not safe, review or never-auto", r.Risk)
	}
	switch e.Remove {
	case RemoveDelete, RemoveTrash, RemoveCommand:
	default:
		return Entry{}, field("remove %q is not delete, trash or command", r.Remove)
	}
	switch e.Kind {
	case "":
		e.Kind = KindAny
	case KindAny, KindFile, KindDir:
	default:
		return Entry{}, field("kind %q is not any, file or dir", r.Kind)
	}
	if e.MinAgeDays < 0 {
		return Entry{}, field("min_age_days is negative")
	}
	for _, o := range e.Owners {
		if !validOwner(o) {
			return Entry{}, field("owner %q is neither a bundle id nor an absolute path", o)
		}
	}
	for _, q := range e.Requires {
		if !validRequire(q) {
			return Entry{}, field("requires %q must be a relative name without ..", q)
		}
	}
	if err := checkRootEntry(file, r, e, opts); err != nil {
		return Entry{}, err
	}
	for _, s := range r.Paths {
		parse := Parse
		if e.Scope == ScopeRoot {
			parse = ParseRoot
		}
		p, err := parse(s)
		if err != nil {
			return Entry{}, fmt.Errorf("%s: entry %q: %w", file, r.ID, err)
		}
		if e.Scope == ScopeRoot {
			if err := checkRootPattern(p); err != nil {
				return Entry{}, fmt.Errorf("%w: %s: entry %q: %v", ErrRoot, file, r.ID, err)
			}
		}
		e.Paths = append(e.Paths, p)
	}
	if e.Scope == ScopeRoot && e.Tie != "" {
		if err := checkTie(file, e); err != nil {
			return Entry{}, err
		}
	}
	if e.Scope == ScopeRoot {
		// No root item is preselected in this version (design 6.4).
		e.NoPreselect = true
	}

	if err := buildCommand(file, r, &e, bc); err != nil {
		return Entry{}, err
	}
	if err := buildFound(file, r, &e); err != nil {
		return Entry{}, err
	}
	if r.Source != "" {
		if err := checkSource(file, r, &e); err != nil {
			return Entry{}, err
		}
	}

	if r.Preselect != nil {
		switch {
		case *r.Preselect:
			return Entry{}, field("preselect may only be false; an entry that is safe is preselected by default")
		case e.Risk != RiskSafe:
			return Entry{}, field("preselect: false is only for safe entries, which are the only ones preselected")
		}
		e.NoPreselect = true
	}
	if r.OutsideRoot != "" {
		if err := checkOutsideRoot(r.OutsideRoot, r.List != nil && e.Remove == RemoveCommand, opts); err != nil {
			return Entry{}, fmt.Errorf("%w: %s: entry %q: %v", ErrField, file, e.ID, err)
		}
		e.OutsideRoot = r.OutsideRoot
	}

	// Removal policy.
	switch {
	case e.Risk == RiskNeverAuto && e.Remove == RemoveDelete:
		return Entry{}, fmt.Errorf("%w: %s: entry %q: never-auto must use remove: trash or command", ErrRemovePolicy, file, e.ID)
	case e.Remove == RemoveDelete && e.Risk != RiskSafe && !(e.Risk == RiskReview && e.Group == GroupTrash):
		return Entry{}, fmt.Errorf("%w: %s: entry %q: only safe entries may use remove: delete", ErrRemovePolicy, file, e.ID)
	}

	// Files are the person's own documents: they go to the Trash, and nothing
	// of this module is safe.
	if e.Module == filesModule {
		switch {
		case e.Remove != RemoveTrash:
			return Entry{}, fmt.Errorf("%w: %s: entry %q: files entries must use remove: trash", ErrRemovePolicy, file, e.ID)
		case e.Risk == RiskSafe:
			return Entry{}, fmt.Errorf("%w: %s: entry %q: files entries may not be safe", ErrRemovePolicy, file, e.ID)
		}
	}

	// Deleting for good is only ever the person's choice for one run, and only
	// for a kind the design names: a review entry that goes to the Trash. The
	// person's documents and the applications module never carry it.
	if r.CanDeletePermanently {
		switch {
		case e.Module == filesModule || e.Module == appsModule:
			return Entry{}, fmt.Errorf("%w: %s: entry %q: can_delete_permanently is not allowed in the %s module", ErrRemovePolicy, file, e.ID, e.Module)
		case e.Risk != RiskReview:
			return Entry{}, fmt.Errorf("%w: %s: entry %q: can_delete_permanently is only for review entries", ErrRemovePolicy, file, e.ID)
		case e.Remove != RemoveTrash:
			return Entry{}, fmt.Errorf("%w: %s: entry %q: can_delete_permanently is only for remove: trash entries", ErrRemovePolicy, file, e.ID)
		}
		e.CanDeletePermanently = true
	}

	if e.Group == GroupBrowserCaches && len(e.Owners) == 0 {
		return Entry{}, fmt.Errorf("%w: %s: entry %q: browser-caches entries need at least one owner", ErrOwners, file, e.ID)
	}

	for _, p := range e.Paths {
		if p.abs {
			continue // checked against the root lists above
		}
		if err := checkProtected(p, opts); err != nil {
			return Entry{}, fmt.Errorf("%w: %s: entry %q: %s: %v", ErrProtected, file, e.ID, p, err)
		}
	}
	return e, nil
}

// checkOutsideRoot vets the folder a list entry's outside-the-home items may
// live below: a clean absolute folder that is neither the root, nor the
// home or a folder that holds it, nor anything in the user area.
func checkOutsideRoot(root string, listCommand bool, opts Options) error {
	if !listCommand {
		return errors.New("outside_root is only for list entries that remove by command")
	}
	if !strings.HasPrefix(root, "/") || path.Clean(root) != root || strings.ContainsRune(root, 0) {
		return fmt.Errorf("outside_root %q must be a clean absolute path", root)
	}
	if root == "/" {
		return errors.New("outside_root is the root folder")
	}
	for _, bad := range []string{"/Users", "/System/Volumes/Data/Users", "/private/var/root"} {
		if r := paths.Relate(root, bad); r != paths.None {
			return fmt.Errorf("outside_root %q is %s, inside it or holds it", root, bad)
		}
	}
	home, err := opts.Expand("~")
	if err != nil {
		return err
	}
	if r := paths.Relate(root, home); r == paths.Equal || r == paths.Inside || r == paths.Contains {
		return fmt.Errorf("outside_root %q is the home folder, inside it or holds it", root)
	}
	return nil
}

func validOwner(o string) bool {
	if strings.HasPrefix(o, "/") {
		return path.Clean(o) == o && o != "/" && !strings.Contains(o, "\x00")
	}
	return bundRE.MatchString(o)
}

func validRequire(q string) bool {
	if q == "" || strings.HasPrefix(q, "/") || strings.Contains(q, "\x00") {
		return false
	}
	for _, c := range strings.Split(q, "/") {
		if c == "" || c == "." || c == ".." {
			return false
		}
	}
	return true
}

func checkProtected(p Pattern, opts Options) error {
	if p.Literal() {
		abs, err := opts.Expand(p.String())
		if err != nil {
			return err
		}
		return opts.CheckItem(abs)
	}
	abs, err := opts.Expand("~/" + strings.Join(p.prefix(), "/"))
	if err != nil {
		return err
	}
	return opts.CheckParent(abs)
}

// item is one pattern of one entry, for the pairwise overlap pass.
type item struct {
	entry int
	pat   Pattern
}

// resolveOverlaps enforces "one rule per path": it fills in Excludes, or fails
// when two patterns cannot be told apart.
func resolveOverlaps(entries []Entry) error {
	var items []item
	for i, e := range entries {
		for _, p := range e.Paths {
			items = append(items, item{i, p})
		}
	}
	excl := make([]map[string]Pattern, len(entries))
	exclude := func(owner int, p Pattern) {
		if excl[owner] == nil {
			excl[owner] = map[string]Pattern{}
		}
		excl[owner][p.String()] = p
	}
	// ancestor[a][b] is set when a pattern of a can match a strict ancestor of b's.
	ancestor := map[[2]int]bool{}
	overlap := func(a, b item, why string) error {
		if a.entry == b.entry {
			return fmt.Errorf("%w: entry %q: %s and %s %s", ErrOverlap, entries[a.entry].ID, a.pat, b.pat, why)
		}
		return fmt.Errorf("%w: entries %q (%s) and %q (%s) %s",
			ErrOverlap, entries[a.entry].ID, a.pat, entries[b.entry].ID, b.pat, why)
	}
	for i := range items {
		for j := i + 1; j < len(items); j++ {
			a, b := items[i], items[j]
			// A path below a home and an absolute path never meet.
			if a.pat.abs != b.pat.abs {
				continue
			}
			// The same place named by an entry tied by an installed id and by
			// one tied by a gone id: code puts an item in one of them only, as
			// no id is both installed and gone.
			if a.pat.String() == b.pat.String() && exclusiveTies(entries[a.entry], entries[b.entry]) {
				continue
			}
			la, lb := len(a.pat.comps), len(b.pat.comps)
			switch {
			case la == lb:
				if !intersects(a.pat, b.pat) {
					continue
				}
				switch moreSpecific(a.pat, b.pat) {
				case 1:
					if a.entry != b.entry {
						exclude(b.entry, a.pat)
					}
				case -1:
					if a.entry != b.entry {
						exclude(a.entry, b.pat)
					}
				default:
					return overlap(a, b, "match the same paths and neither is more specific")
				}
			default:
				short, long := a, b
				if la > lb {
					short, long = b, a
				}
				if !prefixIntersects(short.pat, long.pat, len(short.pat.comps)) {
					continue
				}
				// Within one entry the outer item simply covers the inner one.
				if short.entry != long.entry {
					exclude(short.entry, long.pat)
					ancestor[[2]int{short.entry, long.entry}] = true
					if ancestor[[2]int{long.entry, short.entry}] {
						return overlap(a, b, "each match an ancestor of the other's paths")
					}
				}
			}
		}
	}
	for i := range entries {
		for _, p := range excl[i] {
			entries[i].Excludes = append(entries[i].Excludes, p)
		}
		sort.Slice(entries[i].Excludes, func(x, y int) bool {
			return entries[i].Excludes[x].String() < entries[i].Excludes[y].String()
		})
	}
	return nil
}

// Entries returns copies of the person's entries, sorted by id. The entries of
// scope root are not here: the person's scan, plan and claim never see them.
// RootEntries has them.
func (c *Catalogue) Entries() []Entry {
	return c.scoped(ScopePerson, "")
}

// RootEntries returns copies of the entries of scope root that need no tie,
// sorted by id. Only the root engine reads them. An entry with a tie names a
// place, not an item: code must tie each item to an app first, so the generic
// scan never sees such an entry. TiedRootEntries has them.
func (c *Catalogue) RootEntries() []Entry {
	var out []Entry
	for _, e := range c.scoped(ScopeRoot, "") {
		if e.Tie == "" {
			out = append(out, e)
		}
	}
	if out == nil {
		out = []Entry{}
	}
	return out
}

// TiedRootEntries returns copies of the entries of scope root that carry a tie,
// sorted by id. The root scan of the applications module reads them and offers
// an item only when the rule of its tie holds.
func (c *Catalogue) TiedRootEntries() []Entry {
	out := []Entry{}
	for _, e := range c.scoped(ScopeRoot, "") {
		if e.Tie != "" {
			out = append(out, e)
		}
	}
	return out
}

// scoped returns copies of the entries of one scope, in one module when module
// is not empty.
func (c *Catalogue) scoped(s Scope, module string) []Entry {
	out := []Entry{}
	for _, e := range c.entries {
		if e.Scope == s && (module == "" || e.Module == module) {
			out = append(out, e.clone())
		}
	}
	return out
}

// Entry returns a copy of the person's entry with the given id. An entry of
// scope root is not found here: see RootEntry.
func (c *Catalogue) Entry(id string) (Entry, bool) {
	return c.byScope(id, ScopePerson)
}

// RootEntry returns a copy of the entry of scope root with the given id.
func (c *Catalogue) RootEntry(id string) (Entry, bool) {
	return c.byScope(id, ScopeRoot)
}

func (c *Catalogue) byScope(id string, s Scope) (Entry, bool) {
	i, ok := c.byID[id]
	if !ok || c.entries[i].Scope != s {
		return Entry{}, false
	}
	return c.entries[i].clone(), true
}

// Module returns copies of the person's entries of one module, sorted by id.
func (c *Catalogue) Module(name string) []Entry {
	var out []Entry
	for _, e := range c.scoped(ScopePerson, name) {
		out = append(out, e)
	}
	return out
}
