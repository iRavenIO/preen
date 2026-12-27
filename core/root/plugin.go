package root

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
)

// A plug-in in /Library. The helper does not take the
// scan's word for it: what it checks here it checks from the folders it holds.

const appleIDPrefix = "com.apple."

// pluginProblem refuses a plug-in that is not one folder of root or of the
// person, that lies below a folder everybody can write, or that is Apple's. c is
// the held folder of the item and efd the item.
func pluginProblem(path string, c *chain, efd int, est *unix.Stat_t, person Person) *problem {
	if kindOf(est) != unix.S_IFDIR {
		return problemf(ReasonKind, "%s is not a folder, so it is not a plug-in", path)
	}
	if u := entryUID(est); u != 0 && u != person.UID() {
		return problemf(ReasonOwnerUnexpected, "%s belongs to user %d, and a plug-in is taken from root or from you only", path, u)
	}
	// The first step is the system root; the folders of the path come after it.
	for i := 1; i < len(c.steps); i++ {
		if c.steps[i].Mode&unix.S_IWOTH != 0 {
			return problemf(ReasonNotAllowed, "the folder %s can be written by everybody", c.names[i])
		}
	}
	root, err := paths.SystemRoot()
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		return problemf(ReasonSystemRoot, "%v", err)
	}
	// Apple's own is never moved. A signature of Apple is enough. A name of
	// Apple is enough too unless a valid Developer ID names another signer: a
	// broken, missing or ad-hoc signature names nobody, and an App Store
	// signature is what Apple's own apps from there carry as well.
	f, serr := bundleSigner().Bundle(filepath.Join(root, path))
	other := serr == nil && f.Valid && f.Kind == codesig.DeveloperID
	if serr == nil && f.Kind == codesig.Apple || !other && strings.HasPrefix(strings.ToLower(pluginID(efd)), appleIDPrefix) {
		return problemf(ReasonProtected, "%s is Apple's and is never moved", path)
	}
	return nil
}

// pluginID reads the identifier of Contents/Info.plist through the held folder,
// with no link followed. A missing or broken file gives "".
func pluginID(efd int) string {
	cfd, cst, err := openEntry(efd, "Contents")
	if err != nil {
		return ""
	}
	defer unix.Close(cfd)
	if kindOf(&cst) != unix.S_IFDIR {
		return ""
	}
	st, err := statEntry(cfd, "Info.plist")
	if err != nil {
		return ""
	}
	data, err := readEntry(cfd, "Info.plist", st, maxPlist)
	if err != nil {
		return ""
	}
	id, err := apps.ParseStringKey(data, "CFBundleIdentifier", "Info.plist")
	if err != nil {
		return ""
	}
	return id
}
