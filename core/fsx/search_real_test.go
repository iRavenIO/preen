//go:build !preentest

package fsx

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// It only opens a folder for search and asks for its identity: nothing is
// listed, read, written or changed. It skips on a Mac without the folder, and
// where the system also refuses a plain search open of it.
func TestRealProtectedSystemOpensForSearch(t *testing.T) {
	const path = "/private/var/containers/Data/ProtectedSystem"
	d, err := OpenRootSearch(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("this Mac has no " + path)
	}
	if errors.Is(err, os.ErrPermission) {
		// Skip only when the refusal is the system's: a plain search open
		// that succeeds means OpenRootSearch asks for more than search.
		fd, plain := unix.Open(path, unix.O_SEARCH|unix.O_CLOEXEC, 0)
		if errors.Is(plain, os.ErrPermission) {
			t.Skip("this process may not search the folder")
		}
		if plain == nil {
			unix.Close(fd)
		}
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
