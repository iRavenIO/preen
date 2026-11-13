//go:build preentest

package paths

import (
	"path/filepath"
	"sync"
)

var (
	rootMu        sync.Mutex
	overridden    bool
	overridePlain string
	overrideRes   string
)

func root() (plain, resolved string) {
	rootMu.Lock()
	defer rootMu.Unlock()
	if overridden {
		return overridePlain, overrideRes
	}
	// A test build never falls back to the real home: with no test root set
	// every path function fails closed.
	return "", ""
}

// SetRootForTest points the package at a fake home folder. It exists only
// in test builds. The returned function puts the previous root back.
func SetRootForTest(dir string) (restore func()) {
	dir = filepath.Clean(dir)
	res, err := filepath.EvalSymlinks(dir)
	if err != nil {
		res = dir
	}
	rootMu.Lock()
	prevO, prevP, prevR := overridden, overridePlain, overrideRes
	overridden, overridePlain, overrideRes = true, dir, res
	rootMu.Unlock()
	return func() {
		rootMu.Lock()
		overridden, overridePlain, overrideRes = prevO, prevP, prevR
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
