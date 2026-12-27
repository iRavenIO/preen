//go:build !preentest

package memory

import (
	"errors"
	"fmt"
	"sync"
)

// AppKit is what package memory asks of the system's application layer. The
// person's program passes in the real one (package memory/appkit); a program
// that does not, such as a root engine, gets answers that fail closed: no
// process is known as an application and no request is ever sent.
type AppKit interface {
	// Kind: 1 for a regular app, 0 for an accessory or background one, -1
	// when the system does not know the process as an application.
	Kind(pid int) int
	// Policy: 0 regular, 1 accessory, 2 background, -1 unknown.
	Policy(pid int) int
	// AskQuit asks the application with pid to quit (or force quit) after
	// checking that it is the process described. It returns 1 when the
	// system took the request, 0 when it did not, 2 when the application is
	// not the one described.
	AskQuit(pid int, force bool, bundle, exe string, sec, usec int64) int
	// Open opens the application bundle at the path again, without bringing
	// it to the front, after checking that its bundle id is id. It returns 1
	// when the app opened, 2 when the bundle at that path has another bundle
	// id (or none), 0 when it did not open.
	Open(bundle, id string) int
}

var (
	appKitMu sync.Mutex
	appKit   AppKit
)

// SetAppKit sets the application layer, once, at the start of the person's
// program (package memory/appkit calls it, from Install). It panics on nil and
// on a second call: both are mistakes in the program, not conditions to
// recover from, and a second layer set later would change who may ask an app
// to quit.
func SetAppKit(k AppKit) {
	if k == nil {
		panic("memory: SetAppKit with nil")
	}
	appKitMu.Lock()
	defer appKitMu.Unlock()
	if appKit != nil {
		panic("memory: SetAppKit called twice")
	}
	appKit = k
}

func currentAppKit() AppKit {
	appKitMu.Lock()
	defer appKitMu.Unlock()
	return appKit
}

// appKind asks the system whether pid is a regular app (one with a place in
// the Dock). known is false when the system does not know the process as an
// application.
func appKind(pid int) (regular, known bool) {
	k := currentAppKit()
	if k == nil {
		return false, false
	}
	switch k.Kind(pid) {
	case 1:
		return true, true
	case 0:
		return false, true
	}
	return false, false
}

// appPolicy asks the system what kind of application pid is: one of the
// policy constants.
func appPolicy(pid int) int {
	k := currentAppKit()
	if k == nil {
		return policyUnknown
	}
	switch k.Policy(pid) {
	case 0:
		return policyRegular
	case 1:
		return policyAccessory
	case 2:
		return policyBackground
	}
	return policyUnknown
}

// requestQuit asks the app of the main process t.PID to quit, or with force
// to be force quit. sent is false when the system took no request, for
// example because it knows no application with that pid. When the system's
// application is not the one described by t the request is not made and the
// error is ErrNotSame.
func requestQuit(t QuitTarget, force bool) (sent bool, err error) {
	if t.PID <= 1 {
		return false, fmt.Errorf("memory: refusing to ask process %d", t.PID)
	}
	k := currentAppKit()
	if k == nil {
		return false, errors.New("memory: no application layer in this program")
	}
	switch k.AskQuit(t.PID, force, t.BundlePath, t.Exe, t.Start.Unix(), int64(t.Start.Nanosecond()/1000)) {
	case 1:
		return true, nil
	case 2:
		return false, ErrNotSame
	}
	return false, nil
}

// openApp asks the system to open the bundle at the path. installed is false
// when this program has no application layer.
func openApp(bundle, id string) (result int, installed bool) {
	k := currentAppKit()
	if k == nil {
		return 0, false
	}
	return k.Open(bundle, id), true
}
