package scanner

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/startup"
)

// RootScanner scans the catalogue's entries of scope root: the places outside
// every home that the root engine may look at. It is the root engine's own
// scanner; the person's Scanner never reads these entries and refuses an
// absolute pattern. It only reads: every folder is opened by handles with no
// link followed, the folder and every item must pass the root checker's
// CheckRead (the allow-list and the protected list), and an item that the
// checker's CheckAct would refuse, or whose owner its entry does not expect, is
// listed as blocked and never offered. No item is preselected: system files are
// ticked by the person.
type RootScanner struct {
	Catalogue *catalogue.Catalogue
	Now       func() time.Time
	// Checker makes the root checker; nil means paths.NewRootChecker.
	Checker func() (*paths.RootChecker, error)
	// OwnerOK says whether an item owned by uid is one that an entry with these
	// expected owners may have. It is required: without it every item is blocked.
	OwnerOK func(expected []string, uid uint32) bool
	// OwnerOf reads the owner of an object; nil means the owner in the status.
	OwnerOf func(st *unix.Stat_t) uint32
	// OtherPerson says whether uid is the account of another person (a user id
	// of 500 or above that is not the person this scan is for). An item owned
	// by one is never listed and never measured; the scan counts them and ends
	// with one note per account. Nil means no owner is another person.
	OtherPerson func(uid uint32) bool
	// Owners takes one snapshot of the running programs of every user, once at
	// the start of a scan; nil means nothing is marked as running.
	Owners func() (OwnerCheck, error)

	// PluginOwner is the user id of the person, whose plug-ins in /Library may
	// be moved besides root's.
	PluginOwner uint32

	// The fields below are for the applications module.
	//
	// Person is the person the scan is for: their home, user id and groups.
	// The scan of the applications module needs it and never reads them from
	// the process; without it that module cannot be scanned (ErrNoSubject).
	Person *apps.Subject
	// Index builds the list of installed apps as root; nil means
	// apps.BuildAsRoot.
	Index func(ctx context.Context, s apps.Subject) (*apps.Index, error)
	// Signer reads who signed a bundle; nil means one codesig.Checker for the
	// scan.
	Signer BundleSigner
	// SystemRows reads the jobs of the two system folders; nil means
	// startup.SystemRows.
	SystemRows func(ctx context.Context, p startup.Person) (startup.SystemList, error)
	// EngineExe says which executable runs the engine, resolved. A bundle that
	// holds it is never offered. Nil means the running program.
	EngineExe func() (string, error)
}

func (sc *RootScanner) now() time.Time {
	if sc.Now != nil {
		return sc.Now()
	}
	return time.Now()
}

// RootModules lists the modules that have entries of scope root, sorted.
func (sc *RootScanner) RootModules() []string {
	if sc.Catalogue == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range sc.Catalogue.RootEntries() {
		if !seen[e.Module] {
			seen[e.Module] = true
			out = append(out, e.Module)
		}
	}
	sort.Strings(out)
	return out
}

// Scan walks the root entries of the named modules and calls emit for each item
// as soon as it is measured. It returns the session even when it was cancelled.
// A module with no entry of scope root is an unknown module.
func (sc *RootScanner) Scan(ctx context.Context, modules []string, emit func(Item)) (*Session, error) {
	if sc.Catalogue == nil {
		return nil, errors.New("scanner: no catalogue")
	}
	if len(modules) == 0 {
		return nil, fmt.Errorf("%w: no module named", ErrUnknownModule)
	}
	var mods []string
	var entries []catalogue.Entry
	seen := map[string]bool{}
	all := sc.Catalogue.RootEntries()
	allTied := sc.Catalogue.TiedRootEntries()
	var tied []catalogue.Entry
	for _, m := range modules {
		if seen[m] {
			continue
		}
		seen[m] = true
		n := 0
		for _, e := range all {
			if e.Module == m {
				entries = append(entries, e)
				n++
			}
		}
		// An entry with a tie names a place; only its tie offers an item.
		for _, e := range allTied {
			if e.Module == m {
				tied = append(tied, e)
				n++
			}
		}
		if n == 0 {
			return nil, fmt.Errorf("%w: %q has no entry of scope root", ErrUnknownModule, m)
		}
		mods = append(mods, m)
	}
	if len(tied) > 0 && sc.Person == nil {
		return nil, ErrNoSubject
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	sess := newSession(mods, append(append([]catalogue.Entry(nil), entries...), tied...))
	r := &rootRun{sc: sc, ctx: ctx, sess: sess, seen: map[string]string{}}
	r.run = &run{sc: &Scanner{Now: sc.Now}, ctx: ctx, sess: sess, emit: emit, comps: map[string]catalogue.Pattern{},
		notes: map[RuleNote]bool{}, seen: map[string]bool{}}
	err := r.scan(entries)
	if err == nil && len(tied) > 0 {
		sort.Slice(tied, func(i, j int) bool { return tied[i].ID < tied[j].ID })
		err = r.scanApplications(tied)
	}
	r.noteOthers()
	r.noteEmpties()
	state := Finished
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		state, err = OutOfTime, ctx.Err()
	case ctx.Err() != nil:
		state, err = Cancelled, ctx.Err()
	case err != nil:
		state = Failed
	}
	sess.end(state, sc.now())
	return sess, err
}

type rootRun struct {
	sc   *RootScanner
	ctx  context.Context
	sess *Session
	// run carries the parts of the person's scan that are about names and the
	// session: matching a component, the notes and handing an item over.
	run     *run
	checker *paths.RootChecker
	root    string            // the system root, with its links resolved
	seen    map[string]string // lower-case path -> id of the entry that listed it
	empties map[string]int    // group -> items of 0 bytes left out
	emptyBy map[string]string // group -> the entry the note is for

	// others counts, per account, the items of another person left out.
	others map[uint32]int

	owners    OwnerCheck
	ownersOn  bool
	ownersErr error
}

func (r *rootRun) scan(entries []catalogue.Entry) error {
	mk := r.sc.Checker
	if mk == nil {
		mk = paths.NewRootChecker
	}
	var err error
	if r.checker, err = mk(); err != nil || r.checker == nil {
		return fmt.Errorf("scanner: root checker: %v", err)
	}
	root, err := paths.SystemRoot()
	if err != nil {
		return err
	}
	if r.root, err = filepath.EvalSymlinks(root); err != nil {
		return fmt.Errorf("scanner: system root: %w", err)
	}
	if r.sc.Owners != nil {
		r.ownersOn = true
		r.owners, r.ownersErr = r.sc.Owners()
		if r.ownersErr == nil && r.owners.Running == nil {
			r.ownersErr = errors.New("scanner: no owner check")
		}
		r.run.owners, r.run.ownersOn, r.run.ownersErr = r.owners, true, r.ownersErr
	}
	for _, e := range entries {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if e.Source == catalogue.SourcePlugins {
			if err := r.scanPlugins(e); err != nil {
				return err
			}
			continue
		}
		pats := append([]catalogue.Pattern(nil), e.Paths...)
		sort.SliceStable(pats, func(i, j int) bool {
			a, b := pats[i].Components(), pats[j].Components()
			if len(a) != len(b) {
				return len(a) < len(b)
			}
			return pats[i].String() < pats[j].String()
		})
		for _, p := range pats {
			if err := r.scanPattern(e, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// noteEmpties adds one note for each group in which items of 0 bytes were left
// out.
func (r *rootRun) noteEmpties() {
	groups := make([]string, 0, len(r.empties))
	for g := range r.empties {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	// The notes of two groups would read alike, so each names its group.
	titles := map[string]string{}
	for _, g := range r.sc.Catalogue.RootGroups() {
		titles[g.ID] = g.Title
	}
	for _, g := range groups {
		n := r.empties[g]
		word := "empty items were"
		if n == 1 {
			word = "empty item was"
		}
		title := titles[g]
		if title == "" {
			title = r.sc.Catalogue.GroupTitle(g)
		}
		r.run.addNote(RuleNote{RuleID: r.emptyBy[g], Reason: ReasonEmpty, Detail: fmt.Sprintf("%d %s left out of %s", n, word, title)})
	}
}

// noteOthers adds one note for each account of another person whose items were
// left out. The note says the numeric user id and the count, never a path, a
// size or a name.
func (r *rootRun) noteOthers() {
	uids := make([]uint32, 0, len(r.others))
	for u := range r.others {
		uids = append(uids, u)
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	for _, u := range uids {
		words := fmt.Sprintf("%d items of another user (user %d) are not shown", r.others[u], u)
		if r.others[u] == 1 {
			words = fmt.Sprintf("1 item of another user (user %d) is not shown", u)
		}
		r.run.addNote(RuleNote{Reason: ReasonOtherUser, Detail: words})
	}
}

func (r *rootRun) note(e catalogue.Entry, path, reason, detail string) {
	r.run.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: reason, Detail: detail})
}

func (r *rootRun) scanPattern(e catalogue.Entry, p catalogue.Pattern) error {
	if !p.Absolute() {
		return fmt.Errorf("scanner: root entry %q has the pattern %s, which is not an absolute path", e.ID, p)
	}
	comps := p.Components()
	n := prefixLen(comps)
	if n < 1 {
		return nil
	}
	prefix, rest := comps[:n], comps[n:]
	logical := "/" + strings.Join(prefix, "/")
	if v := r.checker.CheckRead(logical); !v.Allowed {
		r.note(e, logical, ReasonProtected, string(v.Reason))
		return nil
	}
	dir, err := fsx.OpenRoot(filepath.Join(append([]string{r.root}, prefix...)...))
	if err != nil {
		switch {
		case errors.Is(err, fsx.ErrLink):
			r.note(e, logical, ReasonLink, "")
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
		default:
			r.note(e, logical, openReason(err), "")
		}
		return nil
	}
	defer dir.Close()
	id, err := dir.Identity()
	if err != nil {
		r.note(e, logical, ReasonUnreadable, "")
		return nil
	}
	return r.walk(e, dir, id.Dev, append([]string(nil), prefix...), rest)
}

func (r *rootRun) walk(e catalogue.Entry, dir *fsx.Dir, dev uint64, rel, rest []string) error {
	names, err := dir.Names()
	if err != nil {
		r.note(e, "/"+strings.Join(rel, "/"), openReason(err), "")
		return nil
	}
	for _, name := range names {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if !r.run.match(rest[0], name) {
			continue
		}
		nrel := append(append([]string(nil), rel...), name)
		if len(rest) == 1 {
			if err := r.offer(e, dir, dev, nrel); err != nil {
				return err
			}
			continue
		}
		id, _, err := dir.Lstat(name)
		if err != nil {
			continue
		}
		path := "/" + strings.Join(nrel, "/")
		switch {
		case id.Type == unix.S_IFLNK:
			r.note(e, path, ReasonLink, "")
			continue
		case id.Type != unix.S_IFDIR:
			continue
		case id.Dev != dev:
			r.note(e, path, ReasonOtherDevice, "")
			continue
		}
		sub, err := dir.OpenDir(name)
		if err != nil {
			if !errors.Is(err, unix.ENOENT) {
				r.note(e, path, openReason(err), "")
			}
			continue
		}
		err = r.walk(e, sub, dev, nrel, rest[1:])
		sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *rootRun) offer(e catalogue.Entry, dir *fsx.Dir, dev uint64, comps []string) error {
	name := comps[len(comps)-1]
	path := "/" + strings.Join(comps, "/")
	key := strings.ToLower(path)
	if by, dup := r.seen[key]; dup {
		// The same entry matched it by another pattern: nothing to say. Another
		// entry that holds it is told.
		if by != e.ID {
			r.note(e, path, ReasonDuplicate, "")
		}
		return nil
	}
	for _, x := range e.Excludes {
		if x.Match(comps) {
			return nil
		}
	}
	if v := r.checker.CheckRead(path); !v.Allowed {
		r.note(e, path, ReasonProtected, string(v.Reason))
		return nil
	}
	id, st, err := dir.Lstat(name)
	if err != nil {
		return nil // gone since the listing
	}
	switch {
	case id.Type == unix.S_IFLNK:
		r.note(e, path, ReasonLink, "")
		return nil
	case id.Dev != dev:
		r.note(e, path, ReasonOtherDevice, "")
		return nil
	case e.Kind == catalogue.KindFile && id.Type == unix.S_IFDIR, e.Kind == catalogue.KindDir && id.Type != unix.S_IFDIR:
		return nil
	}
	mtime := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	if e.MinAgeDays > 0 && !mtime.Before(r.sc.now().Add(-time.Duration(e.MinAgeDays)*24*time.Hour)) {
		return nil
	}
	if len(e.Requires) > 0 && !r.run.hasRequired(dir, name, id, e.Requires) {
		return nil
	}
	if e.Marker != "" && !r.run.hasMarker(dir, name, id, e.Marker) {
		return nil
	}
	uid := st.Uid
	if r.sc.OwnerOf != nil {
		uid = r.sc.OwnerOf(&st)
	}
	// The owner is looked at before anything is measured: the items of another
	// person are neither measured nor listed, only counted.
	if r.sc.OtherPerson != nil && r.sc.OtherPerson(uid) {
		if r.others == nil {
			r.others = map[uint32]int{}
		}
		r.others[uid]++
		r.seen[key] = e.ID
		return nil
	}
	use, err := dir.Measure(r.ctx, name, nil)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			// The limit of time cut this measurement: the item is listed and
			// cannot be picked.
			if errors.Is(cerr, context.DeadlineExceeded) {
				r.seen[key] = e.ID
				r.run.offerItem(Item{
					ID: newID(), Session: r.sess.id, Path: path,
					RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
					Risk: e.Risk, Remove: e.Remove, SizeOnDisk: use.OnDisk, NominalSize: use.Nominal, Partial: true,
					Owners: append([]string(nil), e.Owners...), Identity: id, LastUsed: mtime,
					Blocked: BlockedUnreadable, BlockedBy: blockedCutShort,
				})
			}
			return cerr
		}
		r.note(e, path, ReasonUnreadable, "")
		return nil
	}
	// The age of a folder is that of its newest content; see itemExt.
	if e.MinAgeDays > 0 && id.Type == unix.S_IFDIR &&
		(use.Partial || !use.Newest.Before(r.sc.now().Add(-time.Duration(e.MinAgeDays)*24*time.Hour))) {
		return nil
	}
	it := Item{
		ID: newID(), Session: r.sess.id, Path: path,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
		Risk: e.Risk, Remove: e.Remove,
		SizeOnDisk: use.OnDisk, NominalSize: use.Nominal, Partial: use.Partial,
		Owners: append([]string(nil), e.Owners...), Identity: id, LastUsed: use.Newest,
	}
	if it.LastUsed.IsZero() || mtime.After(it.LastUsed) {
		it.LastUsed = mtime
	}
	switch {
	case r.sc.OwnerOK == nil || !r.sc.OwnerOK(e.ExpectedOwners, uid):
		it.Blocked, it.BlockedBy = BlockedOwnerUnexpected, fmt.Sprintf("user %d", uid)
	default:
		if v := r.checker.CheckAct(path); !v.Allowed {
			it.Blocked, it.BlockedBy = BlockedNotAllowed, string(v.Reason)
		} else {
			r.run.markBlocked(&it)
		}
	}
	if use.OnDisk == 0 && !use.Partial && it.Blocked == "" {
		// Nothing to free: left out, and counted for one note per group. An item
		// whose size could not be read (Partial) is not empty and is kept, and
		// so is one that is listed as blocked, with its reason.
		if r.empties == nil {
			r.empties, r.emptyBy = map[string]int{}, map[string]string{}
		}
		r.empties[e.Group]++
		if cur, ok := r.emptyBy[e.Group]; !ok || e.ID < cur {
			r.emptyBy[e.Group] = e.ID
		}
		r.seen[key] = e.ID
		return nil
	}
	r.seen[key] = e.ID
	r.run.offerItem(it)
	return nil
}
