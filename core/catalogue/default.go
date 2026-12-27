package catalogue

import (
	"fmt"
	"io/fs"
	"strings"
	"sync"

	"github.com/iRavenIO/preen/core/paths"
)

// photosSuffix is the folder name ending that paths treats as a Photos library.
const photosSuffix = "*.photoslibrary"

// DefaultOptions wires the catalogue to the protected-path rules of the paths
// package. The root it works against is the one paths uses. The protected
// lists are resolved once, at the first check: use the options for one load and
// do not keep them. Every item is checked anew when it is scanned.
func DefaultOptions() Options {
	checker := sync.OnceValues(paths.NewChecker)
	check := func(p string) paths.Verdict {
		c, err := checker()
		if err != nil {
			return paths.Check(p) // refuses, with its own reason
		}
		return c.Check(p)
	}
	return Options{
		LookupUser: systemLookup,
		Expand:     paths.Expand,
		CheckItem: func(p string) error {
			if v := check(p); !v.Allowed {
				return fmt.Errorf("refused: %s (%s)", v.Reason, v.Protected)
			}
			return nil
		},
		// Items sit below a wildcard pattern's prefix and each item is checked
		// again when scanned, so the prefix may be a folder that contains, or
		// is, a root-protected one.
		CheckParent: func(p string) error {
			v := check(p)
			switch {
			case v.Allowed:
				return nil
			case v.Reason == paths.ReasonRootEqual,
				v.Reason == paths.ReasonRootContains,
				v.Reason == paths.ReasonSubtreeContains:
				return nil
			}
			return fmt.Errorf("refused: %s (%s)", v.Reason, v.Protected)
		},
	}
}

// Default loads the built-in entries against the protected-path rules.
func Default() (*Catalogue, error) {
	sub, err := fs.Sub(builtinFS, entryFS)
	if err != nil {
		return nil, err
	}
	return loadDefault(sub)
}

// loadDefault is Default for any entry source.
func loadDefault(fsys fs.FS) (*Catalogue, error) {
	c, err := Load(fsys, DefaultOptions())
	if err != nil {
		return nil, err
	}
	subtree, root := paths.Protected()
	if err := checkAgainstLists(c.entries, subtree, root); err != nil {
		return nil, err
	}
	return c, nil
}

// checkAgainstLists is the static check: it reasons about everything a
// pattern could match, not only about the paths that exist today. A pattern
// fails when it can match a subtree-protected path, an ancestor of one or
// anything inside one, or a root-protected path or an ancestor of one.
func checkAgainstLists(entries []Entry, subtree, root []string) error {
	for _, e := range entries {
		for _, p := range e.Paths {
			// The home lists do not apply to an absolute path; the entries of
			// scope root were checked against the root lists when they loaded.
			if p.abs {
				continue
			}
			for _, s := range subtree {
				if canReach(p.comps, listComps(s), true) {
					return fmt.Errorf("%w: entry %q: %s can match %s, a subtree-protected path or a neighbour of it", ErrProtected, e.ID, p, s)
				}
			}
			for _, s := range root {
				if canReach(p.comps, listComps(s), false) {
					return fmt.Errorf("%w: entry %q: %s can match %s, a root-protected path or an ancestor of it", ErrProtected, e.ID, p, s)
				}
			}
			// A wildcard before the last component could step into a Photos
			// library, which paths treats as protected.
			last := len(p.comps) - 1
			for i, c := range p.comps {
				if !compIntersect(c, photosSuffix) {
					continue
				}
				if i < last || !strings.Contains(c, "*") {
					return fmt.Errorf("%w: entry %q: %s can match a Photos library", ErrProtected, e.ID, p)
				}
			}
		}
	}
	return nil
}

// listComps returns the components of a protected path after "~".
func listComps(s string) []string {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "~"), "/")
	if s == "" {
		return nil
	}
	return strings.Split(s, "/")
}

// canReach reports whether the pattern comps can match prot, a strict
// ancestor of prot, or (when inside is set) a path below prot. A protected
// path with fewer components than the pattern counts as "below" only if the
// pattern's leading components match it.
func canReach(pat, prot []string, inside bool) bool {
	n := len(pat)
	if len(prot) < n {
		if !inside {
			return false
		}
		n = len(prot)
	}
	for i := 0; i < n; i++ {
		if !globMatch(strings.ToLower(pat[i]), strings.ToLower(prot[i])) {
			return false
		}
	}
	return true
}
