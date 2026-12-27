//go:build preentest

package apps

import (
	"errors"
	"testing"
)

func TestKnownToLaunchServices(t *testing.T) {
	var asked []string
	known := map[string]bool{"com.example.lower": true, "com.example.exact": true}
	defer SetLaunchServicesForTest(func(id string) (bool, error) {
		asked = append(asked, id)
		return known[id], nil
	})()

	// As written, found at once: the lower-case form is not asked.
	asked = nil
	if k, err := KnownToLaunchServices("com.example.exact"); err != nil || !k {
		t.Errorf("exact: got (%v, %v), want (true, nil)", k, err)
	}
	if len(asked) != 1 {
		t.Errorf("asked %v, want one question", asked)
	}

	// Only the lower-case form is known: still known, and both were asked.
	asked = nil
	if k, err := KnownToLaunchServices("com.Example.Lower"); err != nil || !k {
		t.Errorf("lower-case form: got (%v, %v), want (true, nil)", k, err)
	}
	if len(asked) != 2 || asked[0] != "com.Example.Lower" || asked[1] != "com.example.lower" {
		t.Errorf("asked %v, want the id as written, then its lower-case form", asked)
	}

	// Neither form is known.
	if k, err := KnownToLaunchServices("com.example.nobody"); err != nil || k {
		t.Errorf("unknown: got (%v, %v), want (false, nil)", k, err)
	}
}

func TestKnownToLaunchServicesFailsClosed(t *testing.T) {
	boom := errors.New("cannot ask")
	restore := SetLaunchServicesForTest(func(id string) (bool, error) { return false, boom })
	if k, err := KnownToLaunchServices("com.example.app"); err == nil || k {
		t.Errorf("error: got (%v, %v), want (false, error)", k, err)
	}
	restore()

	// The first form fails, the second is found: found wins.
	defer SetLaunchServicesForTest(func(id string) (bool, error) {
		if id == "com.Example.App" {
			return false, boom
		}
		return true, nil
	})()
	if k, err := KnownToLaunchServices("com.Example.App"); err != nil || !k {
		t.Errorf("found after an error: got (%v, %v), want (true, nil)", k, err)
	}
}

func TestKnownToLaunchServicesFailureOfTheSecondFormIsAnError(t *testing.T) {
	boom := errors.New("cannot ask")
	defer SetLaunchServicesForTest(func(id string) (bool, error) {
		if id == "com.example.app" {
			return false, boom
		}
		return false, nil
	})()
	if k, err := KnownToLaunchServices("com.Example.App"); err == nil || k {
		t.Errorf("got (%v, %v), want (false, error): one form could not be asked", k, err)
	}
}

func TestKnownToLaunchServicesRefusesNonIDs(t *testing.T) {
	asked := 0
	defer SetLaunchServicesForTest(func(string) (bool, error) { asked++; return true, nil })()
	for _, id := range []string{"", "com.example\x00.app"} {
		if k, err := KnownToLaunchServices(id); err == nil || k {
			t.Errorf("%q: got (%v, %v), want (false, error)", id, k, err)
		}
	}
	if asked != 0 {
		t.Errorf("Launch Services was asked %d times for ids that are not ids", asked)
	}
}

func TestKnownToLaunchServicesDefaultKnowsNothingElse(t *testing.T) {
	defer SetLaunchServicesForTest(nil)()
	if k, err := KnownToLaunchServices("com.example.app"); err != nil || k {
		t.Errorf("default stub: got (%v, %v), want (false, nil)", k, err)
	}
}
