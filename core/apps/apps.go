// Package apps builds the index of installed apps: which bundles are in the
// app folders, what their bundle ids are, which other bundles they hold, and
// whether the index can be trusted to be complete. It only reads. Nothing is
// opened by following a link, and no size is measured here.
package apps

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/fsx"
)

// Bounds of the reading. Reaching one makes the index incomplete.
const (
	// maxRootDepth is how deep below a root a bundle or folder may sit:
	// root/a/b/c/X.app is at depth 4.
	maxRootDepth = 4
	// offerDepth is how deep an app may sit to be offered to the person.
	offerDepth = 2
)

// The other bounds are variables so that a test can lower them.
var (
	// maxRootFolders is how many folders of one root are listed.
	maxRootFolders = 5000
	// maxBundleDepth and maxBundleEntries bound the walk of one bundle for
	// nested bundles. The depth is a guard against a loop, not a size limit.
	// The entries are the folders looked at: a file costs nothing.
	maxBundleDepth   = 64
	maxBundleEntries = 2000000
)

// probeID is the app Launch Services is asked about when the index is built.
// Every Mac has it, and the answer must be "found".
const probeID = "com.apple.finder"

// App is one bundle found in an app folder.
type App struct {
	// Path is the bundle folder. Root is the app folder it was read from
	// (real in a release build, a fake folder in a test build), RootName says
	// which one: see the Root constants. Rel is the place below Root, and
	// Depth the number of components of Rel.
	Path     string
	Root     string
	RootName string
	Rel      string
	Depth    int

	// Offerable is true for a bundle the person may be offered: depth one or
	// two, no hidden name on the way, not an Apple system app, not reached
	// through a link. The others are in the index for their ids only.
	Offerable bool
	// FromLink is true for an app reached through a link in a root. Path is
	// the target, LinkPath the link, and Rel the link's place below Root.
	FromLink bool
	LinkPath string

	// Name is the file name without .app. BundleName and DisplayName are
	// CFBundleName and CFBundleDisplayName, empty when the plist has none.
	Name        string
	BundleID    string
	BundleName  string
	DisplayName string
	// IDError says why a plist exists but gave no id, empty otherwise. An app
	// with an empty BundleID and no IDError has no plist or no id key.
	IDError string
	// NestedIDs are the ids of the bundles found anywhere inside the app by
	// the bounded walk, then the ids of the privileged helpers and launchd
	// jobs the bundle carries (SMPrivilegedExecutables, the Label and file
	// name of each property list in Contents/Library/LaunchDaemons and
	// LaunchAgents, the names in Contents/Library/LaunchServices), without
	// repeats and without the app's own id.
	NestedIDs []string

	// Wrapper is true when the id came from Wrapper/<name>.app/Info.plist,
	// the form of an iPhone or iPad app.
	Wrapper bool
	// AppStore is true for an App Store receipt or the Wrapper form.
	AppStore bool
	// SystemExtension is true when the bundle holds a system extension.
	SystemExtension bool
	// HasDaemon is true when Contents/Library/LaunchDaemons or
	// Contents/Library/LaunchServices holds an entry: a launch daemon or a
	// privileged helper that outlives the app.
	HasDaemon bool

	// OwnerUID is the owner of the bundle folder, OwnedByUser whether that is
	// the current user. ParentWritable is whether the current user can write
	// the folder that holds the bundle, which a move to the Trash needs.
	OwnerUID       uint32
	OwnedByUser    bool
	ParentWritable bool

	// Identity is the bundle folder as the parent folder's handle saw it. Dev
	// is its device, as Identity.Dev says, and RootDev the device of the app
	// folder, so that a bundle on another volume can be told.
	Identity Identity
	Dev      uint64
	RootDev  uint64

	// System marks Apple's own apps from /System/Applications.
	System bool
	// MacOS is true for a bundle that macOS itself protects: under /System, or
	// carrying the restricted flag (itself, a folder above it, or the link it
	// was reached through), or on another volume than the Data volume. It is
	// never offered for removal. See protectedByMacOS.
	MacOS bool
	// LastOpened is the date Spotlight gives, zero when unknown.
	LastOpened time.Time

	// Walked is how many folders inside the bundle the walk for nested bundles
	// looked at, and Deepest the deepest level it reached.
	Walked  int
	Deepest int

	// Notes say what was cut short or special for this app.
	Notes []string
}

// Offered says whether the scanner offers the app as an item: it may be offered,
// is not Apple's system app and was not reached through a link. It is the one
// rule for that, shared by the scanner and by a reset made by bundle path.
func (a App) Offered() bool { return a.Offerable && !a.System && !a.FromLink }

// Identity is fsx.Identity, repeated so that users of the index need not
// import fsx for it.
type Identity = fsx.Identity

// State of a root after reading.
const (
	StateRead       = "read"
	StateMissing    = "missing"
	StateLink       = "link"
	StateUnreadable = "unreadable"
)

// RootState says what became of one root.
type RootState struct {
	Root
	State  string
	Detail string
}

// Link kinds.
const (
	KindLink  = "link"  // a symbolic link
	KindAlias = "alias" // a regular file named .app, which is a Finder alias
)

// Link is a link or an alias met in an app folder. None is followed here; a
// link named .app has its target read once, for the id.
type Link struct {
	Path   string
	Target string
	Kind   string
}

// Index is the set of installed apps. It does not change after Build, except
// that it remembers a Launch Services failure it meets later.
type Index struct {
	apps  []App
	byID  map[string][]int  // lower-case bundle id -> positions in apps
	owned map[string]string // lower-case bundle, nested or running id -> id as found
	roots []RootState
	links []Link

	incomplete []string

	mu       sync.Mutex
	ls       map[string]bool // id as written -> Launch Services knows it
	lsFailed []string
}

// Build reads the app folders and returns the index. It returns an error only
// for a cancelled context, or when the folders cannot be named at all (no
// home folder; in a test build, no fake root). Anything that cannot be read
// does not fail the build: it is recorded and the index says it is
// incomplete.
func Build(ctx context.Context) (*Index, error) {
	roots, err := Roots()
	if err != nil {
		return nil, err
	}
	return buildFrom(ctx, roots, runningIDs)
}

// BuildFor is Build for the home folder of a named person, see RootsFor.
func BuildFor(ctx context.Context, plainHome string) (*Index, error) {
	roots, err := RootsFor(plainHome)
	if err != nil {
		return nil, err
	}
	return buildFrom(ctx, roots, runningIDs)
}

// BuildForUsers is BuildFor for an engine that runs as root: the running
// programs that count as installed ids are those of the given users, not of
// the engine's own user. A process of those users that cannot be inspected
// makes the index incomplete.
func BuildForUsers(ctx context.Context, plainHome string, uids []uint32) (*Index, error) {
	if len(uids) == 0 {
		return nil, errors.New("apps: no user whose running programs count")
	}
	roots, err := RootsFor(plainHome)
	if err != nil {
		return nil, err
	}
	return buildFrom(ctx, roots, func() ([]string, bool, error) { return runningIDsFor(uids) })
}

// BuildForEveryone is BuildFor for an engine that runs as root and acts on
// files that belong to the whole Mac: the running programs that count as
// installed ids are those of every user, another logged-in person and a
// service user included. A process that cannot be inspected, or whose user
// cannot be read, makes the index incomplete.
func BuildForEveryone(ctx context.Context, plainHome string) (*Index, error) {
	roots, err := RootsFor(plainHome)
	if err != nil {
		return nil, err
	}
	return buildFrom(ctx, roots, runningIDsAll)
}

// buildFrom reads the roots and takes the running programs' ids from running.
func buildFrom(ctx context.Context, roots []Root, running func() ([]string, bool, error)) (*Index, error) {
	return buildFor(ctx, roots, running, nil)
}

// buildFor is buildFrom with the person the ownership questions are asked for.
func buildFor(ctx context.Context, roots []Root, running func() ([]string, bool, error), subject *Subject) (*Index, error) {
	b := &builder{ctx: ctx, roots: roots, subject: subject}
	for _, r := range roots {
		if r.Home {
			b.home = filepath.Dir(r.Path)
		}
	}
	var failed error
	for _, r := range roots {
		if failed = b.readRoot(r); failed != nil {
			break
		}
	}
	// The walks end before anything is returned: none may read on by itself.
	b.finish()
	if failed != nil {
		return nil, failed
	}
	ix := &Index{
		roots:      b.states,
		links:      b.links,
		incomplete: b.incomplete,
		byID:       map[string][]int{},
		owned:      map[string]string{},
		ls:         map[string]bool{},
	}
	ix.apps = dedupe(b.apps)
	for i := range ix.apps {
		a := &ix.apps[i]
		if t, ok := lastOpened(a.Path); ok {
			a.LastOpened = t
		}
		if a.BundleID != "" {
			k := strings.ToLower(a.BundleID)
			ix.byID[k] = append(ix.byID[k], i)
			ix.own(a.BundleID)
		}
		for _, n := range a.NestedIDs {
			ix.own(n)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The ids of what runs now are installed ids too.
	ids, complete, err := running()
	switch {
	case err != nil:
		ix.incomplete = append(ix.incomplete, fmt.Sprintf("the running programs could not be listed: %v", err))
	case !complete:
		ix.incomplete = append(ix.incomplete, "some running programs could not be inspected")
	}
	for _, id := range ids {
		ix.own(id)
	}
	// Launch Services must be able to answer, and must know Finder.
	if found, err := launchServices(probeID); err != nil {
		ix.lsFailed = append(ix.lsFailed, fmt.Sprintf("Launch Services failed: %v", err))
	} else if !found {
		ix.lsFailed = append(ix.lsFailed, "Launch Services does not know Finder, so it cannot be trusted")
	}
	return ix, nil
}

func (ix *Index) own(id string) {
	if id == "" {
		return
	}
	k := strings.ToLower(id)
	if _, ok := ix.owned[k]; !ok {
		ix.owned[k] = id
	}
}

// dedupe sorts the apps by path (case-insensitively) and drops a second copy
// of one bundle (same device and inode), keeping the one that was read from a root over one reached
// through a link.
func dedupe(in []App) []App {
	sort.SliceStable(in, func(i, j int) bool {
		a, c := strings.ToLower(in[i].Path), strings.ToLower(in[j].Path)
		if a != c {
			return a < c
		}
		if in[i].FromLink != in[j].FromLink {
			return !in[i].FromLink
		}
		return in[i].Path < in[j].Path
	})
	// One bundle is one entry, whatever the text of the path: the same
	// folder reached by another case or another link has the same device
	// and inode.
	type key struct{ dev, ino uint64 }
	seen := map[key]bool{}
	out := in[:0]
	for _, a := range in {
		k := key{a.Identity.Dev, a.Identity.Ino}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, a)
	}
	return out
}

// WithApp returns a copy of the index that also holds app, as it was read before
// its bundle left its place. The run of an uninstall uses it after the bundle
// went to the Trash: the permission reset still asks the index whether the app
// is the only copy of its id, and the app that just left is that copy. An app
// that is already in the index (the same path) is not added a second time.
func (ix *Index) WithApp(app App) *Index {
	out := &Index{
		roots:      append([]RootState(nil), ix.roots...),
		links:      append([]Link(nil), ix.links...),
		incomplete: append([]string(nil), ix.incomplete...),
		byID:       map[string][]int{},
		owned:      map[string]string{},
		ls:         map[string]bool{},
	}
	ix.mu.Lock()
	out.lsFailed = append([]string(nil), ix.lsFailed...)
	for k, v := range ix.ls {
		out.ls[k] = v
	}
	ix.mu.Unlock()
	for k, v := range ix.owned {
		out.owned[k] = v
	}
	for _, a := range ix.apps {
		out.apps = append(out.apps, copyApp(a))
	}
	have := false
	for _, a := range out.apps {
		if a.Path == app.Path {
			have = true
		}
	}
	if !have && app.Path != "" {
		out.apps = append(out.apps, copyApp(app))
		sort.SliceStable(out.apps, func(i, j int) bool {
			return strings.ToLower(out.apps[i].Path) < strings.ToLower(out.apps[j].Path)
		})
	}
	for i, a := range out.apps {
		if a.BundleID != "" {
			k := strings.ToLower(a.BundleID)
			out.byID[k] = append(out.byID[k], i)
			out.own(a.BundleID)
		}
		for _, n := range a.NestedIDs {
			out.own(n)
		}
	}
	return out
}

// copyApp copies an app with its slices, so a caller cannot change the index.
func copyApp(a App) App {
	a.NestedIDs = append([]string(nil), a.NestedIDs...)
	a.Notes = append([]string(nil), a.Notes...)
	return a
}

// Apps returns every app in a stable order: by path, case-insensitively. It
// includes the apps that are not Offerable. The result is a deep copy.
func (ix *Index) Apps() []App {
	out := make([]App, len(ix.apps))
	for i, a := range ix.apps {
		out[i] = copyApp(a)
	}
	return out
}

// NoID is how many apps have no id: no Info.plist, or one without an id key.
// Their data cannot be told from a leftover by id. An app whose plist exists
// but cannot be used is not counted: it makes the index incomplete instead.
func (ix *Index) NoID() int {
	n := 0
	for _, a := range ix.apps {
		if a.BundleID == "" && a.IDError == "" {
			n++
		}
	}
	return n
}

// Roots says what became of each root.
func (ix *Index) Roots() []RootState {
	out := make([]RootState, len(ix.roots))
	copy(out, ix.roots)
	return out
}

// Links lists the links and aliases met in the app folders.
func (ix *Index) Links() []Link {
	out := make([]Link, len(ix.links))
	copy(out, ix.links)
	return out
}

// ByID returns the apps whose own bundle id is id, ignoring case, whether or
// not they are Offerable. There is more than one when two apps share an id or
// one app is installed twice.
func (ix *Index) ByID(id string) []App {
	var out []App
	for _, i := range ix.byID[strings.ToLower(id)] {
		out = append(out, copyApp(ix.apps[i]))
	}
	return out
}

// lsFound asks Launch Services whether id is an app, through a cache keyed by
// the id exactly as written. It asks for the id as written and, when that
// differs, for its lower-case form too; found on either is found. If Launch
// Services cannot be asked the answer is true (an unknown id counts as
// installed, never as gone) and the index becomes incomplete.
func (ix *Index) lsFound(id string) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if v, ok := ix.ls[id]; ok {
		return v
	}
	forms := []string{id}
	if low := strings.ToLower(id); low != id {
		forms = append(forms, low)
	}
	for _, f := range forms {
		found, err := launchServices(f)
		if err != nil {
			if len(ix.lsFailed) == 0 {
				ix.lsFailed = append(ix.lsFailed, fmt.Sprintf("Launch Services failed: %v", err))
			}
			return true
		}
		if found {
			ix.ls[id] = true
			return true
		}
	}
	ix.ls[id] = false
	return false
}

// Installed reports whether id is the bundle id, a nested id or the id of a
// running program, ignoring case, or whether Launch Services resolves it to an
// app anywhere on the Mac. If Launch Services cannot be asked the answer is
// true and the index becomes incomplete.
//
// A caller that decides on leftovers must read Complete() after its last
// lookup, not before: a failure met by a later lookup flips it, and then every
// leftover decided so far must be dropped.
func (ix *Index) Installed(id string) bool {
	if id == "" {
		return false
	}
	if _, ok := ix.owned[strings.ToLower(id)]; ok {
		return true
	}
	return ix.lsFound(id)
}

// HasPrefixOwner reports whether an installed id is a leading part of id that
// ends at a dot: com.google.Chrome owns com.google.Chrome.app.xyz, and
// com.foo.bar does not own com.foo.barbaz. The owners are the ids the index
// holds (bundle, nested, running) and, for a prefix of at least two parts,
// whatever Launch Services resolves. It returns the longest owner, as the app
// wrote it or, for one found by Launch Services, as it stands in id. An id
// equal to id is not a prefix owner: ask Installed for that.
//
// The same rule as for Installed holds: a failing Launch Services answers
// "owned" and flips Complete(), so read Complete() after the last lookup.
func (ix *Index) HasPrefixOwner(id string) (ownerID string, ok bool) {
	for i := len(id) - 1; i > 0; i-- {
		if id[i] != '.' {
			continue
		}
		p := id[:i]
		if o, found := ix.owned[strings.ToLower(p)]; found {
			return o, true
		}
		if strings.Contains(p, ".") && ix.lsFound(p) {
			return p, true
		}
	}
	return "", false
}

// IsPrefixOfInstalled reports whether id is a leading part, ending at a dot, of
// an id the index holds (a bundle id, a nested id or the id of a running
// program), ignoring case: com.foo.bar is a prefix of com.foo.bar.helper and
// not of com.foo.barbaz, and an id is not a prefix of itself. Launch Services
// cannot answer this direction: it resolves an id to an app and cannot list
// the ids that start with another, so only the ids the index holds count.
func (ix *Index) IsPrefixOfInstalled(id string) bool {
	if id == "" {
		return false
	}
	p := strings.ToLower(id) + "."
	for k := range ix.owned {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// Complete reports whether the index can be trusted: every root and bundle was
// read to the end, the running programs were listed, and Launch Services gave
// a definite answer to everything it was asked, so far. A leftover search must
// not run on an index that is not complete.
func (ix *Index) Complete() bool { return len(ix.Incomplete()) == 0 }

// Incomplete lists why the index is not complete, in plain words.
func (ix *Index) Incomplete() []string {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	out := make([]string, 0, len(ix.incomplete)+len(ix.lsFailed))
	out = append(out, ix.incomplete...)
	return append(out, ix.lsFailed...)
}
