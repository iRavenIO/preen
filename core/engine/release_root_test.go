//go:build !preentest

package engine

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

// The release build of the root engine refuses an ordinary user, and it has no
// seam: the hooks leave every one empty. The tests run as an ordinary user.
func TestReleaseRootEngineRefusesAnOrdinaryUserAndHasNoSeams(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the test needs an ordinary user")
	}
	if e, err := NewRoot(); !errors.Is(err, ErrNotRoot) || e != nil {
		t.Errorf("NewRoot() = %v, %v, want ErrNotRoot", e, err)
	}
	var s rootSeams
	rootHookSeams(&s)
	if !reflect.DeepEqual(s, rootSeams{}) {
		t.Errorf("the release hooks filled a root seam: %+v", s)
	}
}
