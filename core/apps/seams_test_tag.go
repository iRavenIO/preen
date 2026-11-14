//go:build preentest

package apps

import (
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

var (
	seamMu      sync.Mutex
	lsStub      func(id string) (bool, error)
	openStub    func(path string) (time.Time, bool)
	runStub     func() ([]string, bool, error)
	runUIDStub  func(uids []uint32) ([]string, bool, error)
	runAllStub  func() ([]string, bool, error)
	writeStub   func(dir string) bool
	uidOverride *uint32
)

// launchServices is the test stand-in for Launch Services. By default it knows
// Finder, the id the index probes, and nothing else. A test build never asks
// the real one.
func launchServices(id string) (bool, error) {
	seamMu.Lock()
	f := lsStub
	seamMu.Unlock()
	if f == nil {
		return id == probeID, nil
	}
	return f(id)
}

// runningIDs is the test stand-in for the process list. By default no program
// runs and the list is complete.
func runningIDs() ([]string, bool, error) {
	seamMu.Lock()
	f := runStub
	seamMu.Unlock()
	if f == nil {
		return nil, true, nil
	}
	return f()
}

// runningIDsFor is the test stand-in for the process list of given users.
// With no stub of its own it answers as runningIDs does, so a test that set
// only that one still works.
func runningIDsFor(uids []uint32) ([]string, bool, error) {
	seamMu.Lock()
	f := runUIDStub
	seamMu.Unlock()
	if f == nil {
		return runningIDs()
	}
	return f(uids)
}

// SetRunningIDsForUsersForTest replaces the list of running programs' bundle
// ids for given users, and shows which users were asked for. It exists only
// in test builds. The returned function puts the previous one back.
func SetRunningIDsForUsersForTest(f func(uids []uint32) (ids []string, complete bool, err error)) (restore func()) {
	seamMu.Lock()
	prev := runUIDStub
	runUIDStub = f
	seamMu.Unlock()
	return func() {
		seamMu.Lock()
		runUIDStub = prev
		seamMu.Unlock()
	}
}

// runningIDsAll is the test stand-in for the process list of every user.
// With no stub of its own it answers as runningIDs does.
func runningIDsAll() ([]string, bool, error) {
	seamMu.Lock()
	f := runAllStub
	seamMu.Unlock()
	if f == nil {
		return runningIDs()
	}
	return f()
}

// SetRunningIDsForEveryoneForTest replaces the list of the bundle ids that
// the programs of every user run. It exists only in test builds. The returned
// function puts the previous one back.
func SetRunningIDsForEveryoneForTest(f func() (ids []string, complete bool, err error)) (restore func()) {
	seamMu.Lock()
	prev := runAllStub
	runAllStub = f
	seamMu.Unlock()
	return func() {
		seamMu.Lock()
		runAllStub = prev
		seamMu.Unlock()
	}
}

// currentUID is the user id that ownership is measured against.
func currentUID() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	if uidOverride != nil {
		return *uidOverride
	}
	return uint32(os.Getuid())
}

// parentWritable says whether the folder can be written by the current user.
// With a stub set, the stub decides. With a user id set by SetUIDForTest, the
// folder's own mode bits are read for that user (owner bits for the owner,
// otherwise the bits for others), so that a test can make a folder that is
// unwritable for "someone else" without being root. Otherwise the system is
// asked.
func parentWritable(dir string) bool {
	seamMu.Lock()
	f, uid := writeStub, uidOverride
	seamMu.Unlock()
	if f != nil {
		return f(dir)
	}
	if uid != nil {
		var st unix.Stat_t
		if unix.Stat(dir, &st) != nil {
			return false
		}
		if st.Uid == *uid {
			return st.Mode&0o200 != 0
		}
		return st.Mode&0o002 != 0
	}
	return unix.Access(dir, unix.W_OK) == nil
}

// lastOpened is the test stand-in for Spotlight. By default it knows nothing.
func lastOpened(path string) (time.Time, bool) {
	seamMu.Lock()
	f := openStub
	seamMu.Unlock()
	if f == nil {
		return time.Time{}, false
	}
	return f(path)
}

// SetLaunchServicesForTest replaces the Launch Services lookup. It exists
// only in test builds. The returned function puts the previous one back.
func SetLaunchServicesForTest(f func(id string) (bool, error)) (restore func()) {
	seamMu.Lock()
	prev := lsStub
	lsStub = f
	seamMu.Unlock()
	return func() {
		seamMu.Lock()
		lsStub = prev
		seamMu.Unlock()
	}
}

// SetLastOpenedForTest replaces the last-opened lookup. It exists only in
// test builds. The returned function puts the previous one back.
func SetLastOpenedForTest(f func(path string) (time.Time, bool)) (restore func()) {
	seamMu.Lock()
	prev := openStub
	openStub = f
	seamMu.Unlock()
	return func() {
		seamMu.Lock()
		openStub = prev
		seamMu.Unlock()
	}
}

// SetRunningIDsForTest replaces the list of running programs' bundle ids. It
// exists only in test builds. The returned function puts the previous one
// back.
func SetRunningIDsForTest(f func() (ids []string, complete bool, err error)) (restore func()) {
	seamMu.Lock()
	prev := runStub
	runStub = f
	seamMu.Unlock()
	return func() {
		seamMu.Lock()
		runStub = prev
		seamMu.Unlock()
	}
}

// SetUIDForTest sets the user id that ownership and folder write access are
// measured against. It exists only in test builds. The returned function puts
// the previous setting back.
func SetUIDForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := uidOverride
	uidOverride = &uid
	seamMu.Unlock()
	return func() {
		seamMu.Lock()
		uidOverride = prev
		seamMu.Unlock()
	}
}

// SetWritableForTest replaces the check whether a folder can be written. It
// exists only in test builds. The returned function puts the previous one
// back.
func SetWritableForTest(f func(dir string) bool) (restore func()) {
	seamMu.Lock()
	prev := writeStub
	writeStub = f
	seamMu.Unlock()
	return func() {
		seamMu.Lock()
		writeStub = prev
		seamMu.Unlock()
	}
}
