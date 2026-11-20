package perms

import (
	"path/filepath"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
)

// Where the person's privacy database is read from. Before macOS 27 it lies
// below the home folder. From macOS 27 the person's own tccd holds it open in a
// container that the system manages. The locator finds the place by the open
// files of that tccd; the path it gives is only a name to open, and the open
// checks every folder of the chain (design part 8, section 4.2).

// Places of the person's database, as a source reports them.
const (
	PlaceLegacy    = "legacy"
	PlaceContainer = "container"
)

const (
	// tccdPath is the one program that counts as the person's tccd. The
	// simulator carries a program of the same name at another path.
	tccdPath = "/System/Library/PrivateFrameworks/TCC.framework/Support/tccd"
	// containerRootPath is the folder below which each person's container lies.
	containerRootPath = "/private/var/containers/Data/ProtectedSystem"
	// dataVolumePath names the volume every folder of the chain must be on.
	dataVolumePath = "/System/Volumes/Data"
	// launchdPID is the parent of the person's tccd.
	launchdPID = 1
	// maxDatabaseBytes is the largest database the reader opens.
	maxDatabaseBytes = 64 << 20
	// firstContainerMajor is the first macOS version with the container.
	firstContainerMajor = 27
)

// containerParts are the folders below <UUID> down to the file.
var containerParts = []string{"Data", "Library", "Application Support", "com.apple.TCC"}

// found is a place that the locator named.
type found struct {
	place string
	uuid  string // for the container
}

// validUUID says whether s has the form 8-4-4-4-12 in upper-case hexadecimal.
func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

// containerUUID returns the UUID of a path of the new form, or "" when the path
// is not exactly that form.
func containerUUID(p string) string {
	prefix := containerRootPath + "/"
	if len(p) <= len(prefix) || p[:len(prefix)] != prefix {
		return ""
	}
	rest := p[len(prefix):]
	var parts []string
	start := 0
	for i := 0; i <= len(rest); i++ {
		if i == len(rest) || rest[i] == '/' {
			parts = append(parts, rest[start:i])
			start = i + 1
		}
	}
	want := len(containerParts) + 2
	if len(parts) != want || !validUUID(parts[0]) || parts[want-1] != tccFile {
		return ""
	}
	for i, c := range containerParts {
		if parts[i+1] != c {
			return ""
		}
	}
	return parts[0]
}

// legacyPaths are the names of the old form: the home as the engine names it
// and with its links resolved, since the system reports resolved paths.
func legacyPaths() ([]string, error) {
	home, err := paths.Expand("~")
	if err != nil {
		return nil, err
	}
	out := []string{filepath.Join(append([]string{home}, append(append([]string{}, tccParts...), tccFile)...)...)}
	if r, err := filepath.EvalSymlinks(home); err == nil && r != home {
		out = append(out, filepath.Join(append([]string{r}, append(append([]string{}, tccParts...), tccFile)...)...))
	}
	return out, nil
}

// locatePerson finds the place of the person's database. It returns a reason
// when it cannot name exactly one.
func locatePerson() (found, string) {
	procs, err := listProcesses()
	if err != nil {
		return found{}, ReasonNotFound
	}
	uid := realUID()
	var pid int
	n := 0
	for _, p := range procs {
		if p.UID == uid && p.PPID == launchdPID && p.Path == tccdPath {
			pid = p.PID
			n++
		}
	}
	switch {
	case n == 0:
		return found{}, ReasonNotFound
	case n > 1:
		return found{}, ReasonAmbiguous
	}
	files, err := listOpenFiles(pid)
	if err != nil {
		return found{}, ReasonNotFound
	}
	legacy, err := legacyPaths()
	if err != nil {
		return found{}, ReasonNoHome
	}
	seen := map[string]bool{}
	var hits []found
	for _, f := range files {
		if seen[f] {
			continue
		}
		seen[f] = true
		if id := containerUUID(f); id != "" {
			hits = append(hits, found{place: PlaceContainer, uuid: id})
			continue
		}
		for _, l := range legacy {
			if f == l {
				hits = append(hits, found{place: PlaceLegacy})
				break
			}
		}
	}
	switch len(hits) {
	case 0:
		return found{}, ReasonNotFound
	case 1:
		return hits[0], ""
	}
	return found{}, ReasonAmbiguous
}

// onDirectory checks one folder of the chain and opens it below cur. The folder
// is looked at with no follow, must be a folder, must belong to owner, must not
// be writable by the group or others, and must lie on dev; the handle is then
// checked to be the folder that was looked at.
//
// The folder is opened for search only. macOS keeps the folders of the
// container closed for reading, even to an app with Full Disk Access.
func onDirectory(cur *fsx.SearchDir, name string, owner uint32, dev uint64, tr *trace) (*fsx.SearchDir, string) {
	id, st, err := cur.Lstat(name)
	if err != nil {
		tr.note(name, err)
		return nil, mapOSError(err)
	}
	if reason := folderReason(id.Type, st, owner, dev); reason != "" {
		tr.note(name, nil)
		return nil, reason
	}
	next, err := cur.OpenDirSearch(name)
	if err != nil {
		tr.note(name, err)
		return nil, mapOSError(err)
	}
	got, err := next.Identity()
	if err != nil || got.Dev != id.Dev || got.Ino != id.Ino {
		next.Close()
		tr.note(name, err)
		return nil, ReasonChanged
	}
	return next, ""
}

func folderReason(typ uint32, st unix.Stat_t, owner uint32, dev uint64) string {
	switch typ {
	case unix.S_IFDIR:
	case unix.S_IFLNK:
		return ReasonLink
	default:
		return ReasonNotRegular
	}
	if st.Uid != owner {
		return ReasonWrongOwner
	}
	if st.Mode&0o022 != 0 {
		return ReasonWritableByOther
	}
	if uint64(uint32(st.Dev)) != dev {
		return ReasonOtherDevice
	}
	return ""
}

// openContainer opens the folder that holds TCC.db in the container of uuid,
// from the container folder down, by handles with no link anywhere.
func openContainer(uuid string, tr *trace) (*fsx.SearchDir, string) {
	base := containerRoot()
	if base == "" {
		return nil, ReasonNotFound
	}
	tr.uuid = uuid
	tr.path = filepath.Join(append(append([]string{base, uuid}, containerParts...), tccFile)...)
	rootName := filepath.Base(base)
	dev, err := dataDevice()
	if err != nil {
		return nil, ReasonOpenFailed
	}
	var bst unix.Stat_t
	if err := unix.Lstat(base, &bst); err != nil {
		tr.note(rootName, err)
		return nil, mapOSError(err)
	}
	typ := uint32(bst.Mode) & unix.S_IFMT
	if reason := folderReason(typ, bst, containerRootOwner(), dev); reason != "" {
		tr.note(rootName, nil)
		return nil, reason
	}
	cur, err := fsx.OpenRootSearch(base)
	if err != nil {
		tr.note(rootName, err)
		return nil, mapOSError(err)
	}
	if id, err := cur.Identity(); err != nil || id.Dev != uint64(uint32(bst.Dev)) || id.Ino != bst.Ino {
		cur.Close()
		tr.note(rootName, err)
		return nil, ReasonChanged
	}
	person := expectedOwner(PersonDB)
	for _, name := range append([]string{uuid}, containerParts...) {
		next, reason := onDirectory(cur, name, person, dev, tr)
		cur.Close()
		if reason != "" {
			return nil, reason
		}
		cur = next
	}
	return cur, ""
}
