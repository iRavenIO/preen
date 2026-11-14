//go:build preentest

package root

import (
	"context"
	"errors"
	"sync"

	"golang.org/x/sys/unix"
)

var (
	seamMu     sync.Mutex
	euidStub   = uint32(501)
	ruidStub   = uint32(501)
	sudoStub   *string
	personStub func(uid uint32) (Person, error)
	volStub    func(role string, dev uint64) uint64
	giveStub   func(efd int, uid, gid uint32) (int, error)
	beforeStub func()
	bootStub   func(ctx context.Context, label string) (int, string, error)
	loadedStub func(ctx context.Context, label string) (bool, string, error)
	procStub   func() ([]string, int, error)
	statHook   func(name string)
	openHook   func(name string)
	movedHook  func(name string)
)

// In a test build none of the real answers is ever asked for. With no stub
// set, the engine is not root, nobody is named by sudo, the user database
// knows nobody, nothing can be given away and launchctl cannot be reached, so
// every caller fails closed.

func effectiveUID() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	return euidStub
}

func realUID() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	return ruidStub
}

func sudoUID() (string, bool) {
	seamMu.Lock()
	defer seamMu.Unlock()
	if sudoStub == nil {
		return "", false
	}
	return *sudoStub, true
}

func lookupPerson(uid uint32) (Person, error) {
	seamMu.Lock()
	f := personStub
	seamMu.Unlock()
	if f == nil {
		return Person{}, errors.New("root: no user database in a test build")
	}
	return f(uid)
}

func volumeID(role string, st *unix.Stat_t) uint64 {
	seamMu.Lock()
	f := volStub
	seamMu.Unlock()
	dev := uint64(uint32(st.Dev))
	if f == nil {
		return dev
	}
	return f(role, dev)
}

func giveToPerson(efd int, uid, gid uint32) (int, error) {
	seamMu.Lock()
	f := giveStub
	seamMu.Unlock()
	if f == nil {
		return 0, errors.New("root: nothing can be given away in a test build")
	}
	return f(efd, uid, gid)
}

func beforeMove() {
	seamMu.Lock()
	f := beforeStub
	seamMu.Unlock()
	if f != nil {
		f()
	}
}

func callHook(h *func(string), name string) {
	seamMu.Lock()
	f := *h
	seamMu.Unlock()
	if f != nil {
		f(name)
	}
}

func afterEntryStat(name string) { callHook(&statHook, name) }

func afterEntryOpen(name string) { callHook(&openHook, name) }

func afterItemMoved(name string) { callHook(&movedHook, name) }

func runningExes() ([]string, int, error) {
	seamMu.Lock()
	f := procStub
	seamMu.Unlock()
	if f == nil {
		return nil, 0, errors.New("root: no process list in a test build")
	}
	return f()
}

func launchctlBootout(ctx context.Context, label string) (int, string, error) {
	seamMu.Lock()
	f := bootStub
	seamMu.Unlock()
	if f == nil {
		return -1, "", errors.New("root: launchctl cannot be run in a test build")
	}
	return f(ctx, label)
}

func launchctlLoaded(ctx context.Context, label string) (bool, string, error) {
	seamMu.Lock()
	f := loadedStub
	seamMu.Unlock()
	if f == nil {
		return false, "", errors.New("root: launchctl cannot be asked in a test build")
	}
	return f(ctx, label)
}

// SetEffectiveUIDForTest sets the user the engine runs as; 0 is root. It
// exists only in test builds. The returned function puts the previous one
// back. The default is 501.
func SetEffectiveUIDForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := euidStub
	euidStub = uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); euidStub = prev; seamMu.Unlock() }
}

// SetRealUIDForTest sets the user that started the engine, which a dry run
// without root acts for. The default is 501.
func SetRealUIDForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := ruidStub
	ruidStub = uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); ruidStub = prev; seamMu.Unlock() }
}

// SetSudoUIDForTest sets the text of SUDO_UID. With set false the variable is
// absent.
func SetSudoUIDForTest(value string, set bool) (restore func()) {
	seamMu.Lock()
	prev := sudoStub
	if set {
		v := value
		sudoStub = &v
	} else {
		sudoStub = nil
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); sudoStub = prev; seamMu.Unlock() }
}

// SetPersonLookupForTest sets the user database lookup.
func SetPersonLookupForTest(f func(uid uint32) (Person, error)) (restore func()) {
	seamMu.Lock()
	prev := personStub
	personStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); personStub = prev; seamMu.Unlock() }
}

// SetVolumeForTest changes the volume figure of the folder that holds an item
// (role "source") or of the person's Trash (role "trash"), so that a test can
// make them differ. It gets the real device number and returns the one to use.
func SetVolumeForTest(f func(role string, dev uint64) uint64) (restore func()) {
	seamMu.Lock()
	prev := volStub
	volStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); volStub = prev; seamMu.Unlock() }
}

// SetGiveForTest sets the step that hands a moved item over to the person. It
// gets the handle of the item, and returns how many entries it left.
func SetGiveForTest(f func(efd int, uid, gid uint32) (left int, err error)) (restore func()) {
	seamMu.Lock()
	prev := giveStub
	giveStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); giveStub = prev; seamMu.Unlock() }
}

// SetBeforeMoveForTest sets a function that runs after the checks of an item
// and before its identity is checked again for the move: the test changes the
// item there to see that the second check holds.
func SetBeforeMoveForTest(f func()) (restore func()) {
	seamMu.Lock()
	prev := beforeStub
	beforeStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); beforeStub = prev; seamMu.Unlock() }
}

// SetLaunchctlForTest sets the two launchctl steps: whether a service is
// loaded and the path of the plist it was loaded from, and stopping one (exit
// status, end of stderr, error). No test build ever runs launchctl.
func SetLaunchctlForTest(loaded func(ctx context.Context, label string) (bool, string, error),
	bootout func(ctx context.Context, label string) (exit int, tail string, err error)) (restore func()) {
	seamMu.Lock()
	pl, pb := loadedStub, bootStub
	loadedStub, bootStub = loaded, bootout
	seamMu.Unlock()
	return func() { seamMu.Lock(); loadedStub, bootStub = pl, pb; seamMu.Unlock() }
}

// SetProcessesForTest sets the list of the executables that every process of
// every user runs, and how many processes could not be inspected.
func SetProcessesForTest(f func() (exes []string, unreadable int, err error)) (restore func()) {
	seamMu.Lock()
	prev := procStub
	procStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); procStub = prev; seamMu.Unlock() }
}

// SetGiveHooksForTest sets the three moments of giving an item away: afterStat
// runs after a child's name was described and before it is opened, afterOpen
// after the child was opened and before it is given, and afterMoved after the
// item was renamed into the Trash (with its name there) and before it is
// given. A nil function is not called. The test changes names there, to see
// that what is given is what was opened.
func SetGiveHooksForTest(afterStat, afterOpen, afterMoved func(name string)) (restore func()) {
	seamMu.Lock()
	ps, po, pm := statHook, openHook, movedHook
	statHook, openHook, movedHook = afterStat, afterOpen, afterMoved
	seamMu.Unlock()
	return func() { seamMu.Lock(); statHook, openHook, movedHook = ps, po, pm; seamMu.Unlock() }
}
