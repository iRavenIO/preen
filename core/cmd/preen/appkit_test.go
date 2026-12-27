//go:build preentest

package main

import "testing"

// The system's application layer is installed for the person and never for
// root, so `sudo preen root` cannot ask an app to quit.
func TestAppKitIsNotInstalledForRoot(t *testing.T) {
	for _, tc := range []struct {
		euid int
		want bool
	}{{0, false}, {501, true}, {1, true}} {
		called := false
		installAppKit(tc.euid, func() { called = true })
		if called != tc.want {
			t.Errorf("euid %d: installed = %v, want %v", tc.euid, called, tc.want)
		}
	}
}
