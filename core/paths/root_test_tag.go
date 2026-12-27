//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	rootMu        sync.Mutex
	overridden    bool
	overridePlain string
	overrideRes   string

	sysOverridden    bool
	sysOverridePlain string
	sysOverrideRes   string
)

func root() (plain, resolved string) {
	rootMu.Lock()
	defer rootMu.Unlock()
	if overridden {
		if overlapLocked() {
			return "", ""
		}
		return overridePlain, overrideRes
	}
	// A test build never falls back to the real home: with no test root set
	// every path function fails closed.
	return "", ""
}

// sysRoot returns the fake system root and its resolved form. With none
// set it returns empty strings, so every caller fails closed.
func sysRoot() (plain, resolved string) {
	rootMu.Lock()
	defer rootMu.Unlock()
	if sysOverridden {
		if overlapLocked() {
			return "", ""
		}
		return sysOverridePlain, sysOverrideRes
	}
	return "", ""
}

// overlapLocked reports whether the fake home and the fake system root
// overlap now. It is asked on every read, so a bad pair that arose in any
// order (a restore that brings an old home back, say) fails closed: both
// readers answer empty while it lasts. The caller holds rootMu.
func overlapLocked() bool {
	return overridden && sysOverridden &&
		overlap(overridePlain, overrideRes, sysOverridePlain, sysOverrideRes)
}

// overlap reports whether two folders are the same, or one lies inside the
// other, in any mix of their plain and resolved spellings.
func overlap(a1, a2, b1, b2 string) bool {
	for _, a := range []string{a1, a2} {
		for _, b := range []string{b1, b2} {
			if a != "" && b != "" && Relate(a, b) != None {
				return true
			}
		}
	}
	return false
}

// SetRootForTest points the package at a fake home folder. It exists only
// in test builds. The returned function puts the previous root back. It
// panics when the folder equals, contains or lies inside the fake system
// root, because the two must never overlap, and for a relative path.
func SetRootForTest(dir string) (restore func()) {
	if !filepath.IsAbs(dir) {
		panic("paths: the fake home must be an absolute path: " + dir)
	}
	dir = filepath.Clean(dir)
	res, err := filepath.EvalSymlinks(dir)
	if err != nil {
		res = dir
	}
	rootMu.Lock()
	defer rootMu.Unlock()
	if sysOverridden && overlap(dir, res, sysOverridePlain, sysOverrideRes) {
		panic("paths: the fake home overlaps the fake system root: " + dir)
	}
	prevO, prevP, prevR := overridden, overridePlain, overrideRes
	overridden, overridePlain, overrideRes = true, dir, res
	return func() {
		rootMu.Lock()
		overridden, overridePlain, overrideRes = prevO, prevP, prevR
		rootMu.Unlock()
	}
}

// SetSystemRootForTest points the package at a fake system root, the
// folder that stands in for "/" when the app folders are tested. It exists
// only in test builds. The returned function puts the previous one back.
// It panics for a folder that is not absolute, not clean, "/", not an
// existing folder, or that equals, contains or lies inside the fake home
// (plain or link-resolved), whichever of the two was set first. The fake
// system root is never inside the fake home.
func SetSystemRootForTest(dir string) (restore func()) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.IndexByte(dir, 0) >= 0 {
		panic("paths: the fake system root must be absolute and clean: " + dir)
	}
	if dir == "/" {
		panic("paths: the fake system root must not be /")
	}
	res, err := filepath.EvalSymlinks(dir)
	if err != nil {
		panic("paths: the fake system root cannot be resolved: " + err.Error())
	}
	if fi, err := os.Stat(res); err != nil || !fi.IsDir() {
		panic("paths: the fake system root is not a folder: " + dir)
	}
	if res == "/" {
		panic("paths: the fake system root must not resolve to /: " + dir)
	}
	rootMu.Lock()
	defer rootMu.Unlock()
	if overridden && overlap(dir, res, overridePlain, overrideRes) {
		panic("paths: the fake system root overlaps the fake home: " + dir)
	}
	prevO, prevP, prevR := sysOverridden, sysOverridePlain, sysOverrideRes
	sysOverridden, sysOverridePlain, sysOverrideRes = true, dir, res
	return func() {
		rootMu.Lock()
		sysOverridden, sysOverridePlain, sysOverrideRes = prevO, prevP, prevR
		rootMu.Unlock()
	}
}

// TestRootSet reports whether SetRootForTest is in effect. Code that moves
// things in test builds uses it to refuse to work against the real home.
func TestRootSet() bool {
	rootMu.Lock()
	defer rootMu.Unlock()
	return overridden
}

// SystemRootSet reports whether SetSystemRootForTest is in effect.
func SystemRootSet() bool {
	rootMu.Lock()
	defer rootMu.Unlock()
	return sysOverridden
}

// RestrictedFunc reports whether the system's restricted flag (System
// Integrity Protection) is set on the entry at the logical path, a path as
// macOS names it such as "/usr/bin". A path that does not exist is not
// restricted. It is the seam of the root checker, and exists in test builds
// only: a release build reads the flag from the file system and nothing can
// replace that.
type RestrictedFunc func(logical string) (bool, error)

// NewRootCheckerWith is NewRootChecker with the restricted check replaced. A
// nil function means the real one.
func NewRootCheckerWith(restricted RestrictedFunc) (*RootChecker, error) {
	root, err := SystemRoot()
	if err != nil {
		return nil, err
	}
	return newRootChecker(rootPlaces, rootProtectedList, root, restricted)
}
