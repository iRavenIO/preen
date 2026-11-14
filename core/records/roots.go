package records

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

// ErrRoot marks a search folder that is refused. The error says why.
var ErrRoot = errors.New("records: search folder refused")

func refuseRoot(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRoot, fmt.Sprintf(format, args...))
}

// checkRoot vets a folder to be searched. It must be an absolute, clean path
// that is the home folder or inside it, that paths allows as it would an
// item (the home itself is the one exception), and that exists as a folder
// with no link in any component below the home.
func checkRoot(p string) error {
	if !filepath.IsAbs(p) {
		return refuseRoot("%q is not an absolute path", p)
	}
	if strings.IndexByte(p, 0) >= 0 || filepath.Clean(p) != p {
		return refuseRoot("%q is not a clean path (no ., .., doubled or trailing slash)", p)
	}
	home, err := paths.Expand("~")
	if err != nil {
		return refuseRoot("the home folder is unknown: %v", err)
	}
	// The home is spelled as paths spells it, so a folder is inside it when
	// the text says so; a path that only paths' name folding would put inside
	// is refused rather than guessed at.
	if p != home && !strings.HasPrefix(p, home+"/") {
		return refuseRoot("%s is not inside the home folder %s", p, home)
	}
	if p != home {
		// A folder that is, holds or sits above a protected one may be
		// searched: its items are checked one by one. A protected folder, or
		// one inside it, may not.
		if v := paths.Check(p); !v.Allowed {
			switch v.Reason {
			case paths.ReasonRootEqual, paths.ReasonRootContains, paths.ReasonSubtreeContains:
			default:
				if v.Protected != "" {
					return refuseRoot("%s is refused: %s (%s)", p, v.Reason, v.Protected)
				}
				return refuseRoot("%s is refused: %s", p, v.Reason)
			}
		}
		if !catalogue.FoundRootOK(strings.Split(p[len(home)+1:], "/")) {
			return refuseRoot("%s is in Library or Applications, in a tool's hidden folder, in an app bundle or in node_modules", p)
		}
	}
	// Look at every component below the home with lstat, so a link anywhere
	// on the way is seen as a link.
	cur := home
	if p != home {
		for _, c := range strings.Split(p[len(home)+1:], "/") {
			cur = filepath.Join(cur, c)
			if err := checkFolder(cur); err != nil {
				return err
			}
		}
		return nil
	}
	return checkFolder(cur)
}

// checkFolder says whether p is a folder and not a link.
func checkFolder(p string) error {
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return refuseRoot("%s does not exist", p)
		}
		return refuseRoot("%s cannot be read: %v", p, err)
	}
	switch uint32(st.Mode) & unix.S_IFMT {
	case unix.S_IFLNK:
		return refuseRoot("%s is a link", p)
	case unix.S_IFDIR:
		return nil
	}
	return refuseRoot("%s is not a folder", p)
}

// Roots returns the folders searched for one module, sorted. There are none
// until someone adds one.
func (s *Store) Roots(module string) ([]string, error) {
	if err := checkModule(module); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadLists(rootsName, true)
	if err != nil {
		return nil, err
	}
	out := append([]string{}, m[module]...)
	sort.Strings(out)
	return out, nil
}

// AddRoot adds a folder to the module's search folders after checking it. It
// reports false, and writes nothing, when the folder is already there.
func (s *Store) AddRoot(module, path string) (added bool, err error) {
	if err := checkModule(module); err != nil {
		return false, err
	}
	if !catalogue.FoundModules()[module] {
		return false, refuseRoot("module %q has nothing that is searched for in folders", module)
	}
	if err := checkRoot(path); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadLists(rootsName, true)
	if err != nil {
		return false, err
	}
	for _, p := range m[module] {
		if p == path {
			return false, nil
		}
	}
	m[module] = append(m[module], path)
	if err := s.saveLists(rootsName, m); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveRoot takes a folder off the module's search folders. The folder need
// not exist any more. It reports false, and writes nothing, when the folder
// is not there.
func (s *Store) RemoveRoot(module, path string) (removed bool, err error) {
	if err := checkModule(module); err != nil {
		return false, err
	}
	if !filepath.IsAbs(path) {
		return false, refuseRoot("%q is not an absolute path", path)
	}
	path = filepath.Clean(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadLists(rootsName, true)
	if err != nil {
		return false, err
	}
	kept := make([]string, 0, len(m[module]))
	for _, p := range m[module] {
		if p != path {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(m[module]) {
		return false, nil
	}
	m[module] = kept
	if err := s.saveLists(rootsName, m); err != nil {
		return false, err
	}
	return true, nil
}
