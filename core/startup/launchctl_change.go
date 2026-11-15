package startup

import (
	"errors"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/launchd"
)

// This is the one file of the package that names the forms of launchctl that
// change state. There are four, and each works on the person's own domain,
// gui/<the engine's own user id>, and on nothing else: the system domain does
// not appear in this file at all. Each argument list is built from a checked
// label, the engine's own user id and a plist path that the engine itself
// found and checked, and the runner checks the whole list again right before
// it starts launchctl.

// The verbs. They are named here and nowhere else.
const (
	verbDisable   = "disable"
	verbEnable    = "enable"
	verbBootout   = "bootout"
	verbBootstrap = "bootstrap"
)

// changeForm is one of the four forms.
type changeForm int

const (
	changeDisable changeForm = iota
	changeEnable
	changeBootout
	changeBootstrap
)

// maxPlistArg bounds the path of the plist in a bootstrap.
const maxPlistArg = 1024

// plistArgOK says whether path may stand as the plist of a bootstrap: an
// absolute, clean path of at most 1024 bytes with no control byte, named
// *.plist, not hidden, and lying directly in the person's launch agents folder
// or in the folder of the agents of all users.
func plistArgOK(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > maxPlistArg {
		return false
	}
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 || path[i] == 0x7f {
			return false
		}
	}
	name := filepath.Base(path)
	if strings.HasPrefix(name, ".") || !hasSuffixFold(name, ".plist") {
		return false
	}
	user, all, _, err := launchFolders()
	if err != nil {
		return false
	}
	dir := filepath.Dir(path)
	return dir == filepath.Clean(user) || dir == filepath.Clean(all)
}

// changeArgs builds the argument list of one form. The label passes the label
// rule of the root engine. A bootstrap takes the plist path only after
// plistArgOK.
func changeArgs(f changeForm, uid uint32, label, plist string) ([]string, error) {
	switch f {
	case changeDisable, changeEnable, changeBootout:
		if err := launchd.ValidLabel(label); err != nil {
			return nil, err
		}
		verb := map[changeForm]string{changeDisable: verbDisable, changeEnable: verbEnable, changeBootout: verbBootout}[f]
		return []string{verb, guiDomain(uid) + "/" + label}, nil
	case changeBootstrap:
		if !plistArgOK(plist) {
			return nil, errors.New("startup: the plist is not one that may be loaded")
		}
		return []string{verbBootstrap, guiDomain(uid), plist}, nil
	}
	return nil, errors.New("startup: unknown launchctl form")
}

// vetChangeArgs says whether args is exactly one of the four forms, for the
// engine's own user id. The runner asks it right before it starts launchctl,
// so no other argument list can run whatever the caller built.
func vetChangeArgs(args []string) error {
	bad := errors.New("startup: this argument list is not one of the forms that change a login item")
	own := guiDomain(ownUID())
	switch len(args) {
	case 2:
		switch args[0] {
		case verbDisable, verbEnable, verbBootout:
			rest, ok := strings.CutPrefix(args[1], own+"/")
			if ok && launchd.ValidLabel(rest) == nil {
				return nil
			}
		}
	case 3:
		if args[0] == verbBootstrap && args[1] == own && plistArgOK(args[2]) {
			return nil
		}
	}
	return bad
}
