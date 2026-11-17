package apps

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
)

// The kind of item an app bundle is, shared by the scanner, the plan and the
// executor: the part value an item of a bundle carries and the rule id it is
// offered under. Nothing else may carry either.
const (
	PartBundle = "bundle"
	RuleBundle = "apps.bundle"
)

// PreenID is the bundle id of Preen's own app. It is never moved.
const PreenID = "dev.koushamad.preen"

// SameIdentity reports whether a and b name the same object: the same device,
// inode and kind, and the same birth time compared as instants.
func SameIdentity(a, b Identity) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Type == b.Type && a.Birth.Equal(b.Birth)
}

// HoldsEngine reports whether the executable exe lies inside the bundle, or is
// it, comparing as the file system does and in the written and the resolved
// spelling of the bundle. exe should already be resolved.
func HoldsEngine(bundle, exe string) bool {
	if exe == "" || !filepath.IsAbs(exe) {
		return false
	}
	forms := []string{bundle}
	if r, err := filepath.EvalSymlinks(bundle); err == nil && r != bundle {
		forms = append(forms, r)
	}
	for _, b := range forms {
		if r := paths.Relate(exe, b); r == paths.Equal || r == paths.Inside {
			return true
		}
	}
	return false
}

// BundleFacts is what InspectBundle found out about one bundle, right now.
type BundleFacts struct {
	// ID is the bundle id, empty when the bundle has a plist without one or
	// no plist at all.
	ID string
	// Identity is the bundle folder as its parent's handle sees it.
	Identity Identity
	// OwnerUID is the owner of the bundle folder, OwnedByUser whether that is
	// the current user, and ParentWritable whether the current user can write
	// the folder that holds the bundle.
	OwnerUID       uint32
	OwnedByUser    bool
	ParentWritable bool
	// SystemExtension and HasDaemon are as in App.
	SystemExtension bool
	HasDaemon       bool
	// Dev is the device of the bundle and ParentDev the device of the folder
	// that holds it.
	Dev       uint64
	ParentDev uint64
}

// InspectBundle looks at the bundle at path through handles, for the checks
// made again right before the bundle is moved. It resolves the links above
// the parent folder, opens the parent with no link allowed in any component of
// the resolved path, takes the bundle's identity and owner through that
// handle, opens the bundle through it with no link allowed, and reads its id,
// its system extension folder and its launch daemon folders. It uses the same
// user id and write-access seams as the index.
//
// Anything it cannot see for certain is an error and no answer: a link in the
// place of the bundle, a bundle that is not a folder, a plist or a folder that
// cannot be read, a handle that does not lead to the object the parent named.
// A bundle with no usable plist is not an error: its ID is empty.
func InspectBundle(path string) (BundleFacts, error) {
	return inspectBundle(path, currentUID(), parentWritable)
}

// InspectBundleAs is InspectBundle for an engine that runs as root and acts for
// the person s: OwnedByUser and ParentWritable say what the person could do (as
// for the index built by BuildAsRoot), never what the process's own user id
// could. The process's own user id is not read. The engine that runs as root
// calls this and never InspectBundle.
func InspectBundleAs(path string, s Subject) (BundleFacts, error) {
	if err := s.check(); err != nil {
		return BundleFacts{}, err
	}
	s.GIDs = append([]uint32(nil), s.GIDs...)
	b := &builder{subject: &s}
	return inspectBundle(path, b.uid(), b.writable)
}

func inspectBundle(path string, uid uint32, writable func(dir string) bool) (BundleFacts, error) {
	var f BundleFacts
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexByte(path, 0) >= 0 {
		return f, fmt.Errorf("apps: %q is not an absolute clean path", path)
	}
	name := filepath.Base(path)
	if !isAppName(name) || len(name) <= len(".app") {
		return f, fmt.Errorf("apps: %q is not a bundle name", name)
	}
	parentPath := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(parentPath)
	if err != nil {
		return f, err
	}
	parent, err := fsx.OpenRoot(resolved)
	if err != nil {
		return f, err
	}
	defer parent.Close()
	if got, err := parent.Path(); err != nil || got != resolved {
		return f, fmt.Errorf("apps: the parent folder of %s is not the folder it was resolved to", path)
	}
	pid, err := parent.Identity()
	if err != nil {
		return f, err
	}
	id, st, err := parent.Lstat(name)
	if err != nil {
		return f, err
	}
	if id.Type != unix.S_IFDIR {
		return f, fmt.Errorf("apps: %s is not a folder", path)
	}
	bd, err := parent.OpenDir(name)
	if err != nil {
		return f, err
	}
	defer bd.Close()
	// The handle must lead to the object the parent named.
	if got, err := bd.Identity(); err != nil || got.Dev != id.Dev || got.Ino != id.Ino || got.Type != id.Type {
		return f, fmt.Errorf("apps: %s changed while it was opened", path)
	}

	f.Identity, f.Dev, f.ParentDev = id, id.Dev, pid.Dev
	f.OwnerUID = st.Uid
	f.OwnedByUser = st.Uid == uid
	f.ParentWritable = writable(parentPath)

	info, err := ReadInfo(bd)
	switch {
	case err == nil:
		f.ID = info.ID
	case errors.Is(err, ErrNoPlist):
		wid, werr := wrapperID(bd, name[:len(name)-len(".app")])
		if werr != nil {
			return BundleFacts{}, werr
		}
		f.ID = wid
	default:
		return BundleFacts{}, err
	}

	contents, err := openChild(bd, "Contents")
	if err != nil {
		return BundleFacts{}, fmt.Errorf("Contents: %w", err)
	}
	if contents != nil {
		defer contents.Close()
		ext, err := hasEntries(contents, "Library", "SystemExtensions")
		if err != nil {
			return BundleFacts{}, err
		}
		daemons, err := hasEntries(contents, "Library", "LaunchDaemons")
		if err != nil {
			return BundleFacts{}, err
		}
		helpers, err := hasEntries(contents, "Library", "LaunchServices")
		if err != nil {
			return BundleFacts{}, err
		}
		f.SystemExtension, f.HasDaemon = ext, daemons || helpers
	}
	return f, nil
}

// hasEntries reports whether the folder at names below d holds an entry. A
// missing folder holds none; a link or an unreadable folder is an error.
func hasEntries(d *fsx.Dir, names ...string) (bool, error) {
	sub, err := openPath(d, names...)
	if err != nil {
		return false, fmt.Errorf("Contents/%s: %w", strings.Join(names, "/"), err)
	}
	if sub == nil {
		return false, nil
	}
	defer sub.Close()
	list, err := sub.Names()
	if err != nil {
		return false, fmt.Errorf("Contents/%s cannot be listed: %w", strings.Join(names, "/"), err)
	}
	return len(list) > 0, nil
}

// wrapperID reads the id of an iPhone or iPad app from Wrapper/<name>.app, the
// bundle with the outer's name first. It returns "" when there is none.
func wrapperID(bd *fsx.Dir, own string) (string, error) {
	w, err := openChild(bd, "Wrapper")
	if err != nil {
		return "", fmt.Errorf("Wrapper: %w", err)
	}
	if w == nil {
		return "", nil
	}
	defer w.Close()
	names, err := w.Names()
	if err != nil {
		return "", fmt.Errorf("Wrapper cannot be listed: %w", err)
	}
	var cand []string
	for _, n := range names {
		if isAppName(n) {
			cand = append(cand, n)
		}
	}
	sort.SliceStable(cand, func(i, j int) bool {
		return strings.EqualFold(cand[i], own+".app") && !strings.EqualFold(cand[j], own+".app")
	})
	for _, n := range cand {
		in, err := openChild(w, n)
		if err != nil {
			return "", fmt.Errorf("Wrapper/%s: %w", n, err)
		}
		if in == nil {
			continue
		}
		got, err := ReadInfo(in)
		in.Close()
		switch {
		case err == nil && got.ID != "":
			return got.ID, nil
		case err != nil && !errors.Is(err, ErrNoPlist):
			return "", fmt.Errorf("Wrapper/%s: %w", n, err)
		}
	}
	return "", nil
}
