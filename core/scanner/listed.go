package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/paths"
)

// listKey names one list of one tool.
type listKey struct{ tool, name string }

// listResult is what one run of a list gave. done is closed when it is in.
type listResult struct {
	recs []owner.Record
	err  error
	tool catalogue.Tool
	done chan struct{}
}

// listedExt is what a tool's list said about one item, carried into the
// common item code.
type listedExt struct {
	value    string
	label    string
	lastUsed time.Time // from the record; zero means the normal rule
	useMtime bool      // last used is the item's own modification time
	partial  bool
	// toolRefuses is set when the tool says it will not remove the thing.
	toolRefuses bool
	// sizes, when set, replace the measured sizes.
	sizes *sizePair
	// title, when set, replaces the entry's title.
	title string
	// atLeast, when later than the last-used time found, becomes it.
	atLeast time.Time
	// idle, when set, keeps the item from being preselected unless its last
	// use is longer ago than this.
	idle time.Duration

	// owners, when not nil, replace the owners guessed from the entry and the
	// item's name.
	owners []string
	// quietBefore, when set, holds the item back unless it was measured in full
	// and nothing inside it changed at or after this time. heldBack is set when
	// that happened, and the item was not offered.
	quietBefore time.Time
	heldBack    bool
	// app, when set, carries the fields of an item of the applications module.
	app *appFields
}

type sizePair struct{ onDisk, nominal int64 }

func (x *listedExt) apply(it *Item) {
	it.Label = x.label
	if x.title != "" {
		it.Title = x.title
	}
	if x.sizes != nil {
		it.SizeOnDisk, it.NominalSize = x.sizes.onDisk, x.sizes.nominal
	}
	if x.partial {
		it.Partial = true
	}
	it.ToolRefuses = x.toolRefuses
	if x.owners != nil {
		it.Owners = append([]string(nil), x.owners...)
	}
	if x.app != nil {
		x.app.apply(it)
	}
}

// runLists starts, once, each list that an entry of the scan uses, beside
// the walks. A tool or list that fails is kept as an error: its entries then
// give a note and no items. The results are read in a fixed order, so what
// the session holds does not depend on which list finishes first.
func (r *run) runLists(ctx context.Context, entries []catalogue.Entry) {
	r.lists = map[listKey]*listResult{}
	for _, e := range entries {
		if e.List == nil {
			continue
		}
		k := listKey{e.List.Tool, e.List.Name}
		if _, started := r.lists[k]; started {
			continue
		}
		res := &listResult{done: make(chan struct{})}
		r.lists[k] = res
		t, ok := r.cat.Tool(k.tool)
		if !ok {
			res.err = fmt.Errorf("tool %q is not in the catalogue", k.tool)
			close(res.done)
			continue
		}
		res.tool = t
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			defer close(res.done)
			res.recs, res.err = r.sc.list(ctx, t, k.name)
		}()
	}
}

const maxDetail = 300

func shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	out := ShownText(s, maxDetail)
	if utf8.RuneCountInString(s) > maxDetail {
		out += "..."
	}
	return out
}

// toolNote says why a listed entry gave nothing.
func (r *run) toolNote(e catalogue.Entry, res *listResult) {
	where := ""
	if len(res.tool.Binaries) > 0 {
		where = res.tool.Binaries[0]
	}
	if errors.Is(res.err, owner.ErrNoBinary) {
		r.addNote(RuleNote{RuleID: e.ID, Path: where, Reason: ReasonToolMissing, Detail: shorten(res.err.Error())})
		return
	}
	detail := shorten(res.err.Error())
	if e.NeedsRunning {
		detail += " (the tool's server must be running for its list to work)"
	}
	r.addNote(RuleNote{RuleID: e.ID, Path: where, Reason: ReasonToolFailed, Detail: detail})
}

// scanListed offers the items of an entry whose things come from a list.
func (r *run) scanListed(e catalogue.Entry) error {
	k := listKey{e.List.Tool, e.List.Name}
	res := r.lists[k]
	select {
	case <-res.done:
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
	if res.err != nil {
		r.toolNote(e, res)
		return nil
	}
	var recs []owner.Record
next:
	for _, rec := range res.recs {
		for f, v := range e.List.Filter {
			if rec.Fields[f] != v {
				continue next
			}
		}
		recs = append(recs, rec)
	}
	switch k {
	case listKey{"xcrun", "devices"}:
		for _, rec := range recs {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if err := r.offerDevice(e, rec); err != nil {
				return err
			}
		}
		return nil
	case listKey{"xcrun", "runtimes"}:
		for _, rec := range recs {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if err := r.offerRuntime(e, rec); err != nil {
				return err
			}
		}
		return nil
	case listKey{"ollama", "models"}:
		return r.offerModels(e, recs)
	}
	r.addNote(RuleNote{RuleID: e.ID, Reason: ReasonUnsupportedList, Detail: k.tool + " " + k.name})
	return nil
}

// homeRel returns the components below the home folder of an absolute clean
// path, whichever form of the home it uses. The home itself is not inside.
func (r *run) homeRel(p string) ([]string, bool) {
	for _, h := range []string{r.plainHome, r.resolvedHome} {
		if strings.HasPrefix(p, h+"/") {
			return strings.Split(p[len(h)+1:], "/"), true
		}
	}
	return nil, false
}

func (r *run) isHome(p string) bool { return p == r.plainHome || p == r.resolvedHome }

func (r *run) valueArgs(e catalogue.Entry, rec owner.Record) (string, []string, bool) {
	value := rec.Fields[e.ValueFrom]
	args, err := owner.CommandArgs(e, value)
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: rec.Path, Reason: ReasonBadValue, Detail: shorten(fmt.Sprintf("%q: %v", value, err))})
		return "", nil, false
	}
	return value, args, true
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

var devicesRel = []string{"Library", "Developer", "CoreSimulator", "Devices"}

// offerDevice turns a listed simulator into an item whose path is the
// device's folder, the parent of its dataPath.
func (r *run) offerDevice(e catalogue.Entry, rec owner.Record) error {
	value, _, ok0 := r.valueArgs(e, rec)
	if !ok0 {
		return nil
	}
	rel, inside := r.homeRel(rec.Path)
	ok := inside && len(rel) == len(devicesRel)+2 && rel[len(rel)-1] == "data" && rel[len(devicesRel)] == value
	for i := 0; ok && i < len(devicesRel); i++ {
		ok = rel[i] == devicesRel[i]
	}
	if !ok {
		r.addNote(RuleNote{RuleID: e.ID, Path: rec.Path, Reason: ReasonUnexpectedPath,
			Detail: "a simulator's data is expected at ~/Library/Developer/CoreSimulator/Devices/<id>/data"})
		return nil
	}
	ext := &listedExt{value: value, label: ShownText(rec.Fields["name"], maxPluginName), lastUsed: parseTime(rec.Fields["lastBootedAt"])}
	return r.offerInHome(e, rel[:len(rel)-1], ext)
}

// runtimeLabel turns com.apple.CoreSimulator.SimRuntime.iOS-18-5 into
// "iOS 18.5". It falls back to the version and build.
func runtimeLabel(rec owner.Record) string {
	id := rec.Fields["runtimeIdentifier"]
	if i := strings.LastIndex(id, "."); i >= 0 {
		parts := strings.Split(id[i+1:], "-")
		if len(parts) >= 2 && parts[0] != "" {
			return parts[0] + " " + strings.Join(parts[1:], ".")
		}
	}
	return strings.TrimSpace(rec.Fields["version"] + " (" + rec.Fields["build"] + ")")
}

// coreSimRel is the folder, below the home, that a simulator entry's listed
// paths must lie in.
var coreSimRel = []string{"Library", "Developer", "CoreSimulator"}

func hasPrefixFold(rel, prefix []string) bool {
	if len(rel) <= len(prefix) {
		return false
	}
	for i, c := range prefix {
		if !strings.EqualFold(rel[i], c) {
			return false
		}
	}
	return true
}

// toolSaysNo reports a runtime that the tool lists as not deletable.
func toolSaysNo(rec owner.Record) bool {
	d := strings.ToLower(strings.TrimSpace(rec.Fields["deletable"]))
	return d == "false" || d == "0"
}

// offerRuntime turns a listed simulator runtime into an item. A runtime
// usually lives outside the home, where it is only looked at, never opened.
func (r *run) offerRuntime(e catalogue.Entry, rec owner.Record) error {
	value, _, ok := r.valueArgs(e, rec)
	if !ok {
		return nil
	}
	if rec.Path == "" {
		r.addNote(RuleNote{RuleID: e.ID, Reason: ReasonUnexpectedPath, Detail: "the runtime names no path"})
		return nil
	}
	ext := &listedExt{value: value, label: ShownText(runtimeLabel(rec), maxPluginName), lastUsed: parseTime(rec.Fields["lastUsedAt"]), toolRefuses: toolSaysNo(rec)}
	if ext.toolRefuses {
		r.addNote(RuleNote{RuleID: e.ID, Path: rec.Path, Reason: ReasonToolRefuses, Detail: "the tool lists this runtime as not deletable"})
	}
	if rel, inside := r.homeRel(rec.Path); inside {
		if !hasPrefixFold(rel, coreSimRel) {
			r.addNote(RuleNote{RuleID: e.ID, Path: rec.Path, Reason: ReasonUnexpectedPath,
				Detail: "a simulator runtime inside the home is expected below ~/Library/Developer/CoreSimulator"})
			return nil
		}
		return r.offerInHome(e, rel, ext)
	}
	if r.inHomeByName(rec.Path) {
		r.addNote(RuleNote{RuleID: e.ID, Path: rec.Path, Reason: ReasonProtected})
		return nil
	}
	return r.offerOutside(e, rec, ext)
}

// inHomeByName reports whether a path is the home, inside it or holds it, in
// either form of the home, comparing names the way the file system does.
func (r *run) inHomeByName(p string) bool {
	for _, h := range []string{r.plainHome, r.resolvedHome} {
		if paths.Relate(p, h) != paths.None {
			return true
		}
	}
	return false
}

// below reports whether p is strictly below root, comparing names without
// regard to case.
func below(p, root string) bool {
	return len(p) > len(root)+1 && p[len(root)] == '/' && strings.EqualFold(p[:len(root)], root)
}

// offerInHome offers the item at rel, below the home: its folder is opened
// without following links and the item is measured as any other.
func (r *run) offerInHome(e catalogue.Entry, rel []string, ext *listedExt) error {
	full := filepath.Join(append([]string{r.plainHome}, rel...)...)
	if !r.checker.Check(full).Allowed {
		r.note(e, rel, ReasonProtected)
		return nil
	}
	root, dev, ok := r.openFolder(e, rel[:len(rel)-1], true)
	if !ok {
		return nil
	}
	defer root.Close()
	id, st, err := root.Lstat(rel[len(rel)-1])
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r.note(e, rel, ReasonNotFound)
		return nil
	case err != nil:
		r.note(e, rel, openReason(err))
		return nil
	case id.Type == unix.S_IFLNK:
		r.note(e, rel, ReasonLink)
		return nil
	}
	return r.itemExt(e, root, dev, rel, id, st, ext)
}

// atSymlinkNoFollowAny is AT_SYMLINK_NOFOLLOW_ANY: no link in any component of
// the path is followed.
const atSymlinkNoFollowAny = 0x0800

// offerOutside offers a listed path that is not below the home. The engine
// never opens or walks it: it asks the system about the path itself, without
// following a link, and takes the size the tool reported. The path must lie
// below the entry's outside_root, and passes the same protected-path check
// as any item.
func (r *run) offerOutside(e catalogue.Entry, rec owner.Record, ext *listedExt) error {
	p := rec.Path
	note := func(reason, detail string) {
		r.addNote(RuleNote{RuleID: e.ID, Path: p, Reason: reason, Detail: detail})
	}
	if e.Remove != catalogue.RemoveCommand || e.OutsideRoot == "" {
		note(ReasonUnexpectedPath, "this entry may not list paths outside the home")
		return nil
	}
	if !below(p, e.OutsideRoot) {
		note(ReasonUnexpectedPath, "the path is not below "+e.OutsideRoot)
		return nil
	}
	if r.inHomeByName(p) {
		note(ReasonProtected, "")
		return nil
	}
	if res, err := filepath.EvalSymlinks(p); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			note(ReasonNotFound, "")
		} else {
			note(ReasonUnreadable, "")
		}
		return nil
	} else if res != p {
		note(ReasonLink, "")
		return nil
	}
	var st unix.Stat_t
	err := unix.Fstatat(unix.AT_FDCWD, p, &st, atSymlinkNoFollowAny)
	switch {
	case errors.Is(err, unix.ENOENT):
		note(ReasonNotFound, "")
		return nil
	case errors.Is(err, unix.ELOOP):
		note(ReasonLink, "")
		return nil
	case err != nil:
		note(openReason(err), "")
		return nil
	}
	id := fsx.Identity{
		Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT,
		Birth: time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)),
	}
	if id.Type == unix.S_IFLNK {
		note(ReasonLink, "")
		return nil
	}
	// Every protected-path rule still applies. A path outside the home is
	// always answered "outside-home", but only after the rules about
	// protected places and file identity had their say; any other answer
	// (also "allowed", which means the path leads into the home) refuses it.
	if v := r.checker.Check(p); v.Allowed || v.Reason != paths.ReasonOutsideHome {
		note(ReasonProtected, string(v.Reason)+" "+v.Protected)
		return nil
	}
	flat := "\x00outside\x00" + strings.ToLower(p)
	if r.seen[flat] {
		note(ReasonDuplicate, "")
		return nil
	}
	command, err := owner.CommandArgs(e, ext.value)
	if err != nil {
		note(ReasonBadValue, shorten(err.Error()))
		return nil
	}

	size, serr := strconv.ParseInt(strings.TrimSpace(rec.Fields["sizeBytes"]), 10, 64)
	it := Item{
		ID: newID(), Session: r.sess.id, Path: p,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
		Risk: e.Risk, Remove: e.Remove,
		Owners:   owners(e, filepath.Base(p)),
		Identity: id,
		Value:    ext.value, Command: command,
		Label: ext.label, ToolRefuses: ext.toolRefuses,
	}
	if serr != nil || size < 0 {
		it.Partial = true // the tool gave no size
		note(ReasonSizeFromTool, "the tool gave no size")
	} else {
		it.SizeOnDisk, it.NominalSize, it.SizeFromTool = size, size, true
		r.addNote(RuleNote{RuleID: e.ID, Path: p, Reason: ReasonSizeFromTool, Bytes: size, Detail: "size as reported by the tool"})
	}
	it.LastUsed = time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	if !ext.lastUsed.IsZero() {
		it.LastUsed = ext.lastUsed
	}
	if !e.NeedsRunning {
		r.markBlocked(&it)
	}
	it.Preselected = e.Risk == catalogue.RiskSafe && !e.NoPreselect && !it.Partial && it.Blocked == "" && !it.ToolRefuses

	r.seen[flat] = true
	r.offerItem(it)
	return nil
}

// releaseHeld offers the items an entry held back. Of the items that share a
// parent folder, the one with the highest version in its name is kept out of
// the preselection; so is every other one with the same version, because
// nothing says which of them is the newest.
func (r *run) releaseHeld() {
	held := r.held
	r.hold, r.held = false, nil
	type best struct {
		ver []int
		ok  bool
	}
	top := map[string]best{}
	for _, it := range held {
		dir := filepath.Dir(it.Path)
		v, ok := versionOf(filepath.Base(it.Path))
		cur, seen := top[dir]
		if !seen || cmpVersion(v, ok, cur.ver, cur.ok) > 0 {
			top[dir] = best{v, ok}
		}
	}
	for _, it := range held {
		b := top[filepath.Dir(it.Path)]
		v, ok := versionOf(filepath.Base(it.Path))
		if !ok || cmpVersion(v, ok, b.ver, b.ok) == 0 {
			it.Preselected = false // the newest, or a name that shows no version
		}
		r.sess.add(it)
		if r.onItem != nil {
			r.onItem(it)
		}
		if r.emit != nil {
			r.emit(it.clone())
		}
	}
}

// versionOf reads the version out of a folder name such as "17.5 (21F79)" or
// "iPhone15,2 17.5 (21F79)": the first word made of numbers and dots.
func versionOf(name string) ([]int, bool) {
	for _, w := range strings.Fields(name) {
		parts := strings.Split(w, ".")
		v := make([]int, 0, len(parts))
		good := true
		for _, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 || len(p) > 9 || p[0] == '+' {
				good = false
				break
			}
			v = append(v, n)
		}
		if good {
			return v, true
		}
	}
	return nil, false
}

// cmpVersion compares two versions part by part, a missing part counting as
// zero. A name with no version is lower than any version.
func cmpVersion(a []int, aok bool, b []int, bok bool) int {
	switch {
	case !aok && !bok:
		return 0
	case !aok:
		return -1
	case !bok:
		return 1
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
