package startup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
)

// The folders are read one level deep, through the handle of the folder, with
// no link followed. Each plist is opened through its folder's handle and read
// up to maxPlist bytes, then parsed in memory.
const (
	maxPlist         = 1 << 20
	maxFolderEntries = 5000
)

// The sources of plists.
const (
	srcUserAgents   = "user-agents"
	srcAllAgents    = "all-agents"
	srcDaemons      = "daemons"
	srcBundleAgents = "bundle-agents"
	srcBundleDaemon = "bundle-daemons"
)

// plistItem is one plist of a launchd folder, or of an app's bundle.
type plistItem struct {
	Source string
	// Folder is the folder as it is shown, Name the file, Path both.
	Folder, Name, Path string
	Identity           Identity
	Owner              uint32
	Link               bool
	// Parsed is true when Keys holds the named keys. Problem says in a
	// sentence why not, and holds nothing of the file.
	Parsed  bool
	Keys    apps.LaunchKeys
	Problem string
	// App is the bundle a bundled plist lies in.
	App *apps.App
}

// helperItem is a login helper app inside an app's Contents/Library/LoginItems.
type helperItem struct {
	ID, Name, Path string
	App            *apps.App
}

// folderRead is what reading one folder gave.
type folderRead struct {
	Items []plistItem
	Names []string // names of the entries that are directories ending in .app, for LoginItems
	Note  string
	Cut   bool
}

// openBelow opens the folder at plain, whose parent is resolved and opened
// first and whose last component may not be a link. missing is true when the
// folder is not there.
func openBelow(plain string) (d *fsx.Dir, missing bool, err error) {
	parent, name := filepath.Split(filepath.Clean(plain))
	res, rerr := filepath.EvalSymlinks(filepath.Clean(parent))
	if rerr != nil {
		if errors.Is(rerr, os.ErrNotExist) {
			return nil, true, nil
		}
		return nil, false, rerr
	}
	pd, perr := fsx.OpenRoot(res)
	if perr != nil {
		return nil, false, perr
	}
	defer pd.Close()
	cd, cerr := pd.OpenDir(name)
	if cerr != nil {
		if errors.Is(cerr, os.ErrNotExist) {
			return nil, true, nil
		}
		return nil, false, cerr
	}
	return cd, false, nil
}

// readSmallFile reads the regular file called name of the folder d, at most
// limit bytes, through the folder's handle with no link followed, and checks
// that what was opened is what the folder listed.
func readSmallFile(d *fsx.Dir, name string, limit int64) (data []byte, id Identity, owner uint32, err error) {
	id, st, err := d.Lstat(name)
	if err != nil {
		return nil, id, 0, errors.New("it cannot be looked at")
	}
	if id.Type == unix.S_IFLNK {
		return nil, id, st.Uid, errLinkFile
	}
	if id.Type != unix.S_IFREG {
		return nil, id, st.Uid, errors.New("it is not a regular file")
	}
	beforeOpen(name)
	f, err := d.OpenFile(name)
	if err != nil {
		return nil, id, st.Uid, errors.New("it cannot be opened")
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, id, st.Uid, errors.New("it cannot be looked at")
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || sys.Ino != id.Ino || uint64(uint32(sys.Dev)) != id.Dev {
		return nil, id, st.Uid, errors.New("it changed while it was opened")
	}
	if fi.Size() > limit {
		return nil, id, st.Uid, fmt.Errorf("it is larger than %d bytes", limit)
	}
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, id, st.Uid, errors.New("it cannot be read")
	}
	if int64(len(data)) > limit {
		return nil, id, st.Uid, fmt.Errorf("it is larger than %d bytes", limit)
	}
	return data, id, st.Uid, nil
}

var errLinkFile = errors.New("it is a link")

// readPlists lists the plists directly in the folder d, which is shown as
// plain, and parses each. A name that does not end in .plist, a name that
// starts with a dot and anything that is not a file or a link is skipped.
func readPlists(d *fsx.Dir, plain, source string, app *apps.App) folderRead {
	var fr folderRead
	entries, err := d.List()
	if err != nil {
		fr.Note = fmt.Sprintf("%s could not be listed, so its items are missing.", plain)
		return fr
	}
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name, ".") || !hasSuffixFold(e.Name, ".plist") {
			continue
		}
		if e.Type != unix.S_IFREG && e.Type != unix.S_IFLNK {
			continue
		}
		if n >= maxFolderEntries {
			fr.Cut = true
			fr.Note = fmt.Sprintf("%s holds more than %d plists, so only the first %d are listed.", plain, maxFolderEntries, maxFolderEntries)
			break
		}
		n++
		it := readPlistItem(d, plain, e.Name, source, app)
		fr.Items = append(fr.Items, it)
	}
	return fr
}

// readPlistItem reads and parses the plist called name in the folder d, which
// is shown as plain. A link, a file that cannot be read and one that cannot be
// parsed are items with Problem set.
func readPlistItem(d *fsx.Dir, plain, name, source string, app *apps.App) plistItem {
	it := plistItem{Source: source, Folder: plain, Name: name, Path: plain + "/" + name, App: app}
	data, id, owner, rerr := readSmallFile(d, name, maxPlist)
	it.Identity, it.Owner = id, owner
	switch {
	case errors.Is(rerr, errLinkFile):
		it.Link = true
		it.Problem = "the plist is a link, so it is not read"
	case rerr != nil:
		it.Problem = "the plist cannot be read: " + rerr.Error()
	default:
		keys, perr := apps.ParseLaunchKeysFound(data, name, isInterpreter, programFound)
		if perr != nil {
			it.Problem = "the plist cannot be parsed"
		} else {
			it.Keys, it.Parsed = keys, true
		}
	}
	return it
}

func hasSuffixFold(name, suffix string) bool {
	return len(name) > len(suffix) && strings.EqualFold(name[len(name)-len(suffix):], suffix)
}

// readLaunchFolder reads one of the three launchd folders, named by plain.
func readLaunchFolder(plain, source string) folderRead {
	d, missing, err := openBelow(plain)
	switch {
	case missing:
		return folderRead{}
	case errors.Is(err, fsx.ErrLink):
		return folderRead{Note: fmt.Sprintf("%s is a link, so it is not read and its items are missing.", plain)}
	case err != nil:
		return folderRead{Note: fmt.Sprintf("%s cannot be opened, so its items are missing.", plain)}
	}
	defer d.Close()
	return readPlists(d, plain, source, nil)
}

// launchFolders gives the three folders as they are shown, in a release build
// the real ones and in a test build the ones in the fake home and the fake
// system root.
func launchFolders() (user, all, daemons string, err error) {
	user, err = paths.Expand("~/Library/LaunchAgents")
	if err != nil {
		return "", "", "", err
	}
	if all, err = paths.SystemPath("/Library/LaunchAgents"); err != nil {
		return "", "", "", err
	}
	if daemons, err = paths.SystemPath("/Library/LaunchDaemons"); err != nil {
		return "", "", "", err
	}
	return user, all, daemons, nil
}

// countAppleJobs counts the plists directly in Apple's two folders. known is
// false when one of them could not be read.
func countAppleJobs() (n int, known bool) {
	for _, f := range []string{"/System/Library/LaunchAgents", "/System/Library/LaunchDaemons"} {
		plain, err := paths.SystemPath(f)
		if err != nil {
			return 0, false
		}
		d, missing, err := openBelow(plain)
		if missing || err != nil {
			return 0, false
		}
		entries, lerr := d.List()
		d.Close()
		if lerr != nil {
			return 0, false
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name, ".") && hasSuffixFold(e.Name, ".plist") {
				n++
			}
		}
	}
	return n, true
}

// bundleSources reads the plists in Contents/Library/LaunchAgents and
// LaunchDaemons and the helpers in Contents/Library/LoginItems of one
// installed app. unread is true when the bundle could not be opened as the
// index described it.
func bundleSources(app apps.App) (items []plistItem, helpers []helperItem, notes []string, unread bool) {
	root, err := fsx.OpenRoot(app.Path)
	if err != nil {
		return nil, nil, nil, true
	}
	defer root.Close()
	if id, ierr := root.Identity(); ierr != nil || !apps.SameIdentity(id, app.Identity) {
		return nil, nil, nil, true
	}
	lib, ok := openPath(root, "Contents", "Library")
	if !ok {
		return nil, nil, nil, false
	}
	defer lib.Close()
	a := app
	for _, f := range []struct{ name, source string }{{"LaunchAgents", srcBundleAgents}, {"LaunchDaemons", srcBundleDaemon}} {
		d, err := lib.OpenDir(f.name)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				unread = true
			}
			continue
		}
		fr := readPlists(d, app.Path+"/Contents/Library/"+f.name, f.source, &a)
		d.Close()
		items = append(items, fr.Items...)
		if fr.Note != "" {
			notes = append(notes, fr.Note)
		}
	}
	li, err := lib.OpenDir("LoginItems")
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			unread = true
		}
		return items, nil, notes, unread
	}
	defer li.Close()
	entries, err := li.List()
	if err != nil {
		return items, nil, notes, true
	}
	for _, e := range entries {
		if e.Type != unix.S_IFDIR || !hasSuffixFold(e.Name, ".app") {
			continue
		}
		hd, err := li.OpenDir(e.Name)
		if err != nil {
			unread = true
			continue
		}
		in, ierr := apps.ReadInfo(hd)
		hd.Close()
		if ierr != nil || in.ID == "" {
			unread = true
			continue
		}
		helpers = append(helpers, helperItem{ID: in.ID, Name: e.Name, Path: app.Path + "/Contents/Library/LoginItems/" + e.Name, App: &a})
	}
	return items, helpers, notes, unread
}

// maxLoginItemEntries bounds how many entries of an app's LoginItems folder
// are looked at to find a helper by its bundle id.
const maxLoginItemEntries = 64

// findLoginHelper looks in the Contents/Library/LoginItems folder of an
// installed app for a helper bundle whose own bundle id is id, compared as ids
// are compared elsewhere. The app and the folders are opened by handle with no
// link followed, at most maxLoginItemEntries entries of the folder (by name)
// are looked at, and only folders ending in .app are read. It says false for
// anything that cannot be told: the folder is missing or cannot be read, an
// entry cannot be read, or no bundle has the id.
func findLoginHelper(app apps.App, id string) (string, bool) {
	root, err := fsx.OpenRoot(app.Path)
	if err != nil {
		return "", false
	}
	defer root.Close()
	if oid, ierr := root.Identity(); ierr != nil || !apps.SameIdentity(oid, app.Identity) {
		return "", false
	}
	li, ok := openPath(root, "Contents", "Library", "LoginItems")
	if !ok {
		return "", false
	}
	defer li.Close()
	entries, err := li.List()
	if err != nil {
		return "", false
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	if len(entries) > maxLoginItemEntries {
		entries = entries[:maxLoginItemEntries]
	}
	for _, e := range entries {
		if e.Type != unix.S_IFDIR || !hasSuffixFold(e.Name, ".app") {
			continue
		}
		hd, err := li.OpenDir(e.Name)
		if err != nil {
			continue
		}
		in, ierr := apps.ReadInfo(hd)
		hd.Close()
		if ierr == nil && in.ID != "" && strings.EqualFold(in.ID, id) {
			return app.Path + "/Contents/Library/LoginItems/" + e.Name, true
		}
	}
	return "", false
}

// openPath opens the folders of names below d one after the other with no
// link followed. ok is false when one is missing or cannot be opened.
func openPath(d *fsx.Dir, names ...string) (*fsx.Dir, bool) {
	cur := d
	for i, n := range names {
		next, err := cur.OpenDir(n)
		if cur != d {
			cur.Close()
		}
		if err != nil {
			return nil, false
		}
		cur = next
		_ = i
	}
	return cur, true
}
