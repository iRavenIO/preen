//go:build !preentest

package memory

import (
	"os"
	"testing"
)

type nopKit struct{}

func (nopKit) Kind(int) int                                        { return -1 }
func (nopKit) Policy(int) int                                      { return -1 }
func (nopKit) AskQuit(int, bool, string, string, int64, int64) int { return 0 }
func (nopKit) Open(string, string) int                             { return 0 }

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s did not panic", name)
		}
	}()
	f()
}

// The application layer is set once: not to nil, and not twice.
func TestSetAppKitOnceAndNeverNil(t *testing.T) {
	appKitMu.Lock()
	prev := appKit
	appKit = nil
	appKitMu.Unlock()
	defer func() { appKitMu.Lock(); appKit = prev; appKitMu.Unlock() }()

	mustPanic(t, "SetAppKit(nil)", func() { SetAppKit(nil) })
	SetAppKit(nopKit{})
	mustPanic(t, "a second SetAppKit", func() { SetAppKit(nopKit{}) })
	if _, known := appKind(1); known {
		t.Error("the layer set once is not the one in use")
	}
}

// With no layer, nothing is known and no quit is sent: fail closed.
func TestNoAppKitFailsClosed(t *testing.T) {
	appKitMu.Lock()
	prev := appKit
	appKit = nil
	appKitMu.Unlock()
	defer func() { appKitMu.Lock(); appKit = prev; appKitMu.Unlock() }()
	if r, k := appKind(os.Getpid()); r || k {
		t.Error("appKind knows a process with no layer")
	}
	if appPolicy(os.Getpid()) != policyUnknown {
		t.Error("appPolicy knows a process with no layer")
	}
	if sent, err := requestQuit(QuitTarget{PID: os.Getpid()}, false); sent || err == nil {
		t.Errorf("requestQuit with no layer: %v %v", sent, err)
	}
}
