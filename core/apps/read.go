package apps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// builder holds the state of one Build.
type builder struct {
	ctx        context.Context
	roots      []Root
	home       string // the resolved home folder
	apps       []App
	states     []RootState
	incomplete []string
	links      []Link
	// subject is the person the index is read for when the engine runs as
	// root. With none, ownership and write access are the process's own.
	subject *Subject
	// started is the walk readApp began last, until its app is in apps; walks are all of them, in the
	// order of the apps.
	started *bundleWalk
	walks   []*bundleWalk
	slots   chan struct{}
}

// maxWalks is how many bundles are walked at one time. A bundle can hold a hundred thousand folders, and
// one after another they took half a minute on a busy Mac.
const maxWalks = 4

// bundleWalk is the walk of one bundle, beside the others. It shares nothing with them: it has a copy of
// the app and a list of reasons of its own, and finish puts both back in the order of the apps.
type bundleWalk struct {
	app    App
	own    builder
	at     int // the place of the app in apps
	before int // how many reasons there were when it began
	done   chan struct{}
}

// begin walks the bundle bd of app and closes bd at the end. No more than maxWalks folders are open for it.
func (b *builder) begin(app App, bd *fsx.Dir) {
	if b.slots == nil {
		b.slots = make(chan struct{}, maxWalks)
	}
	w := &bundleWalk{app: app, own: builder{ctx: b.ctx}, before: len(b.incomplete), done: make(chan struct{})}
	b.started = w
	slots := b.slots
	slots <- struct{}{}
	go func() {
		defer func() {
			bd.Close()
			<-slots
			close(w.done)
		}()
		w.own.walkBundle(&w.app, bd)
	}()
}

// add puts an app into the list, with the walk that began for it.
func (b *builder) add(app App) {
	b.apps = append(b.apps, app)
	if w := b.started; w != nil {
		w.at = len(b.apps) - 1
		b.walks, b.started = append(b.walks, w), nil
	}
}

// finish waits for every walk and puts what it found where a walk in turn would have put it.
func (b *builder) finish() {
	var all []string
	from := 0
	for _, w := range b.walks {
		<-w.done
		a := &b.apps[w.at]
		a.NestedIDs, a.Walked, a.Deepest, a.Notes = w.app.NestedIDs, w.app.Walked, w.app.Deepest, w.app.Notes
		all = append(append(all, b.incomplete[from:w.before]...), w.own.incomplete...)
		from = w.before
	}
	b.incomplete, b.walks = append(all, b.incomplete[from:]...), nil
}

func (b *builder) fail(reason string) { b.incomplete = append(b.incomplete, reason) }

func notThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTDIR)
}

func hasSuffixFold(n, suffix string) bool {
	return len(n) > len(suffix) && strings.EqualFold(n[len(n)-len(suffix):], suffix)
}

func isAppName(n string) bool { return hasSuffixFold(n, ".app") }

// bundleSuffixes are the folder names that may be bundles with an id.
var bundleSuffixes = []string{".app", ".appex", ".xpc", ".framework", ".bundle", ".plugin",
	".qlgenerator", ".mdimporter", ".systemextension", ".prefpane", ".saver", ".kext", ".dext", ".component"}

func isBundleName(n string) bool {
	for _, s := range bundleSuffixes {
		if hasSuffixFold(n, s) {
			return true
		}
	}
	return false
}

// rootWalk is the state of the reading of one root.
type rootWalk struct {
	r       Root
	dev     uint64
	folders int
	capped  bool
}

// readRoot opens one root without following a link and reads it.
func (b *builder) readRoot(r Root) error {
	st := RootState{Root: r}
	dir, err := fsx.OpenRoot(r.Path)
	switch {
	case err == nil:
	case errors.Is(err, fsx.ErrLink):
		st.State, st.Detail = StateLink, "is a link and is not followed"
		b.fail(r.Name + " is a link and is not followed")
	case errors.Is(err, fs.ErrNotExist):
		st.State, st.Detail = StateMissing, "does not exist"
		if !r.Home && r.Required {
			b.fail(r.Name + " is missing")
		}
	default:
		st.State, st.Detail = StateUnreadable, err.Error()
		b.fail(r.Name + " cannot be read")
	}
	if err != nil {
		b.states = append(b.states, st)
		return nil
	}
	defer dir.Close()
	id, err := dir.Identity()
	if err != nil {
		st.State, st.Detail = StateUnreadable, err.Error()
		b.fail(r.Name + " cannot be read")
		b.states = append(b.states, st)
		return nil
	}
	st.State = StateRead
	b.states = append(b.states, st)
	return b.scan(&rootWalk{r: r, dev: id.Dev}, dir, "", 1, false)
}

// scan reads one folder of a root. depth is the depth of its entries below
// the root, rel the folder's place below it, hidden whether a folder on the
// way has a name that starts with a dot.
func (b *builder) scan(w *rootWalk, dir *fsx.Dir, rel string, depth int, hidden bool) error {
	r := w.r
	names, err := dir.Names()
	if err != nil {
		b.fail(displayRel(r, rel) + " cannot be listed")
		return nil
	}
	for _, n := range names {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if w.capped {
			return nil
		}
		relName := n
		if rel != "" {
			relName = rel + "/" + n
		}
		id, st, err := dir.Lstat(n)
		if err != nil {
			if !notThere(err) {
				b.fail(displayRel(r, relName) + " cannot be read")
			}
			continue
		}
		switch id.Type {
		case unix.S_IFLNK:
			b.link(w, relName, n, depth)
			continue
		case unix.S_IFREG:
			if isAppName(n) {
				// A Finder alias is a regular file; what it points to is unknown.
				b.links = append(b.links, Link{Path: filepath.Join(r.Path, relName), Kind: KindAlias})
				b.fail(displayRel(r, relName) + " is a file named .app (a Finder alias?) and is not read")
			}
			continue
		case unix.S_IFDIR:
		default:
			continue
		}
		if depth > maxRootDepth {
			b.fail(fmt.Sprintf("%s is deeper than %d levels and is not read", displayRel(r, relName), maxRootDepth))
			continue
		}
		hid := hidden || strings.HasPrefix(n, ".")
		if isAppName(n) {
			app, _ := b.readApp(appSource{
				r: r, parent: dir, relName: relName, entry: n, name: n,
				id: id, uid: st.Uid, rootDev: w.dev,
				path: filepath.Join(r.Path, relName), depth: depth,
			})
			app.Offerable = depth <= offerDepth && !hid && !r.System
			b.add(app)
			if err := b.ctx.Err(); err != nil {
				return err
			}
			continue
		}
		if depth == 1 && b.isOtherRoot(r, filepath.Join(r.Path, n)) {
			// A folder that is a root itself is read as that root.
			continue
		}
		if w.folders++; w.folders > maxRootFolders {
			b.fail(fmt.Sprintf("%s holds more than %d folders and is not read to the end", r.Name, maxRootFolders))
			w.capped = true
			return nil
		}
		sub, err := dir.OpenDir(n)
		if err != nil {
			if !notThere(err) {
				b.fail(displayRel(r, relName) + " cannot be read")
			}
			continue
		}
		err = b.scan(w, sub, relName, depth+1, hid)
		sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) isOtherRoot(r Root, path string) bool {
	for _, o := range b.roots {
		if o.Path != r.Path && strings.EqualFold(o.Path, path) {
			return true
		}
	}
	return false
}

func displayRel(r Root, rel string) string {
	if rel == "" {
		return r.Name
	}
	return r.Name + "/" + rel
}

// link handles a link met in a root, at any depth of the root walk. It is
// never followed and never offered. One named .app has its target read, once
// (linkedApp). Any other link that leads to a folder, or whose kind cannot be
// told, makes the index incomplete: it may be a folder of apps, and the walk
// reads real folders down to the same depth. A link to a file, or one that
// dangles, is only recorded.
func (b *builder) link(w *rootWalk, relName, name string, depth int) {
	r := w.r
	path := filepath.Join(r.Path, relName)
	target, err := os.Readlink(path)
	b.links = append(b.links, Link{Path: path, Target: target, Kind: KindLink})
	if err != nil {
		b.fail(displayRel(r, relName) + " is a link whose target cannot be read")
		return
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	target = filepath.Clean(target)
	if isAppName(name) {
		b.linkedApp(w, relName, name, target, depth)
		return
	}
	why := displayRel(r, relName) + " is a link that may lead to a folder of apps and is not followed"
	if !confined(target) {
		b.fail(why)
		return
	}
	// Only the kind of the target is asked, nothing is opened through it.
	fi, err := os.Stat(path)
	switch {
	case err == nil && !fi.IsDir():
	case err != nil && errors.Is(err, fs.ErrNotExist):
	default:
		b.fail(why)
	}
}

// forbidden says whether a link may not lead to path: the home, a root, or a
// folder above either, which would make the whole disk an app.
func (b *builder) forbidden(path string) bool {
	lp := strings.ToLower(path)
	for _, f := range append([]string{b.home}, b.rootPaths()...) {
		lf := strings.ToLower(f)
		if lp == lf || strings.HasPrefix(lf, lp+"/") || lp == "/" {
			return true
		}
	}
	return false
}

func (b *builder) rootPaths() []string {
	out := make([]string, 0, len(b.roots))
	for _, r := range b.roots {
		out = append(out, r.Path)
	}
	return out
}

// linkedApp reads the app a link named .app points to, one level. The target
// must itself be named .app, must not be the home, a root or a folder above
// one, and must hold an Info.plist in one of the bundle layouts; else the
// index is incomplete and nothing is read. The folder that holds the target is
// resolved, as the home folder is (a system folder may be reached through a
// link: the cryptex that holds Safari is), and the bundle itself must be a real
// folder, opened through that folder's handle with no link allowed. A target
// that cannot be read makes the index incomplete.
func (b *builder) linkedApp(w *rootWalk, relName, name, target string, depth int) {
	r := w.r
	at := displayRel(r, relName)
	why := at + " is a link and its target cannot be read"
	base := filepath.Base(target)
	if !isAppName(base) {
		b.fail(at + " is a link to something that is not named .app and is not read")
		return
	}
	holder, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		b.fail(why)
		return
	}
	target = filepath.Join(holder, base)
	if !confined(target) {
		b.fail(at + " is a link that leads outside the folders that may be read")
		return
	}
	if b.forbidden(target) {
		b.fail(at + " is a link to the home folder, an app folder or a folder above one and is not read")
		return
	}
	parent, err := fsx.OpenRoot(holder)
	if err != nil {
		b.fail(why)
		return
	}
	defer parent.Close()
	id, st, err := parent.Lstat(base)
	if err != nil || id.Type != unix.S_IFDIR {
		b.fail(why)
		return
	}
	app, ok := b.readApp(appSource{
		r: r, parent: parent, relName: relName, entry: base, name: name,
		id: id, uid: st.Uid, rootDev: w.dev, path: target, depth: depth, needPlist: true,
	})
	if !ok {
		return
	}
	app.FromLink, app.LinkPath, app.Offerable = true, filepath.Join(r.Path, relName), false
	b.add(app)
}

// openChild opens the folder called name inside d. A name that is missing or
// is not a folder gives nil and no error; a link gives fsx.ErrLink.
func openChild(d *fsx.Dir, name string) (*fsx.Dir, error) {
	id, _, err := d.Lstat(name)
	if err != nil {
		if notThere(err) {
			return nil, nil
		}
		return nil, err
	}
	switch id.Type {
	case unix.S_IFLNK:
		return nil, fsx.ErrLink
	case unix.S_IFDIR:
	default:
		return nil, nil
	}
	sub, err := d.OpenDir(name)
	if err != nil {
		if notThere(err) {
			return nil, nil
		}
		return nil, err
	}
	return sub, nil
}

// openPath opens the folder at names inside d, one component at a time. It
// gives nil when a component is missing, and an error for a link or a failure.
func openPath(d *fsx.Dir, names ...string) (*fsx.Dir, error) {
	cur := d
	for _, n := range names {
		next, err := openChild(cur, n)
		if cur != d {
			cur.Close()
		}
		if err != nil || next == nil {
			return nil, err
		}
		cur = next
	}
	if cur == d {
		return nil, nil
	}
	return cur, nil
}

// appSource says where a bundle was found.
type appSource struct {
	r       Root
	parent  *fsx.Dir
	relName string // the place below the root, as shown
	entry   string // the name inside parent
	name    string // the name the app is called by (the link's, for a link)
	id      fsx.Identity
	uid     uint32
	rootDev uint64
	path    string
	depth   int
	// needPlist asks for a bundle that holds a plist in some layout: without
	// one it is not read and ok is false.
	needPlist bool
}

// readApp reads one bundle through the handle of its parent folder.
func (b *builder) readApp(s appSource) (app App, ok bool) {
	app = App{
		Path:     s.path,
		Root:     s.r.Path,
		RootName: s.r.Name,
		Rel:      s.relName,
		Depth:    s.depth,
		Name:     s.name[:len(s.name)-len(".app")],
		OwnerUID: s.uid,
		Identity: s.id,
		Dev:      s.id.Dev,
		RootDev:  s.rootDev,
		System:   s.r.System,
	}
	app.OwnedByUser = s.uid == b.uid()
	linkPath := ""
	if s.path != filepath.Join(s.r.Path, s.relName) {
		linkPath = filepath.Join(s.r.Path, s.relName)
	}
	app.MacOS = s.r.System || protectedByMacOS(s.path, linkPath)
	app.ParentWritable = b.writable(filepath.Dir(s.path))
	bd, err := s.parent.OpenDir(s.entry)
	if err != nil {
		b.idProblem(&app, "the bundle folder cannot be read: "+err.Error())
		return app, !s.needPlist
	}
	walked := false
	defer func() {
		if !walked {
			bd.Close()
		}
	}()

	got, err := ReadInfo(bd)
	switch {
	case err == nil:
	case errors.Is(err, ErrNoPlist):
		if w, ok := b.wrapperInfo(&app, bd); ok {
			got = w
			app.Wrapper = true
		} else if s.needPlist {
			b.fail(app.Path + ": a linked bundle (link " + s.relName + ") holds no Info.plist and is not read")
			return app, false
		}
	default:
		b.idProblem(&app, err.Error())
	}
	app.BundleID, app.BundleName, app.DisplayName = got.ID, got.Name, got.Display

	if contents, err := openChild(bd, "Contents"); err == nil && contents != nil {
		if _, _, err := contents.Lstat("_MASReceipt"); err == nil {
			app.AppStore = true
		}
		b.readFlags(&app, contents)
		contents.Close()
	}
	if app.Wrapper {
		app.AppStore = true
	}
	walked = true
	b.begin(app, bd)
	return app, true
}

// idProblem records a plist that exists and cannot be used: the app is listed
// without an id and the index is incomplete.
func (b *builder) idProblem(app *App, why string) {
	app.IDError = why
	b.fail(app.Path + ": " + why)
}

// wrapperInfo reads the Info.plist of an iPhone or iPad app, from
// Wrapper/<name>.app. The inner bundle with the outer's name comes first.
func (b *builder) wrapperInfo(app *App, bd *fsx.Dir) (Info, bool) {
	w, err := openChild(bd, "Wrapper")
	if err != nil {
		b.idProblem(app, "Wrapper: "+err.Error())
		return Info{}, false
	}
	if w == nil {
		return Info{}, false
	}
	defer w.Close()
	names, err := w.Names()
	if err != nil {
		b.idProblem(app, "Wrapper cannot be listed: "+err.Error())
		return Info{}, false
	}
	var cand []string
	for _, n := range names {
		if isAppName(n) {
			cand = append(cand, n)
		}
	}
	own := app.Name + ".app"
	sort.SliceStable(cand, func(i, j int) bool {
		return strings.EqualFold(cand[i], own) && !strings.EqualFold(cand[j], own)
	})
	for _, n := range cand {
		in, err := openChild(w, n)
		if err != nil {
			b.idProblem(app, "Wrapper/"+n+": "+err.Error())
			continue
		}
		if in == nil {
			continue
		}
		got, err := ReadInfo(in)
		in.Close()
		switch {
		case err == nil && got.ID != "":
			return got, true
		case err != nil && !errors.Is(err, ErrNoPlist):
			b.idProblem(app, "Wrapper/"+n+": "+err.Error())
		}
	}
	return Info{}, false
}

// readFlags reads the system extension folder and the launch daemon folders.
// A link or a read error in one of them makes the index incomplete, because
// the flag would otherwise be wrong without a word.
func (b *builder) readFlags(app *App, contents *fsx.Dir) {
	has := func(path ...string) bool {
		d, err := openPath(contents, path...)
		if err != nil {
			b.fail(app.Path + ": Contents/" + strings.Join(path, "/") + " cannot be read: " + err.Error())
			return false
		}
		if d == nil {
			return false
		}
		names, err := d.Names()
		d.Close()
		if err != nil {
			b.fail(app.Path + ": Contents/" + strings.Join(path, "/") + " cannot be listed")
		}
		return len(names) > 0
	}
	app.SystemExtension = has("Library", "SystemExtensions")
	app.HasDaemon = has("Library", "LaunchDaemons") || has("Library", "LaunchServices")
}

// walkBundle walks the whole bundle by handles, without following a link, for
// the ids of the bundles inside it. A bound reached, a folder that cannot be
// read and a plist that cannot be used make the index incomplete.
func (b *builder) walkBundle(app *App, bd *fsx.Dir) {
	w := &nestedWalk{b: b, app: app, seen: map[string]bool{strings.ToLower(app.BundleID): true}}
	w.walk(bd, "", 0)
	w.carried(bd)
	app.Walked, app.Deepest = w.folders, w.deepest
	if w.deep > 0 {
		// One reason for the app, not one for each folder.
		w.fail("", fmt.Sprintf("%d folders are deeper than %d levels and are not read (first: %s)", w.deep, maxBundleDepth, w.deepFirst))
		app.Notes = append(app.Notes, "the walk for nested bundles stopped at its depth limit")
	}
}

type nestedWalk struct {
	b    *builder
	app  *App
	seen map[string]bool
	// folders counts the folders looked at, the unit of the entry bound.
	folders int
	deepest int
	stop    bool
	// deep counts the folders left unread for being too deep.
	deep      int
	deepFirst string
}

func (w *nestedWalk) fail(rel, why string) {
	at := w.app.Path
	if rel != "" {
		at += "/" + rel
	}
	w.b.fail(at + ": " + why)
}

// listDirs lists the real folders in d, sorted: no file and no link. The
// listing gives each entry's type, so a file costs nothing beyond the listing,
// and it goes through the handle, so the depth of the folder does not matter.
func listDirs(d *fsx.Dir) ([]string, error) {
	es, err := d.List()
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, e := range es {
		if e.Type == unix.S_IFDIR {
			dirs = append(dirs, e.Name)
		}
	}
	return dirs, nil
}

func (w *nestedWalk) walk(d *fsx.Dir, rel string, depth int) {
	dirs, err := listDirs(d)
	if err != nil {
		w.fail(rel, "cannot be listed: "+err.Error())
		return
	}
	for _, n := range dirs {
		if w.stop {
			return
		}
		if w.b.ctx.Err() != nil {
			// Build returns the context's error.
			w.stop = true
			return
		}
		relN := n
		if rel != "" {
			relN = rel + "/" + n
		}
		if w.folders++; w.folders > maxBundleEntries {
			w.fail("", fmt.Sprintf("more than %d folders inside the bundle: the rest is not read", maxBundleEntries))
			w.app.Notes = append(w.app.Notes, "the walk for nested bundles stopped at its limit")
			w.stop = true
			return
		}
		if depth+1 > maxBundleDepth {
			if w.deep++; w.deep == 1 {
				w.deepFirst = relN
			}
			continue
		}
		if depth+1 > w.deepest {
			w.deepest = depth + 1
		}
		sub, err := d.OpenDir(n)
		if err != nil {
			if !notThere(err) {
				w.fail(relN, "cannot be opened")
			}
			continue
		}
		if isBundleName(n) {
			switch got, err := ReadInfo(sub); {
			case err == nil:
				if got.ID != "" && !w.seen[strings.ToLower(got.ID)] {
					w.seen[strings.ToLower(got.ID)] = true
					w.app.NestedIDs = append(w.app.NestedIDs, got.ID)
				}
			case !errors.Is(err, ErrNoPlist):
				w.fail(relN, "Info.plist cannot be used: "+err.Error())
			}
		}
		w.walk(sub, relN, depth+1)
		sub.Close()
	}
}

// maxCarriedID is the longest id taken from a helper or daemon entry.
const maxCarriedID = 255

// idShaped says whether s has the shape of an id: 1 to 255 ASCII letters,
// digits, dots, hyphens and underscores.
func idShaped(s string) bool {
	if s == "" || len(s) > maxCarriedID {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// take adds an id the bundle carries, if it has the shape of an id and is not
// the app's own id or one already found.
func (w *nestedWalk) take(id string) {
	id = strings.TrimSpace(id)
	if !idShaped(id) || w.seen[strings.ToLower(id)] {
		return
	}
	w.seen[strings.ToLower(id)] = true
	w.app.NestedIDs = append(w.app.NestedIDs, id)
}

// carried adds the ids of the privileged helpers and launchd jobs the app
// carries: the keys of SMPrivilegedExecutables in its Info.plist, the Label and
// the file name of each property list in Contents/Library/LaunchDaemons and
// LaunchAgents, and the name of each entry in Contents/Library/LaunchServices.
// Everything is read through handles, no link is followed, and a plist or a
// folder that cannot be used makes the index incomplete.
func (w *nestedWalk) carried(bd *fsx.Dir) {
	w.privileged(bd)
	for _, folder := range []string{"LaunchDaemons", "LaunchAgents"} {
		w.jobs(bd, folder)
	}
	w.tools(bd)
}

// privileged reads SMPrivilegedExecutables from the app's Info.plist, in the
// same places as ReadInfo for an app and in Wrapper/<name>.app for an iPhone or
// iPad app.
func (w *nestedWalk) privileged(bd *fsx.Dir) {
	cands := [][]string{{"Contents", "Info.plist"}, {"Info.plist"}}
	if w.app.Wrapper {
		if wd, err := openChild(bd, "Wrapper"); err == nil && wd != nil {
			names, err := wd.Names()
			wd.Close()
			if err != nil {
				w.fail("Wrapper", "cannot be listed: "+err.Error())
			}
			sort.Strings(names)
			for _, n := range names {
				if isAppName(n) {
					cands = append(cands, []string{"Wrapper", n, "Info.plist"})
				}
			}
		}
	}
	for _, c := range cands {
		where := strings.Join(c, "/")
		data, found, err := readPlist(bd, c...)
		if err != nil {
			w.fail("", "SMPrivilegedExecutables cannot be read: "+err.Error())
			continue
		}
		if !found {
			continue
		}
		keys, err := parseDictKeys(data, "SMPrivilegedExecutables", where)
		if err != nil {
			w.fail("", "SMPrivilegedExecutables cannot be read: "+err.Error())
			continue
		}
		for _, k := range keys {
			w.take(k)
		}
		return
	}
}

// jobs reads the property lists directly in Contents/Library/<folder>.
func (w *nestedWalk) jobs(bd *fsx.Dir, folder string) {
	where := "Contents/Library/" + folder
	d, err := openPath(bd, "Contents", "Library", folder)
	if err != nil {
		w.fail(where, "cannot be read: "+err.Error())
		return
	}
	if d == nil {
		return
	}
	defer d.Close()
	es, err := d.List()
	if err != nil {
		w.fail(where, "cannot be listed: "+err.Error())
		return
	}
	for _, e := range es {
		if !hasPlistSuffix(e.Name) {
			continue
		}
		w.take(e.Name[:len(e.Name)-len(".plist")])
		data, found, err := readPlist(d, e.Name)
		if err != nil {
			w.fail(where+"/"+e.Name, "cannot be used: "+err.Error())
			continue
		}
		if !found {
			continue
		}
		label, ok, err := parseOptionalString(data, "Label", where+"/"+e.Name)
		if err != nil {
			w.fail(where+"/"+e.Name, "cannot be used: "+err.Error())
			continue
		}
		if ok {
			w.take(label)
		}
	}
}

func hasPlistSuffix(name string) bool {
	return len(name) > len(".plist") && strings.EqualFold(name[len(name)-len(".plist"):], ".plist")
}

// tools takes the name of every entry directly in Contents/Library/
// LaunchServices.
func (w *nestedWalk) tools(bd *fsx.Dir) {
	where := "Contents/Library/LaunchServices"
	d, err := openPath(bd, "Contents", "Library", "LaunchServices")
	if err != nil {
		w.fail(where, "cannot be read: "+err.Error())
		return
	}
	if d == nil {
		return
	}
	defer d.Close()
	es, err := d.List()
	if err != nil {
		w.fail(where, "cannot be listed: "+err.Error())
		return
	}
	for _, e := range es {
		w.take(e.Name)
	}
}
