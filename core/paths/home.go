// Package paths decides which paths the engine may touch. It is a safety
// package: when anything is unclear, a path is refused.
package paths

import (
	"errors"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
)

var (
	homeOnce     sync.Once
	homePlain    string
	homeResolved string
)

// lookupHome asks the user database for the home folder. It never reads
// the environment: a process must not be able to move the root by
// setting a variable.
func lookupHome() string {
	u, err := user.Current()
	if err != nil || !filepath.IsAbs(u.HomeDir) {
		return ""
	}
	return filepath.Clean(u.HomeDir)
}

func loadHome() {
	homeOnce.Do(func() {
		homePlain = lookupHome()
		if homePlain == "" {
			return
		}
		r, err := filepath.EvalSymlinks(homePlain)
		if err != nil {
			// Fail closed: with no trustworthy resolved form there is no home.
			homePlain = ""
			return
		}
		homeResolved = r
	})
}

// Home returns the current user's home folder from the user database,
// or "" if it cannot be determined. It is resolved once.
func Home() string {
	loadHome()
	return homePlain
}

// Expand turns "~" or "~/x" into an absolute path under the root. It
// refuses any other form and any ".." component.
func Expand(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return "", errors.New("paths: path must be ~ or start with ~/: " + p)
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/")
	for _, c := range strings.Split(rest, "/") {
		if c == ".." {
			return "", errors.New("paths: path has a .. component: " + p)
		}
	}
	plain, _ := root()
	if plain == "" {
		return "", errors.New("paths: home folder unknown")
	}
	if rest == "" {
		return plain, nil
	}
	return filepath.Join(plain, rest), nil
}
