package memory

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/fsx"
)

// maxPrograms is the most program names kept for one app. An app with more is
// not bounded by names at all, and the caller leaves Programs empty.
const maxPrograms = 256

// ErrTooManyPrograms: the app has more programs than maxPrograms.
var ErrTooManyPrograms = errors.New("memory: the app has too many programs to list by name")

// maxLaunchPlist is the most of a launch plist that is read.
const maxLaunchPlist = 1 << 20

// ProgramsOf lists the file names of the programs of the app, so that a
// process whose path cannot be read can still be told from the app by its name.
// It reads through handles, with no link followed and nothing written:
//
//   - the files of Contents/MacOS of the bundle;
//   - the files of Contents/Library/LaunchServices, the helper programs the bundle
//     carries;
//   - the programs that the launch plists of Contents/Library/LaunchDaemons and
//     Contents/Library/LaunchAgents declare, by their file names;
//   - the file name of every part that is a file.
//
// The names are sorted and have no repeat. A folder that is missing gives
// nothing; one that cannot be read, a link where a folder should be, and more
// than 256 names are errors, and the caller then leaves Programs empty, which
// is the strict side.
func ProgramsOf(a UninstallApp) ([]string, error) {
	if err := a.valid(); err != nil {
		return nil, err
	}
	set := map[string]bool{}
	add := func(name string) error {
		if name == "" || name == "." || name == "/" {
			return nil
		}
		set[name] = true
		if len(set) > maxPrograms {
			return ErrTooManyPrograms
		}
		return nil
	}
	resolved, err := filepath.EvalSymlinks(a.BundlePath)
	if err != nil {
		return nil, err
	}
	root, err := fsx.OpenRoot(resolved)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	contents, err := openBelow(root, "Contents")
	if err != nil {
		return nil, err
	}
	if contents != nil {
		defer contents.Close()
		if err := namesIn(contents, []string{"MacOS"}, add); err != nil {
			return nil, err
		}
		if err := namesIn(contents, []string{"Library", "LaunchServices"}, add); err != nil {
			return nil, err
		}
		for _, kind := range []string{"LaunchDaemons", "LaunchAgents"} {
			if err := plistPrograms(contents, []string{"Library", kind}, add); err != nil {
				return nil, err
			}
		}
	}
	for _, part := range a.Parts {
		if err := partFile(part, add); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}

// WithPrograms returns the app with Programs filled from its bundle. If they
// cannot be read the app is returned as it was, with Programs empty, and the
// error says why.
func (a UninstallApp) WithPrograms() (UninstallApp, error) {
	names, err := ProgramsOf(a)
	if err != nil {
		return a, err
	}
	a.Programs = names
	return a, nil
}

// openBelow opens one folder below d, with no link followed. A folder that is
// not there is nil with no error.
func openBelow(d *fsx.Dir, name string) (*fsx.Dir, error) {
	sub, err := d.OpenDir(name)
	switch {
	case err == nil:
		return sub, nil
	case errors.Is(err, unix.ENOENT):
		return nil, nil
	}
	return nil, fmt.Errorf("memory: %s cannot be opened: %w", name, err)
}

// walk opens the chain of folders below d. The last handle is nil when a
// folder on the way is missing; the caller closes it.
func walk(d *fsx.Dir, chain []string) (*fsx.Dir, error) {
	cur := d
	for i, name := range chain {
		next, err := openBelow(cur, name)
		if cur != d {
			cur.Close()
		}
		if err != nil || next == nil {
			return nil, err
		}
		cur = next
		_ = i
	}
	return cur, nil
}

// namesIn gives the names of the regular files of the folder at chain below d.
func namesIn(d *fsx.Dir, chain []string, add func(string) error) error {
	dir, err := walk(d, chain)
	if err != nil || dir == nil {
		return err
	}
	defer dir.Close()
	list, err := dir.List()
	if err != nil {
		return err
	}
	for _, e := range list {
		if e.Type == unix.S_IFREG {
			if err := add(e.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// plistPrograms gives the file names of the programs that the launch plists in
// the folder at chain below d declare.
func plistPrograms(d *fsx.Dir, chain []string, add func(string) error) error {
	dir, err := walk(d, chain)
	if err != nil || dir == nil {
		return err
	}
	defer dir.Close()
	list, err := dir.List()
	if err != nil {
		return err
	}
	for _, e := range list {
		if e.Type != unix.S_IFREG || !strings.HasSuffix(strings.ToLower(e.Name), ".plist") {
			continue
		}
		f, err := dir.OpenFile(e.Name)
		if err != nil {
			return err
		}
		data, rerr := io.ReadAll(io.LimitReader(f, maxLaunchPlist+1))
		f.Close()
		if rerr != nil || len(data) > maxLaunchPlist {
			return fmt.Errorf("memory: a launch plist of the bundle cannot be read in full")
		}
		progs, perr := apps.ParsePrograms(data, e.Name)
		if perr != nil {
			return perr
		}
		for _, p := range progs {
			if err := add(filepath.Base(p)); err != nil {
				return err
			}
		}
	}
	return nil
}

// partFile adds the file name of a part that is a file. The part is looked at
// through the handle of its folder, with no link followed.
func partFile(part string, add func(string) error) error {
	folder, err := filepath.EvalSymlinks(filepath.Dir(part))
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	d, err := fsx.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer d.Close()
	id, _, err := d.Lstat(filepath.Base(part))
	switch {
	case err != nil && errors.Is(err, unix.ENOENT):
		return nil
	case err != nil:
		return err
	case id.Type == unix.S_IFREG:
		return add(filepath.Base(part))
	}
	return nil
}
