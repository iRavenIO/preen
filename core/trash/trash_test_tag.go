//go:build preentest

package trash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gitlab.com/koushamad/preen/core/paths"
)

// fake is the test-build mover. It renames an item into <home>/.Trash and
// refuses anything outside the fake home and the fake system root, so a test
// binary cannot reach the real Trash or the real /Applications. A rename by
// path is allowed here and nowhere else.
//
// With no fake home set, nothing is moved. With the fake system root set too,
// an item below it is moved as well, into the fake home's Trash; with no fake
// system root set only the fake home is accepted, as it was before the system
// root existed.
type fake struct{}

// Default returns the stand-in mover.
func Default() Mover { return fake{} }

func (fake) Move(absPath string) (string, error) { return fakeMove(absPath) }

// fakeMove is the move both stand-ins share.
func fakeMove(absPath string) (string, error) {
	if !paths.TestRootSet() {
		return "", errors.New("trash: no test root is set")
	}
	root, err := paths.Expand("~")
	if err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	resRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	if !filepath.IsAbs(absPath) || filepath.Clean(absPath) != absPath || strings.IndexByte(absPath, 0) >= 0 {
		return "", fmt.Errorf("trash: not a clean absolute path: %q", absPath)
	}
	// The parent is resolved, the item itself is not: a link is moved as a link.
	parent, err := filepath.EvalSymlinks(filepath.Dir(absPath))
	if err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	name := filepath.Base(absPath)
	src := filepath.Join(parent, name)
	trashDir := filepath.Join(resRoot, ".Trash")
	// The fake home is always allowed. The fake system root is allowed only
	// when it is set, and the two never overlap (the paths package panics
	// when a test tries it).
	allowed := []string{resRoot}
	if paths.SystemRootSet() {
		sys, err := paths.SystemRoot()
		if err != nil {
			return "", fmt.Errorf("trash: %w", err)
		}
		resSys, err := filepath.EvalSymlinks(sys)
		if err != nil {
			return "", fmt.Errorf("trash: %w", err)
		}
		allowed = append(allowed, resSys)
	}
	inside := false
	for _, root := range allowed {
		if strings.HasPrefix(src, root+"/") {
			inside = true
		}
	}
	if !inside {
		return "", fmt.Errorf("trash: %s is outside the test roots", absPath)
	}
	if src == trashDir || strings.HasPrefix(src, trashDir+"/") {
		return "", errors.New("trash: item is already in the Trash")
	}
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	if fi, err := os.Lstat(trashDir); err != nil || !fi.IsDir() {
		return "", errors.New("trash: the Trash is not a folder")
	}
	dst := filepath.Join(trashDir, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(dst); os.IsNotExist(err) {
			break
		}
		dst = filepath.Join(trashDir, fmt.Sprintf("%s %d", name, i))
	}
	if err := os.Rename(src, dst); err != nil {
		return "", fmt.Errorf("trash: %w", err)
	}
	return dst, nil
}

// RecycleMode is what the stand-in recycler does when asked.
type RecycleMode int

const (
	// RecycleSucceed moves the item like the stand-in mover does.
	RecycleSucceed RecycleMode = iota
	// RecycleFail moves nothing and fails with the message set.
	RecycleFail
	// RecycleTimeout moves nothing and fails as an answer that did not come.
	RecycleTimeout
	// RecycleMoveThenFail moves the item and then fails with the message set,
	// as a system that moved the app and then reported an error.
	RecycleMoveThenFail
	// RecycleMoveThenTimeout moves the item and then reports that no answer came,
	// as a person who answers the dialog after the wait ended.
	RecycleMoveThenTimeout
	// RecycleMoveNoPlace moves the item and reports no place in the Trash.
	RecycleMoveNoPlace
)

// fakeRecycler is the test-build recycler. It has the root limits of the
// stand-in mover: the fake home and the fake system root only. It records every
// path it was asked about.
type fakeRecycler struct {
	mu    sync.Mutex
	mode  RecycleMode
	msg   string
	asked []string
}

var recycler = &fakeRecycler{}

// DefaultRecycler returns the stand-in recycler. It is one value for the whole
// test binary, so that a test can set it and read what it was asked. Package
// recycle returns it as its Default in a test build; a release build has no
// DefaultRecycler here, because the system recycler lives in package recycle.
func DefaultRecycler() Recycler { return recycler }

// SetRecycleForTest sets what the stand-in recycler does, clears the record of
// what it was asked, and returns the function that puts both back.
func SetRecycleForTest(mode RecycleMode, msg string) (restore func()) {
	recycler.mu.Lock()
	defer recycler.mu.Unlock()
	oldMode, oldMsg, oldAsked := recycler.mode, recycler.msg, recycler.asked
	recycler.mode, recycler.msg, recycler.asked = mode, msg, nil
	return func() {
		recycler.mu.Lock()
		defer recycler.mu.Unlock()
		recycler.mode, recycler.msg, recycler.asked = oldMode, oldMsg, oldAsked
	}
}

// RecycledForTest returns the paths the stand-in recycler was asked about, in
// order, whatever it answered.
func RecycledForTest() []string {
	recycler.mu.Lock()
	defer recycler.mu.Unlock()
	return append([]string(nil), recycler.asked...)
}

func (f *fakeRecycler) Recycle(absPath string) (string, error) {
	f.mu.Lock()
	f.asked = append(f.asked, absPath)
	mode, msg := f.mode, f.msg
	f.mu.Unlock()
	if v := paths.CheckBundle(absPath); !v.Allowed {
		return "", fmt.Errorf("trash: not an app bundle that may be moved: %s", v.Reason)
	}
	switch mode {
	case RecycleFail:
		return "", errors.New(msg)
	case RecycleTimeout:
		return "", ErrRecycleTimeout
	case RecycleMoveThenFail, RecycleMoveThenTimeout, RecycleMoveNoPlace:
		if _, err := fakeMove(absPath); err != nil {
			return "", err
		}
		switch mode {
		case RecycleMoveThenFail:
			return "", errors.New(msg)
		case RecycleMoveThenTimeout:
			return "", ErrRecycleTimeout
		}
		return "", ErrRecycleNoPlace
	}
	return fakeMove(absPath)
}
