//go:build preentest

package apps

import (
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/paths"
)

// confined says whether a path lies inside the fake home or the fake system
// root. A test build reads nothing else: a link whose target is outside both
// makes the index incomplete instead of being read, so a test cannot reach the
// real disk through a link.
func confined(p string) bool {
	p = filepath.Clean(p)
	var bases []string
	if h, err := paths.Expand("~"); err == nil {
		bases = append(bases, h)
	}
	if r, err := paths.SystemRoot(); err == nil {
		bases = append(bases, r)
	}
	for _, b := range bases {
		for _, base := range []string{b, resolved(b)} {
			if base != "" && (p == base || strings.HasPrefix(p, base+"/")) {
				return true
			}
		}
	}
	return false
}

func resolved(p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return r
}
