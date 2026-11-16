package root

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/records"
)

// The errors of making a person and of opening root's log place.
var (
	// ErrNoPerson means the person the engine is to act for could not be made:
	// there is none, or the user database does not vouch for them.
	ErrNoPerson = errors.New("root: no person to act for")
	// ErrNotAdmin means the person is not a member of the admin group.
	ErrNotAdmin = errors.New("root: the person is not an administrator")
	// ErrNeedsRoot means the engine is not running as root.
	ErrNeedsRoot = errors.New("root: this needs the engine to run as root")
	// ErrLogPlace means root's log folder cannot be trusted: a folder on the way
	// is not root's, or others can write to it.
	ErrLogPlace = errors.New("root: root's log folder cannot be trusted")
)

// FromSudo makes the person for the command line: the user that sudo ran the
// program for, named by SUDO_UID, checked against the user database. The
// person must be an ordinary account (a user id of at least 501, so never root
// or a system account), the user database must know the user id, and the home
// folder must sit directly under /Users, be a folder (not a link) and belong
// to that user. It needs the engine to run as root, which is what sudo makes
// it, and it is the only place below the command line that reads SUDO_UID.
//
// The helper does not call this: its person is made by FromPeer.
func FromSudo() (Person, error) {
	if !IsRoot() {
		return Person{}, fmt.Errorf("%w: use sudo", ErrNeedsRoot)
	}
	p, why := resolvePerson()
	if why != "" {
		return Person{}, fmt.Errorf("%w: %s", ErrNoPerson, why)
	}
	return p, nil
}

// FromPeer makes the person for the root helper: the user id comes from the
// system's description of the XPC peer (its effective user id), taken by the
// transport and never from a message. The checks are those of FromSudo from
// the user id on (one function, checkedPerson, runs both): an ordinary account,
// known to the user database, a home folder directly under /Users that is a
// folder of that user. It needs the engine to run as root. It never reads
// SUDO_UID, SUDO_USER or the audit user id: a helper started by launchd has
// none of them, and a client cannot set them.
func FromPeer(uid uint32) (Person, error) {
	if !IsRoot() {
		return Person{}, fmt.Errorf("%w: the helper runs as root", ErrNeedsRoot)
	}
	p, why := checkedPerson(uid, SourceHelper, nil)
	if why != "" {
		return Person{}, fmt.Errorf("%w: %s", ErrNoPerson, why)
	}
	return p, nil
}

// IsAdmin says whether the person is a member of the admin group. A person that
// was not made by a constructor, or a group database that cannot be read, is
// an error: the question fails closed.
func IsAdmin(p Person) (bool, error) {
	if !p.Valid() {
		return false, ErrNoPerson
	}
	ok, err := adminMember(p.UID(), p.GID())
	if err != nil {
		return false, err
	}
	return ok, nil
}

// OwnerAllowed says whether an item owned by uid is one the entry expects (see
// the catalogue's expected owners): the names must be in the user database, and
// "any" is root, the accounts of the system and the person, never another
// person's account.
func OwnerAllowed(names []string, uid uint32, p Person) bool {
	return ownerAllowed(names, uid, p)
}

// logOwner is the user every folder of root's log place must belong to.
func logOwner() uint32 { return stagingOwner() }

// rootLogPlace is the logical path of root's log folder, from root's home in
// the user database. macOS names that home "/var/root", through the link
// /var; the folders are opened by handles with no link, so the name is the
// one the link leads to.
func rootLogPlace() (place string, homeDepth int, err error) {
	home, err := rootHome()
	if err != nil {
		return "", 0, fmt.Errorf("%w: root's home cannot be looked up: %v", ErrLogPlace, err)
	}
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || strings.ContainsRune(home, 0) || home == "/" {
		return "", 0, fmt.Errorf("%w: root's home %q is not an absolute, clean path", ErrLogPlace, home)
	}
	if rest, ok := strings.CutPrefix(home, "/var/"); ok {
		home = "/private/var/" + rest
	}
	return home + "/Library/Application Support/preen", len(strings.Split(strings.Trim(home, "/"), "/")), nil
}

// OpenRootLog opens root's own operations log: the folder is at a fixed place,
// named by root's home in the user database, never by the environment or by
// the user that is running the engine. Every folder from the system root down
// to it must belong to root and must not be written by the group or others, no
// folder may be a link, and root's home must not be open to others at all, so
// that nothing below it can be reached by them (the folders between the home
// and the log folder are 0755 on a Mac as it ships); the log folder itself
// must be closed to the group and to others (mode 0700). A folder that is missing is made (0700) by the records package below
// a parent that was checked, and the whole way is checked again after it.
// Anything else refuses.
func OpenRootLog() (*records.Store, error) {
	if !IsRoot() {
		return nil, fmt.Errorf("%w: use sudo", ErrNeedsRoot)
	}
	place, homeDepth, err := rootLogPlace()
	if err != nil {
		return nil, err
	}
	phys, err := paths.SystemPath(place)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLogPlace, err)
	}
	if err := checkLogPlace(place, homeDepth, false); err != nil {
		return nil, err
	}
	st, err := records.Open(phys)
	if err != nil {
		return nil, fmt.Errorf("root: root's log folder cannot be opened: %w", err)
	}
	if err := checkLogPlace(place, homeDepth, true); err != nil {
		return nil, err
	}
	return st, nil
}

// checkLogPlace opens the folders of place by handles, from the system root,
// with no link, and checks each that exists. With whole set every folder must
// exist.
func checkLogPlace(place string, homeDepth int, whole bool) error {
	names := strings.Split(strings.Trim(place, "/"), "/")
	for n := len(names); n >= 0; n-- {
		dir := "/" + strings.Join(names[:n], "/")
		c, pr := openChain(dir)
		if pr != nil {
			if pr.reason == ReasonGone {
				continue
			}
			return fmt.Errorf("%w: %s", ErrLogPlace, pr.detail)
		}
		defer c.close()
		if n < homeDepth {
			return fmt.Errorf("%w: root's home is not there, and it is never made here", ErrLogPlace)
		}
		if whole && n != len(names) {
			return fmt.Errorf("%w: %s is not there", ErrLogPlace, place)
		}
		want := logOwner()
		for i, st := range c.steps {
			name := "/" + strings.Join(names[:min(i, len(names))], "/")
			mode := uint32(st.Mode) & 0o7777
			switch {
			case st.Uid != want:
				return fmt.Errorf("%w: %s belongs to user %d, not to root", ErrLogPlace, name, st.Uid)
			case mode&0o022 != 0:
				return fmt.Errorf("%w: %s can be written by the group or others (mode %o)", ErrLogPlace, name, mode)
			case i == homeDepth && mode&0o007 != 0:
				// Root's home shuts others out of everything below it. The
				// folders between it and the log folder are 0755 on a Mac as
				// it ships (Library/Application Support), which is fine as
				// long as nobody but root can write to them (checked above).
				return fmt.Errorf("%w: %s is open to others (mode %o)", ErrLogPlace, name, mode)
			case i == len(names) && mode&0o077 != 0:
				return fmt.Errorf("%w: %s is open to the group or others (mode %o); it must be 0700", ErrLogPlace, name, mode)
			}
		}
		return nil
	}
	return fmt.Errorf("%w: no folder of %s can be opened", ErrLogPlace, place)
}
