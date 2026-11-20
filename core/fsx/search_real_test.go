//go:build !preentest

package fsx

import (
	"errors"
	"os"
	"testing"
)

// The one test of this package that looks at the real Mac, and the one that
// is not behind the preentest tag. It only opens a folder for search and asks
// for its identity: nothing is listed, read, written or changed. On a Mac
// without the folder it skips.
func TestRealProtectedSystemOpensForSearch(t *testing.T) {
	const path = "/private/var/containers/Data/ProtectedSystem"
	d, err := OpenRootSearch(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("this Mac has no " + path)
	}
	if err != nil {
		t.Fatalf("the folder does not open for search: %v", err)
	}
	defer d.Close()
	id, err := d.Identity()
	if err != nil {
		t.Fatal(err)
	}
	if id.Type == 0 || id.Ino == 0 {
		t.Errorf("identity %+v", id)
	}
}
