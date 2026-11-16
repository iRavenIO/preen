//go:build !preentest

package trash

import "testing"

// A release build uses the system's mover, never a stand-in.
func TestReleaseUsesTheSystem(t *testing.T) {
	if _, ok := Default().(system); !ok {
		t.Errorf("Default() is %T, want the system mover", Default())
	}
}
