package runlock

import (
	"errors"
	"testing"
)

func TestAnUpdateAndAChangeExcludeEachOther(t *testing.T) {
	dir := t.TempDir()
	clean, err := Take(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Take(dir, false)
	if err != nil {
		t.Fatal("two cleans share the lock:", err)
	}
	if _, err := Take(dir, true); !errors.Is(err, ErrHeld) {
		t.Fatal("an update during a clean:", err)
	}
	clean()
	second()
	update, err := Take(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Take(dir, false); !errors.Is(err, ErrHeld) {
		t.Fatal("a clean during an update:", err)
	}
	// Closing the file, as the end of a process does, lets it go.
	update()
	if after, err := Take(dir, false); err != nil {
		t.Fatal(err)
	} else {
		after()
	}
}
