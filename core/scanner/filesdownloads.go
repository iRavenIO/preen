package scanner

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/pkgdir"
)

// The Downloads review of the Files module: every
// top-level entry of ~/Downloads is one item of the group downloads, a file, a
// package or a folder, each measured as one. The folder is not opened up into its
// files. Downloads is always looked at, whatever folder the scan was given.

// downloadsDir is the name of the folder, below the home.
const downloadsDir = "Downloads"

// Names of the source of a download.
const (
	SourceOther   = "Other"
	SourceAirDrop = "AirDrop"
)

const (
	// quarantineAttr is the extended attribute the system sets on what an app
	// downloaded.
	quarantineAttr = "com.apple.quarantine"
	// maxQuarantineBytes caps what is read of it. An attribute that is longer is
	// not read at all (the system answers with an error), and the entry has no
	// source.
	maxQuarantineBytes = 1024
	// maxSourceRunes caps the name of a source. The name is text from a file that
	// anyone may have written.
	maxSourceRunes = 64
)

// maxDownloadsEntries bounds the top-level entries of ~/Downloads that are
// looked at. A variable so that a test can lower it.
var maxDownloadsEntries = 20000

// readQuarantine is the seam of the quarantine reader. It returns the raw
// attribute of the entry called name inside dir, read through a handle with no
// link followed, at most maxQuarantineBytes, or false when it has none or it
// cannot be read. dpath is the path the system reports for dir, id the identity
// the scan saw. A test replaces it, so that no test reads a real attribute.
var readQuarantine = systemQuarantine

// systemQuarantine reads the attribute of the entry through a handle. A regular
// file is opened below the parent's handle (openat, no link followed). A folder
// cannot be opened that way from here, since the handle of a parent does not
// give its descriptor, so it is opened by its path with no link followed, and
// what was opened must then be the entry the scan saw (device, inode and type),
// else nothing is read.
func systemQuarantine(dir *fsx.Dir, dpath, name string, id fsx.Identity) ([]byte, bool) {
	var fd int
	switch id.Type {
	case unix.S_IFREG:
		f, err := dir.OpenFile(name)
		if err != nil {
			return nil, false
		}
		defer f.Close()
		fd = int(f.Fd())
	case unix.S_IFDIR:
		if dpath == "" || !filepath.IsAbs(dpath) {
			return nil, false
		}
		n, err := unix.Open(filepath.Join(dpath, name), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, false
		}
		defer unix.Close(n)
		fd = n
	default:
		return nil, false
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, false
	}
	if uint64(uint32(st.Dev)) != id.Dev || st.Ino != id.Ino || uint32(st.Mode)&unix.S_IFMT != id.Type {
		return nil, false // not the entry the scan saw
	}
	buf := make([]byte, maxQuarantineBytes)
	n, err := unix.Fgetxattr(fd, quarantineAttr, buf)
	if err != nil || n <= 0 || n > len(buf) {
		return nil, false
	}
	return buf[:n], true
}

// SourceOfQuarantine reads the app that downloaded an entry from the bytes of its
// quarantine attribute: "flags;time;agent;uuid", of which only the third field,
// the agent's name, is used. It returns "" when there is no usable name. The
// bytes are not trusted: a name that is not valid text, or longer than a few
// dozen characters, is cut or refused, and control and invisible formatting
// characters are dropped, so that a name cannot reach a terminal or a list as an
// escape sequence or as text that reads backwards. The name is never used as a
// path.
func SourceOfQuarantine(raw []byte) string {
	if len(raw) == 0 || len(raw) > maxQuarantineBytes || !utf8.Valid(raw) {
		return ""
	}
	fields := strings.SplitN(string(raw), ";", 4)
	if len(fields) < 3 {
		return ""
	}
	var b strings.Builder
	n := 0
	for _, r := range unescapeQuarantine(fields[2]) {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) || r == utf8.RuneError {
			continue
		}
		if n++; n > maxSourceRunes {
			break
		}
		b.WriteRune(r)
	}
	name := strings.TrimSpace(b.String())
	switch strings.ToLower(name) {
	case "sharingd", "com.apple.sharingd", "airdrop":
		return SourceAirDrop
	}
	return name
}

// unescapeQuarantine turns the \xHH escapes that macOS writes in an agent name
// (\x20 for a space, \x3b for a semicolon) back into their bytes. An escape
// that is not two hex digits stays as it is. A result that is not valid UTF-8
// gives the name as it was.
func unescapeQuarantine(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	hex := func(c byte) (byte, bool) {
		switch {
		case c >= '0' && c <= '9':
			return c - '0', true
		case c >= 'a' && c <= 'f':
			return c - 'a' + 10, true
		case c >= 'A' && c <= 'F':
			return c - 'A' + 10, true
		}
		return 0, false
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			hi, ok1 := hex(s[i+2])
			lo, ok2 := hex(s[i+3])
			if ok1 && ok2 {
				out = append(out, hi<<4|lo)
				i += 3
				continue
			}
		}
		out = append(out, s[i])
	}
	if !utf8.Valid(out) {
		return s
	}
	return string(out)
}

// sourceOf is the source group of a download: the app in its quarantine
// attribute, AirDrop for the sharing agent, Other when it has none.
func sourceOf(dir *fsx.Dir, dpath, name string, id fsx.Identity) string {
	if raw, ok := readQuarantine(dir, dpath, name, id); ok {
		if s := SourceOfQuarantine(raw); s != "" {
			return s
		}
	}
	return SourceOther
}

// dlState is what the Downloads pass keeps for the end of the walk.
type dlState struct {
	items      []Item
	hidden     int
	unreadable int
	capped     int
	cloudFiles int
	cloudBytes int64
}

// coversDownloads says whether the walk of the picked folder passes through the
// top level of ~/Downloads, and so counts there what the Downloads pass would
// count (hidden entries, cloud-only files). rel is the picked folder below the
// home.
func coversDownloads(rel []string) bool {
	return len(rel) == 0 || len(rel) == 1 && strings.EqualFold(rel[0], downloadsDir)
}

// collectDownloads reads the top level of ~/Downloads into w.dl. It makes no
// session item: the end of the walk settles which of them are Files' own.
func (w *filesWalk) collectDownloads(covered bool) error {
	r := w.r
	rel := []string{downloadsDir}
	dir, dev, ok := r.openFolderFor([]string{RuleDownloads}, rel, false)
	if !ok {
		return nil
	}
	defer dir.Close()
	// Downloads must lie on the home's volume, as the picked folder must.
	var hid fsx.Identity
	home, err := fsx.OpenRoot(r.resolvedHome)
	if err == nil {
		hid, err = home.Identity()
		home.Close()
	}
	if err != nil {
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: r.relPath(rel), Reason: ReasonUnreadable})
		return nil
	}
	if hid.Dev != dev {
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: r.relPath(rel), Reason: ReasonOtherDevice})
		return nil
	}
	synced, err := r.syncedAbove(rel)
	if err != nil {
		return err
	}
	list, err := listFilesDir(dir)
	if err != nil {
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: r.relPath(rel), Reason: openReason(err)})
		return nil
	}
	dpath, perr := dir.Path()
	if perr != nil {
		dpath = ""
	}
	dw := &filesWalk{r: r, opts: w.opts, dev: dev}
	w.dl = &dlState{}
	seen := 0
	for _, d := range list {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if d.Unreadable {
			w.dl.unreadable++
			continue
		}
		if strings.HasPrefix(d.Name, ".") {
			if !covered {
				w.dl.hidden++
			}
			continue
		}
		if d.Type != unix.S_IFREG && d.Type != unix.S_IFDIR {
			continue // a link, a pipe, a socket or a device is not an item
		}
		if seen++; seen > maxDownloadsEntries {
			w.dl.capped++
			continue
		}
		crel := []string{downloadsDir, d.Name}
		full := r.relPath(crel)
		if d.Dev != dev {
			r.addNote(RuleNote{RuleID: RuleDownloads, Path: full, Reason: ReasonOtherDevice})
			continue
		}
		var it Item
		var made bool
		if d.Type == unix.S_IFREG {
			it, made = w.downloadFile(dw, dir, dpath, d, crel, synced, covered)
		} else {
			it, made, err = w.downloadFolder(dw, dir, dpath, d, crel, synced)
			if err != nil {
				return err
			}
		}
		if made {
			w.dl.items = append(w.dl.items, it)
		}
	}
	// By path, so that the order of the items does not depend on a clock; a list
	// sorts them by date added, size or name as the person asks.
	sort.SliceStable(w.dl.items, func(i, j int) bool { return w.dl.items[i].Path < w.dl.items[j].Path })
	return nil
}

// downloadFile makes the item of a regular file of Downloads.
func (w *filesWalk) downloadFile(dw *filesWalk, dir *fsx.Dir, dpath string, d fsx.Detail, crel []string, synced string, covered bool) (Item, bool) {
	if d.Dataless() {
		// Never read, never an item, and it frees nothing here.
		if !covered {
			w.dl.cloudFiles++
			w.dl.cloudBytes += d.Size
		}
		return Item{}, false
	}
	if !d.HaveFile {
		w.dl.unreadable++
		return Item{}, false
	}
	it, ok := w.r.fileItem(dw, dir, d, crel, synced)
	if !ok {
		return Item{}, false
	}
	w.asDownload(&it, dir, dpath, d.Name)
	return it, true
}

// downloadFolder makes the item of a folder of Downloads: a package, or a plain
// folder, measured as one.
func (w *filesWalk) downloadFolder(dw *filesWalk, dir *fsx.Dir, dpath string, d fsx.Detail, crel []string, synced string) (Item, bool, error) {
	r := w.r
	name := d.Name
	full := r.relPath(crel)
	if d.Dataless() {
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: full, Reason: ReasonCloudFolder,
			Detail: "kept in the cloud only; listing it could download it"})
		return Item{}, false, nil
	}
	if paths.ProtectedName(name) {
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: full, Reason: ReasonPhotosLibrary,
			Detail: "manage it in Photos; size not measured"})
		return Item{}, false, nil
	}
	if synced == "" {
		switch {
		case !d.HaveExt:
			synced = SyncedUnknown // the system did not say whether it is a sync root
		case d.SyncRoot():
			synced = syncKind(crel)
		}
	}
	isPkg := pkgdir.ByName(r.cat, name)
	if dpath != "" {
		isPkg = pkgdir.Is(r.cat, name, filepath.Join(dpath, name))
	}
	use, err := dir.Measure(r.ctx, name, paths.ProtectedName)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return Item{}, false, cerr
		}
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: full, Reason: ReasonUnreadable})
		return Item{}, false, nil
	}
	if use.Refused {
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: full, Reason: ReasonProtected})
		return Item{}, false, nil
	}
	it, ok := r.packageItem(dw, dir, d, crel, use, synced)
	if !ok {
		return Item{}, false, nil
	}
	it.Folder = !isPkg
	if it.Risk != catalogue.RiskNeverAuto {
		// A folder is one item, so what is inside it decides how it is treated: a
		// virtual machine, an app library or a synced folder anywhere inside makes
		// it never-auto, as each would be on its own.
		if what := w.heldInside(dir, name); what != "" {
			it.Risk, it.Holds = catalogue.RiskNeverAuto, what
		}
	}
	w.asDownload(&it, dir, dpath, name)
	return it, true, nil
}

// asDownload turns a Files item built by the walk's builders into an item of the
// Downloads group, with its source.
func (w *filesWalk) asDownload(it *Item, dir *fsx.Dir, dpath, name string) {
	it.Group, it.RuleID = GroupDownloads, RuleDownloads
	it.Source = sourceOf(dir, dpath, name, it.Identity)
}

// downloadNotes writes the notes of the Downloads pass.
func (w *filesWalk) downloadNotes() {
	if w.dl == nil {
		return
	}
	r := w.r
	root := r.relPath([]string{downloadsDir})
	note := func(reason, detail string, bytes int64) {
		r.addNote(RuleNote{RuleID: RuleDownloads, Path: root, Reason: reason, Detail: detail, Bytes: bytes})
	}
	if w.dl.hidden > 0 {
		note(ReasonHidden, fmt.Sprintf("%s skipped", plural(w.dl.hidden, "hidden entry", "hidden entries")), 0)
	}
	if w.dl.cloudFiles > 0 {
		note(ReasonCloudFiles, fmt.Sprintf("%s kept in the cloud only; they use no space on this Mac, so removing them frees nothing",
			plural(w.dl.cloudFiles, "file is", "files are")), w.dl.cloudBytes)
	}
	if w.dl.unreadable > 0 {
		note(ReasonUnreadable, plural(w.dl.unreadable, "entry", "entries")+" could not be read", 0)
	}
	if w.dl.capped > 0 {
		note(ReasonWalkCap, fmt.Sprintf("%s of this folder were not looked at; Downloads shows %d entries",
			plural(w.dl.capped, "entry", "entries"), maxDownloadsEntries), 0)
	}
}

// settleDownloads decides which items of Downloads and which large files are
// offered, and returns them in one list. A path is one item in a session: a
// Downloads entry that is also a large file stays the Downloads item and is
// marked as also in large-old, so the large file is not offered a second time.
// The Downloads items come first.
func (w *filesWalk) settleDownloads() []Item {
	if w.dl == nil || len(w.dl.items) == 0 {
		return w.cands
	}
	// The disk may or may not tell letter case apart: two paths that differ
	// only in case are one item when they are one file.
	taken := make(map[string][]Item, len(w.dl.items))
	for i := range w.dl.items {
		key := strings.ToLower(w.dl.items[i].Path)
		taken[key] = append(taken[key], w.dl.items[i])
		if w.dl.items[i].SizeOnDisk >= w.opts.MinSize && !w.dl.items[i].Folder {
			w.dl.items[i].AlsoIn = []string{GroupLargeOld}
		}
	}
	out := append([]Item(nil), w.dl.items...)
	for _, c := range w.cands {
		if !slices.ContainsFunc(taken[strings.ToLower(c.Path)], func(d Item) bool {
			return d.Path == c.Path || d.Identity.Dev == c.Identity.Dev && d.Identity.Ino == c.Identity.Ino
		}) {
			out = append(out, c)
		}
	}
	return out
}

// heldInside looks through a folder of Downloads, within the bounds of a package
// walk, for something that needs its own yes: a virtual machine or disk, an app
// library, or the root of a synced folder. It returns what it found, in a few
// words, or "". When the look cannot be finished (a bound is reached, a folder
// cannot be read) the folder is not cleared: it answers that it could not be
// checked, which is never-auto too.
func (w *filesWalk) heldInside(dir *fsx.Dir, name string) string {
	r := w.r
	root, err := dir.OpenDir(name)
	if err != nil {
		return "something that could not be checked"
	}
	defer root.Close()
	entries := 0
	found := ""
	var walk func(d *fsx.Dir, depth int)
	walk = func(d *fsx.Dir, depth int) {
		if found != "" || r.ctx.Err() != nil {
			return
		}
		list, err := listFilesDir(d)
		if err != nil {
			found = "something that could not be checked"
			return
		}
		for _, e := range list {
			if found != "" {
				return
			}
			if entries++; entries > maxPackageEntries {
				found = "too much to check"
				return
			}
			switch {
			case e.Unreadable:
				found = "something that could not be checked"
			case r.cat.IsVMName(e.Name):
				found = e.Name
			case r.cat.IsAppLibraryName(e.Name):
				found = e.Name
			case e.Type == unix.S_IFDIR && !e.HaveExt:
				found = "something that could not be checked"
			case e.Type == unix.S_IFDIR && e.SyncRoot():
				found = "a synced folder"
			case e.Type == unix.S_IFDIR:
				if depth+1 >= maxFilesDepth {
					found = "too much to check"
					return
				}
				sub, err := d.OpenDir(e.Name)
				if err != nil {
					found = "something that could not be checked"
					continue
				}
				walk(sub, depth+1)
				sub.Close()
			}
		}
	}
	walk(root, 0)
	return found
}
