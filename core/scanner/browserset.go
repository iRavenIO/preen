package scanner

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
)

// A set of files of the privacy module, read now: of one browser profile, or
// lists of recent items. The scan offers it and the executor moves it, and both
// read it here, so that no check of one can be
// missing in the other. Only names, sizes and times are looked at.

// SetFile is one file of a set.
type SetFile struct {
	// Rel is below the profile folder.
	Rel string
	ID  fsx.Identity
	// Database is a database file itself, not a file beside it.
	Database bool
	// Member.Path is relative to the folder of the item's own database.
	Member Member
	// Refused is the reason of the path rule, or empty.
	Refused string
}

// SetFault is a name that is there and may not be part of a set.
type SetFault struct{ Rel, Reason string }

// FileSet is what a folder holds of one item that is a set of files.
type FileSet struct {
	// Files are in the order of removal: beside files before their database, and
	// the set of the item's own database last.
	Files []SetFile
	// Main is Rel of the database that names the item, or empty.
	Main string
	// Hot says that a journal is not empty.
	Hot    bool
	Faults []SetFault
	// Left are the lists of recent items that have a fault of their own. They
	// are not in Files and stay where they are; the others may go.
	Left []SetFault
	// Capped says that only the first lists of apps were taken.
	Capped bool
}

// lookBrowserName looks at one exact name of a folder. There is no file and no
// reason when the name is not there. names is the listing of the folder, or nil
// to list it now.
func lookBrowserName(d *fsx.Dir, names map[string]bool, dev uint64, uid uint32, name string) (*SetFile, string) {
	// The disk ignores letter case and the table does not.
	if names == nil {
		var err error
		if names, err = nameSet(d); err != nil {
			return nil, openReason(err)
		}
	}
	if !names[name] {
		return nil, ""
	}
	return lookListed(d, dev, uid, name)
}

// nameSet is the names a folder holds.
func nameSet(d *fsx.Dir) (map[string]bool, error) {
	list, err := d.Names()
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(list))
	for _, n := range list {
		names[n] = true
	}
	return names, nil
}

// lookListed looks at a name that the folder was just seen to hold.
func lookListed(d *fsx.Dir, dev uint64, uid uint32, name string) (*SetFile, string) {
	id, st, err := d.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, ""
	case err != nil:
		return nil, openReason(err)
	case id.Type == unix.S_IFLNK:
		return nil, ReasonLink
	case id.Type != unix.S_IFREG || st.Nlink != 1 || st.Uid != uid || id.Dev != dev:
		return nil, ReasonProtected
	}
	return &SetFile{ID: id, Member: Member{
		Dev: id.Dev, Ino: id.Ino, Size: st.Size, Mtime: mtimeOf(st),
		Ctime: time.Unix(int64(st.Ctim.Sec), int64(st.Ctim.Nsec)), SizeOnDisk: st.Blocks * 512,
	}}, ""
}

// ReadBrowserSet reads the files of place p that lie in the held profile folder
// dir now. rel is that folder below home, the plain home. uid is the person.
func ReadBrowserSet(dir *fsx.Dir, home, rel string, p paths.BrowserPlace, uid uint32) FileSet {
	var out FileSet
	self, err := dir.Identity()
	if err != nil {
		out.Faults = []SetFault{{Reason: ReasonUnreadable}}
		return out
	}
	// The one fixed subfolder of a name, opened through the held folder.
	subs := map[string]*fsx.Dir{".": dir}
	defer func() {
		for name, d := range subs {
			if name != "." && d != nil {
				d.Close()
			}
		}
	}()
	// Each folder is listed once, however many names are asked of it.
	listed := map[*fsx.Dir]map[string]bool{}
	open := func(name string) *fsx.Dir {
		d, seen := subs[name]
		if seen {
			return d
		}
		d, err := dir.OpenDir(name)
		reason := ""
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case errors.Is(err, fsx.ErrLink):
			reason = ReasonLink
		case err != nil:
			reason = openReason(err)
		default:
			if id, ierr := d.Identity(); ierr != nil || id.Dev != self.Dev {
				d.Close()
				d, reason = nil, ReasonProtected
			}
		}
		if reason != "" {
			out.Faults = append(out.Faults, SetFault{Rel: name, Reason: reason})
		}
		subs[name] = d
		return d
	}

	var sets [][]SetFile // one for each file of the table
	main := -1           // the set of the database that names the item
	for _, t := range p.Files {
		var suffixes []string
		if t.Database {
			suffixes = paths.SidecarSuffixes
		}
		var set []SetFile
		for _, s := range append(slices.Clone(suffixes), "") {
			name := t.Name + s
			d := open(filepath.Dir(name))
			if d == nil {
				continue
			}
			names := listed[d]
			if names == nil {
				names, _ = nameSet(d) // on an error lookBrowserName asks again and says why
				listed[d] = names
			}
			f, reason := lookBrowserName(d, names, self.Dev, uid, filepath.Base(name))
			if reason != "" {
				out.Faults = append(out.Faults, SetFault{Rel: name, Reason: reason})
			}
			if f == nil {
				continue
			}
			f.Rel, f.Database = name, t.Database && s == ""
			set = append(set, *f)
			if s == "" && main < 0 {
				main, out.Main = len(sets), name
			}
		}
		sets = append(sets, set)
	}
	if main >= 0 {
		sets = append(append(sets[:main:main], sets[main+1:]...), sets[main])
	}
	base := "."
	if out.Main != "" {
		base = filepath.Dir(out.Main)
	}
	for _, set := range sets {
		for _, f := range set {
			m, err := filepath.Rel(base, f.Rel)
			if err != nil || strings.HasPrefix(m, "..") {
				continue // a stray file beside no database of the item's folder
			}
			f.Member.Path = m
			if v := paths.CheckBrowserData(filepath.Join(home, rel, f.Rel), home); !v.Allowed {
				f.Refused = string(v.Reason)
			}
			out.Files = append(out.Files, f)
		}
	}
	// A journal matters only beside its database in this set: a stray one says
	// nothing about these files, and opening the browser would not remove it.
	for _, f := range out.Files {
		db, ok := strings.CutSuffix(f.Rel, "-journal")
		if ok && f.Member.Size > 0 && slices.ContainsFunc(out.Files, func(o SetFile) bool { return o.Rel == db }) {
			out.Hot = true
		}
	}
	return out
}

// MaxAppLists is the most lists of apps one item takes.
const MaxAppLists = 5000

// ReadRecentSet reads the lists of one kind that lie in the held folder dir
// now, in the order of their names. rel is that folder below home. No file is
// opened.
func ReadRecentSet(dir *fsx.Dir, home, rel string, kind paths.RecentKind, uid uint32) FileSet {
	var out FileSet
	self, err := dir.Identity()
	if err != nil {
		out.Faults = []SetFault{{Reason: ReasonUnreadable}}
		return out
	}
	names, err := dir.Names()
	if err != nil {
		out.Faults = []SetFault{{Reason: openReason(err)}}
		return out
	}
	names = slices.DeleteFunc(names, func(n string) bool {
		k, _, ok := paths.RecentAt(rel + "/" + n)
		return !ok || k != kind
	})
	slices.Sort(names)
	if len(names) > MaxAppLists {
		names, out.Capped = names[:MaxAppLists], true
	}
	// One reading of the protected lists serves the whole set: for each list anew it
	// took most of the time of the scan. Where it fails, each list is refused.
	checker, _ := paths.NewChecker()
	for _, name := range names {
		f, reason := lookListed(dir, self.Dev, uid, name)
		if reason != "" {
			out.Left = append(out.Left, SetFault{Rel: name, Reason: reason})
		}
		if f == nil {
			continue
		}
		f.Rel, f.Member.Path = name, name
		if v := checker.CheckRecentList(filepath.Join(home, rel, name), home); !v.Allowed {
			f.Refused = string(v.Reason)
		}
		if out.Main == "" {
			out.Main = name
		}
		out.Files = append(out.Files, *f)
	}
	return out
}
