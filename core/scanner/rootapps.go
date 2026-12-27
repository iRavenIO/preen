package scanner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/startup"
)

// The root scan of the applications module. The
// entries of this module name places, not items: an item is offered only when
// its tie holds, and only for these ties:
//
//   - app-bundle: a bundle of the root engine's own index of apps, one or two
//     levels below /Applications, with an id that is not Apple's and not
//     Preen's, that macOS does not keep, that is no link, and that needs root.
//   - app-id: a name in one of the four folders under /Library that the forms
//     of an id tie to exactly one installed app.
//   - gone-id: a name that the rules for a leftover tie to an app that is
//     gone. The rules are the person's scan's (classifySystemName and
//     vetSystemEntry): they are not written a second time.
//
// Nothing else of those places is offered, and nothing is preselected. The scan
// only reads. It plans nothing and moves nothing.

// ErrNoSubject is returned by a scan of the applications module that was not
// told which person it is for. The person's home and user id are never taken
// from the process.
var ErrNoSubject = errors.New("scanner: the root scan of the applications module needs the person it is for")

// BundleSigner reads the signing facts of a bundle. *codesig.Checker is one.
type BundleSigner interface {
	Bundle(path string) (codesig.Facts, error)
}

// tieFolder is the folder an entry with a tie names.
func tieFolder(e catalogue.Entry) (string, bool) {
	if e.Tie == catalogue.TieAppBundle {
		return "/Applications", true
	}
	if len(e.Paths) == 0 {
		return "", false
	}
	c := e.Paths[0].Components()
	if len(c) < 2 {
		return "", false
	}
	return "/" + strings.Join(c[:len(c)-1], "/"), true
}

// cutRoot turns a physical path below the resolved system root into the names
// below it. The root is "/" in a release build, a folder below a temporary one
// in a test build; the prefix that is cut must end in exactly one slash.
func cutRoot(root, phys string) ([]string, bool) {
	prefix := root
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	rest, ok := strings.CutPrefix(phys, prefix)
	if !ok || rest == "" {
		return nil, false
	}
	return strings.Split(rest, "/"), true
}

// logicalOf turns a physical path below the resolved system root into the
// names below it.
func (r *rootRun) logicalOf(phys string) ([]string, bool) { return cutRoot(r.root, phys) }

// verdict is what the scan decided about one bundle of the index, before any
// part of it is emitted: parts follow their bundle.
type verdict struct {
	// skip is set when no item is made for the bundle, with the words why.
	skip string
	// blocked and blockedBy are set when the item is listed and never offered.
	blocked, blockedBy string
}

// partCand is a file under /Library that passed every check and waits for the
// verdict of its bundle.
type partCand struct {
	it  Item
	pos int // the installed app, -1 for a leftover
	key string
}

// applicationsRun is what the scan of the applications module keeps between
// its passes.
type applicationsRun struct {
	list     []apps.App
	byTie    map[string]catalogue.Entry
	refuse   map[string][]string // why -> names, for one note
	partsOf  map[int]int         // position of an app -> files of it under /Library
	verdicts map[int]verdict
	parts    []partCand
	book     holdBook
}

func (a *applicationsRun) refused(why, name string) { a.refuse[why] = append(a.refuse[why], name) }

func (r *rootRun) scanApplications(tied []catalogue.Entry) error {
	sc := r.sc
	subject := *sc.Person
	r.run.cat = sc.Catalogue
	ar := &applicationsRun{byTie: map[string]catalogue.Entry{}, refuse: map[string][]string{}, partsOf: map[int]int{}, verdicts: map[int]verdict{}}
	for _, e := range tied {
		if f, ok := tieFolder(e); ok {
			ar.byTie[string(e.Tie)+"|"+f] = e
		}
	}
	build := sc.Index
	if build == nil {
		build = apps.BuildAsRoot
	}
	ix, err := build(r.ctx, subject)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.run.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonIndexIncomplete,
			Detail: shorten("the list of installed apps could not be built: " + plainText(err.Error()))})
		return nil
	}
	ar.list = ix.Apps()

	// Three passes. The files under /Library are found first, only to know
	// which apps have one; then each bundle is judged and emitted; then the
	// files are emitted, each with the verdict of its own bundle.
	if err := r.collectParts(ix, ar); err != nil {
		return err
	}
	if err := r.scanBundles(ar, subject); err != nil {
		return err
	}
	if err := r.emitParts(ar); err != nil {
		return err
	}
	ar.book.flush(r.run)
	r.noteRefused(ar)
	return nil
}

// noteRefused adds one note for the bundles that were found and are not
// offered, with the reason of each group, so that nothing found is hidden.
func (r *rootRun) noteRefused(ar *applicationsRun) {
	whys := make([]string, 0, len(ar.refuse))
	total := 0
	var names []string
	for w, n := range ar.refuse {
		whys = append(whys, w)
		total += len(n)
	}
	if total == 0 {
		return
	}
	sort.Strings(whys)
	var parts []string
	for _, w := range whys {
		parts = append(parts, fmt.Sprintf("%s (%d)", w, len(ar.refuse[w])))
		names = append(names, ar.refuse[w]...)
	}
	sort.Strings(names)
	shown := names
	if len(shown) > maxNamedBundles {
		shown = shown[:maxNamedBundles]
	}
	for i, n := range shown {
		shown[i] = plainName(n)
	}
	detail := fmt.Sprintf("%d bundles not offered: %s; %s", total, strings.Join(parts, "; "), strings.Join(shown, ", "))
	if more := len(names) - len(shown); more > 0 {
		detail += fmt.Sprintf(" and %d more", more)
	}
	id := RuleLeftover
	if e, ok := ar.byTie[string(catalogue.TieAppBundle)+"|/Applications"]; ok {
		id = e.ID
	}
	r.run.addNote(RuleNote{RuleID: id, Reason: ReasonBundleRefused, Detail: shorten(detail)})
}

// bundleComps says whether an app of the index lies where an app-bundle item
// may: one or two levels below /Applications, as the entry's own patterns say.
func (r *rootRun) bundleComps(a apps.App, e catalogue.Entry) ([]string, bool) {
	if a.System || (a.RootName != apps.RootApplications && a.RootName != apps.RootUtilities) {
		return nil, false
	}
	shown := a.Path
	if a.FromLink {
		shown = a.LinkPath
	}
	comps, ok := r.logicalOf(shown)
	if !ok {
		return nil, false
	}
	return matchBundle(comps, e)
}

// matchBundle says whether the names are one or two levels below /Applications
// and fit a pattern of the entry.
func matchBundle(comps []string, e catalogue.Entry) ([]string, bool) {
	if len(comps) < 2 || len(comps) > 3 || comps[0] != "Applications" {
		return nil, false
	}
	for _, p := range e.Paths {
		if p.Match(comps) {
			return comps, true
		}
	}
	return nil, false
}

// otherPerson says whether uid is the account of another person. The scan's
// own rule is used when none was given: a user id of 500 or more that is not
// the person's.
func (r *rootRun) otherPerson(uid uint32) bool {
	if r.sc.OtherPerson != nil {
		return r.sc.OtherPerson(uid)
	}
	return uid >= 500 && r.sc.Person != nil && uid != r.sc.Person.UID
}

// ownerFacts applies the owner rules of a root entry to one item: an item of
// another person is counted and not listed (skip), an owner the entry does not
// expect blocks the item.
func (r *rootRun) ownerFacts(e catalogue.Entry, st *unix.Stat_t, key string) (blocked, by string, skip bool) {
	uid := st.Uid
	if r.sc.OwnerOf != nil {
		uid = r.sc.OwnerOf(st)
	}
	if r.otherPerson(uid) {
		if r.others == nil {
			r.others = map[uint32]int{}
		}
		r.others[uid]++
		r.seen[key] = e.ID
		return "", "", true
	}
	if r.sc.OwnerOK == nil || !r.sc.OwnerOK(e.ExpectedOwners, uid) {
		return BlockedOwnerUnexpected, fmt.Sprintf("user %d", uid), false
	}
	return "", "", false
}

// collectParts finds the files under /Library that the id rules tie to an
// installed app (app-id) or to an app that is gone (gone-id), checks each, and
// keeps it for emitParts. It counts, for each installed app, how many it has:
// that makes the app one that needs root.
func (r *rootRun) collectParts(ix *apps.Index, ar *applicationsRun) error {
	byID := systemByID(ar.list)
	folders, closeAll, err := r.run.openSystemFolders()
	defer closeAll()
	if err != nil {
		return err
	}
	type cand struct {
		f    *sysFolder
		name string
		typ  uint32
		cl   sysClass
	}
	var cands []cand
	for _, f := range folders {
		if v := r.checker.CheckRead(f.folder); !v.Allowed {
			r.run.addNote(RuleNote{RuleID: RulePart, Path: f.folder, Reason: ReasonProtected, Detail: string(v.Reason)})
			continue
		}
		for _, en := range f.listed {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			cl := classifySystemName(r.sc.Catalogue, ix, ar.list, byID, f.folder, en.Name)
			switch cl.kind {
			case sysShared:
				ar.book.hold("the id belongs to more than one installed app", "")
			case sysApp, sysLeftover:
				cands = append(cands, cand{f, en.Name, en.Type, cl})
			}
		}
	}
	// With a list of installed apps that is not complete, nothing under
	// /Library is offered, installed apps' files included: "exactly one
	// installed app carries this id" cannot be known when an app may be
	// missing from the list. The files still count toward the app needing root.
	incomplete := len(ix.Incomplete()) > 0
	if incomplete {
		for _, f := range folders {
			if len(f.listed) > 0 {
				r.run.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonIndexIncomplete,
					Detail: "the list of installed apps is not complete, so no file under /Library is offered"})
				break
			}
		}
	}
	for _, c := range cands {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		leftover := c.cl.kind == sysLeftover
		tie := catalogue.TieAppID
		if leftover {
			tie = catalogue.TieGoneID
		}
		e, ok := ar.byTie[string(tie)+"|"+c.f.folder]
		if !ok {
			continue // the catalogue has no entry for this tie and folder
		}
		path := filepath.Join(c.f.folder, c.name)
		key := strings.ToLower(path)
		if _, dup := r.seen[key]; dup {
			continue // one name, one item, whichever entry's pattern it also fits
		}
		var a apps.App
		var appComps []string
		if !leftover {
			a = ar.list[c.cl.pos]
			// Whether macOS keeps the app is decided by the handle verdict of
			// its bundle (scanBundles), not by the index's path verdict.
			if strings.EqualFold(a.BundleID, apps.PreenID) {
				ar.book.hold("the app is Preen", "")
				continue
			}
			var ok bool
			if appComps, ok = r.logicalOf(a.Path); !ok || len(appComps) < 2 || len(appComps) > 3 || appComps[0] != "Applications" {
				ar.book.hold("the app is not in /Applications", "")
				continue
			}
		}
		id, st, ok := vetSystemEntry(c.f.dir, c.f.folder, c.name, c.typ, leftover, r.sc.now(), &ar.book)
		if !ok {
			continue
		}
		if !leftover {
			ar.partsOf[c.cl.pos]++
		}
		if incomplete {
			continue
		}
		if v := r.checker.CheckRead(path); !v.Allowed {
			r.run.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: ReasonProtected, Detail: string(v.Reason)})
			continue
		}
		if id.Dev != c.f.dev {
			r.run.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: ReasonOtherDevice})
			continue
		}
		blocked, by, skip := r.ownerFacts(e, &st, key)
		if skip {
			continue
		}
		use, err := c.f.dir.Measure(r.ctx, c.name, nil)
		if err != nil {
			if cerr := r.ctx.Err(); cerr != nil {
				return cerr
			}
			r.run.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: ReasonUnreadable})
			continue
		}
		it := Item{
			ID: newID(), Session: r.sess.id, Path: path,
			RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
			Risk: e.Risk, Remove: e.Remove,
			SizeOnDisk: use.OnDisk, NominalSize: use.Nominal, Partial: use.Partial,
			Owners: []string{c.cl.id}, Identity: id, LastUsed: use.Newest,
			Part: PartSystem, Blocked: blocked, BlockedBy: by,
		}
		if mt := mtimeOf(st); it.LastUsed.IsZero() || mt.After(it.LastUsed) {
			it.LastUsed = mt
		}
		if it.Blocked == "" {
			if v := r.checker.CheckAct(path); !v.Allowed {
				it.Blocked, it.BlockedBy = BlockedNotAllowed, string(v.Reason)
			}
		}
		pos := -1
		if leftover {
			it.App, it.AppName = c.cl.id, c.cl.id
		} else {
			pos = c.cl.pos
			it.AppKey, it.App, it.AppName, it.Match = appKey(r.sess.id, pos), a.BundleID, appName(a), apps.MatchID
			it.AppPath, it.AppIdentity = "/"+strings.Join(appComps, "/"), a.Identity
		}
		r.seen[key] = e.ID
		ar.parts = append(ar.parts, partCand{it: it, pos: pos, key: key})
	}
	return nil
}

// emitParts offers the files that were kept. A file of an installed app is
// listed blocked, with the words of its bundle, when its bundle is not
// offered: the window must not show a file that can be selected for an app that
// cannot be uninstalled. A file of an app whose bundle gets no item is held.
func (r *rootRun) emitParts(ar *applicationsRun) error {
	for _, c := range ar.parts {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		it := c.it
		if c.pos >= 0 {
			v, ok := ar.verdicts[c.pos]
			switch {
			case !ok:
				ar.book.hold("its app is not offered", "")
				continue
			case v.skip != "":
				ar.book.hold("its app is not offered: "+v.skip, "")
				continue
			case v.blocked != "" && it.Blocked == "":
				it.Blocked, it.BlockedBy = v.blocked, "its app cannot be uninstalled: "+v.blockedBy
			}
		}
		r.run.offerItem(it)
	}
	return nil
}

// jobsOf finds the jobs of the two system folders that belong
// to exactly this app: its program, its registration or its
// exact id. stops are the labels of the jobs that can be ended, sorted. system
// is set when any job of the system domain is tied to the app, locked or not:
// the app then needs root. locked says why a tied job of the system domain
// cannot be ended, empty when all can.
func jobsOf(rows []startup.Row, a apps.App) (stops []string, system bool, locked string) {
	seen := map[string]bool{}
	for _, row := range rows {
		switch row.Match {
		case startup.MatchProgram, startup.MatchRegistered, startup.MatchID:
		default:
			continue
		}
		if len(row.Apps) > 0 || row.Label == "" || row.State == startup.StateUnreadable {
			continue
		}
		if !strings.EqualFold(row.App, a.BundleID) || a.BundleID == "" {
			continue
		}
		if row.AppPath != "" && !strings.EqualFold(row.AppPath, a.Path) {
			continue
		}
		why := ""
		switch {
		case row.WhyNot != "":
			why = row.WhyNot
		case len(row.Locks) > 0:
			why = row.Locks[0]
		case !safeLabel(row.Label):
			why = "its label cannot be named safely"
		}
		if row.Domain == "system" {
			system = true
			if why != "" && locked == "" {
				locked = why
			}
		}
		if why != "" || seen[row.Label] {
			continue
		}
		seen[row.Label] = true
		stops = append(stops, row.Label)
	}
	sort.Strings(stops)
	return stops, system, locked
}

// stopsOf reads the rows of the two system folders once.
func (r *rootRun) stopsOf(subject apps.Subject) []startup.Row {
	read := r.sc.SystemRows
	if read == nil {
		read = startup.SystemRows
	}
	l, err := read(r.ctx, startup.Person{UID: subject.UID, Home: subject.Home})
	if err != nil {
		if r.ctx.Err() == nil {
			r.run.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonUnreadable,
				Detail: "the jobs of the apps in the system folders could not be read, so no job is named to be stopped"})
		}
		return nil
	}
	return l.Rows
}

// safeLabel says whether a job label may be named in a request to stop it:
// letters, digits, dot, hyphen and underscore, at most 255 bytes.
func safeLabel(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// engineExe is the resolved executable of the engine that runs the scan.
func (r *rootRun) engineExe() string {
	f := r.sc.EngineExe
	if f == nil {
		f = func() (string, error) {
			x, err := os.Executable()
			if err != nil {
				return "", err
			}
			return filepath.EvalSymlinks(x)
		}
	}
	if x, err := f(); err == nil {
		return x
	}
	return ""
}

// scanBundles judges each bundle of the index, in order, and offers the ones
// that need root. The verdict of each is kept for the files that follow it.
func (r *rootRun) scanBundles(ar *applicationsRun, subject apps.Subject) error {
	be, ok := ar.byTie[string(catalogue.TieAppBundle)+"|/Applications"]
	if !ok {
		return nil
	}
	var rows []startup.Row
	rowsRead := false
	exe := r.engineExe()
	var signer BundleSigner = r.sc.Signer
	handles := map[string]*fsx.Dir{}
	defer func() {
		for _, d := range handles {
			if d != nil {
				d.Close()
			}
		}
	}()
	for pos, a := range ar.list {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		comps, ok := r.bundleComps(a, be)
		if !ok {
			continue
		}
		path := "/" + strings.Join(comps, "/")
		name := comps[len(comps)-1]
		key := strings.ToLower(path)
		if _, dup := r.seen[key]; dup {
			continue
		}

		// Does macOS keep it? Decided from the open handles of the chain, not
		// by a path name. A chain that cannot be read is not
		// "kept": it is listed as unreadable, and never offered either.
		var rel, linkRel []string
		if tc, ok := r.logicalOf(a.Path); ok {
			rel = tc
		}
		if a.FromLink {
			linkRel = comps
		}
		var j apps.Judgement
		var jerr error
		if rel == nil {
			jerr = errors.New("outside the system root")
		} else {
			j, jerr = apps.JudgeBundleAt(r.root, rel, linkRel)
		}
		if jerr != nil || j.Kept {
			blocked, by := BlockedMacOS, apps.MacOSText
			if jerr != nil {
				blocked, by = BlockedUnreadable, "Preen could not read the folders of this app, so it leaves it alone."
			}
			if err := r.offerKept(be, a, pos, comps, path, key, blocked, by); err != nil {
				return err
			}
			ar.verdicts[pos] = verdict{blocked: blocked, blockedBy: by}
			continue
		}
		if j.Dev != 0 && (j.Dev != a.Identity.Dev || j.Ino != a.Identity.Ino) {
			ar.refused("the bundle changed since the index", name)
			ar.verdicts[pos] = verdict{skip: "it changed since the list was made"}
			continue
		}
		skip := ""
		switch {
		case a.FromLink:
			r.run.addNote(RuleNote{RuleID: be.ID, Path: path, Reason: ReasonLink})
			skip = "it is a link"
		case a.BundleID == "":
			ar.refused("no id", name)
			skip = "it has no id"
		case apps.IsAppleID(a.BundleID):
			ar.refused("apple", name)
			skip = "it is Apple's"
		case strings.EqualFold(a.BundleID, apps.PreenID):
			ar.refused("Preen's own app", name)
			skip = "it is Preen"
		case apps.HoldsEngine(a.Path, exe):
			ar.refused("holds the running program", name)
			skip = "it holds the running program"
		case a.Dev != a.RootDev:
			ar.refused("other device", name)
			skip = "it is on another volume"
		}
		if skip != "" {
			ar.verdicts[pos] = verdict{skip: skip}
			continue
		}

		// Does it need root? Jobs are read once, when the first bundle
		// gets this far. Every job of the system domain tied to the app counts,
		// whether it can be stopped or not.
		if !rowsRead {
			rows, rowsRead = r.stopsOf(subject), true
		}
		stops, system, locked := jobsOf(rows, a)
		if !(!a.OwnedByUser || !a.ParentWritable || a.HasDaemon || ar.partsOf[pos] > 0 || system) {
			ar.verdicts[pos] = verdict{skip: "the person's own engine removes it"}
			continue // the person's own engine removes it
		}

		parentPath := "/" + strings.Join(comps[:len(comps)-1], "/")
		dir, ok := handles[parentPath]
		if !ok {
			d, err := fsx.OpenRoot(filepath.Join(append([]string{r.root}, comps[:len(comps)-1]...)...))
			if err != nil {
				r.run.addNote(RuleNote{RuleID: be.ID, Path: path, Reason: openReason(err)})
				d = nil
			}
			handles[parentPath], dir = d, d
		}
		if dir == nil {
			ar.verdicts[pos] = verdict{skip: "its folder cannot be opened"}
			continue
		}
		if v := r.checker.CheckRead(path); !v.Allowed {
			r.run.addNote(RuleNote{RuleID: be.ID, Path: path, Reason: ReasonProtected, Detail: string(v.Reason)})
			ar.verdicts[pos] = verdict{skip: "the root checker refuses it"}
			continue
		}
		id, st, err := dir.Lstat(name)
		if err != nil || id.Type != unix.S_IFDIR || id.Dev != a.Identity.Dev || id.Ino != a.Identity.Ino {
			ar.refused("the bundle changed since the index", name)
			ar.verdicts[pos] = verdict{skip: "it changed since the list was made"}
			continue
		}
		blocked, by, skipOwner := r.ownerFacts(be, &st, key)
		if skipOwner {
			ar.verdicts[pos] = verdict{skip: "it belongs to another person"}
			continue
		}
		use, err := dir.Measure(r.ctx, name, nil)
		if err != nil {
			if cerr := r.ctx.Err(); cerr != nil {
				return cerr
			}
			r.run.addNote(RuleNote{RuleID: be.ID, Path: path, Reason: ReasonUnreadable})
			ar.verdicts[pos] = verdict{skip: "it cannot be measured"}
			continue
		}
		it := r.bundleItem(be, a, pos, path, id)
		it.SizeOnDisk, it.NominalSize, it.Partial = use.OnDisk, use.Nominal, use.Partial
		it.Stops = stops
		it.Blocked, it.BlockedBy = blocked, by
		if it.Blocked == "" && a.SystemExtension {
			it.Blocked, it.BlockedBy = BlockedSystemExtension, "the app holds a system extension"
		}
		if it.Blocked == "" && locked != "" {
			it.Blocked, it.BlockedBy = BlockedStartupLocked, "a startup item of it cannot be stopped: "+plainText(locked)
		}
		if it.Blocked == "" {
			if v := r.checker.CheckAct(path); !v.Allowed {
				it.Blocked, it.BlockedBy = BlockedNotAllowed, string(v.Reason)
			}
		}
		if signer == nil {
			signer = codesig.New()
		}
		it.Signature, it.SignedBy = signatureOf(signer, a.Path)
		r.seen[key] = be.ID
		ar.verdicts[pos] = verdict{blocked: it.Blocked, blockedBy: it.BlockedBy}
		r.run.offerItem(it)
	}
	return nil
}

// bundleItem makes the item of a bundle with what every bundle item has.
func (r *rootRun) bundleItem(e catalogue.Entry, a apps.App, pos int, path string, id fsx.Identity) Item {
	return Item{
		ID: newID(), Session: r.sess.id, Path: path,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
		Risk: e.Risk, Remove: e.Remove,
		Owners: []string{a.BundleID}, Identity: id, LastUsed: a.LastOpened,
		AppKey: appKey(r.sess.id, pos), App: a.BundleID, AppName: appName(a),
		AppPath: path, AppIdentity: a.Identity,
		Part: catalogue.PartBundle, Match: MatchBundle,
		Signature: string(codesig.Unknown),
	}
}

// offerKept lists a bundle that is never offered and has a reason of its own:
// macOS keeps it, or its folders could not be read. A link (Safari) is listed
// by the link's own name, and no size is read from it.
func (r *rootRun) offerKept(e catalogue.Entry, a apps.App, pos int, comps []string, path, key, blocked, by string) error {
	dir, err := fsx.OpenRoot(filepath.Join(append([]string{r.root}, comps[:len(comps)-1]...)...))
	if err != nil {
		r.run.addNote(RuleNote{RuleID: e.ID, Path: path, Reason: openReason(err)})
		return nil
	}
	defer dir.Close()
	id, st, err := dir.Lstat(comps[len(comps)-1])
	if err != nil {
		return nil // gone since the index
	}
	if _, _, skip := r.ownerFacts(e, &st, key); skip {
		return nil
	}
	it := r.bundleItem(e, a, pos, path, id)
	it.Blocked, it.BlockedBy = blocked, by
	r.seen[key] = e.ID
	r.run.offerItem(it)
	return nil
}

// signatureOf reads how a bundle is signed. Any error, a busy reader, a spent
// budget or a timeout gives "unknown", never a failed scan. Only the kind and
// the developer's name are kept: the team id is never read.
func signatureOf(s BundleSigner, path string) (kind, by string) {
	f, err := s.Bundle(path)
	if err != nil || f.Kind == "" {
		return string(codesig.Unknown), ""
	}
	return string(f.Kind), ShownText(f.SignedBy, maxPluginName)
}
