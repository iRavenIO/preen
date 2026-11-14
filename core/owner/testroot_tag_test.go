//go:build preentest

package owner

import (
	"fmt"
	"sync/atomic"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"

	"gitlab.com/koushamad/preen/core/paths"
)

// catalogueRoot gives the built-in catalogue a home folder to check its paths
// against, as a test build has none of its own.
func catalogueRoot(t *testing.T) {
	t.Helper()
	if paths.TestRootSet() {
		return
	}
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
}

var scriptCount atomic.Int64

// script writes an executable shell script below the fake root (made on the
// first call of a test) and vets it with Resolve, the only way to get a Binary.
func script(t *testing.T, body string) Binary {
	t.Helper()
	if !paths.TestRootSet() {
		fakeRoot(t)
	}
	root, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("/tool%d", scriptCount.Add(1))
	put(t, root, name, 0o755, "#!/bin/sh\n"+body)
	b, err := Resolve(catalogue.Tool{ID: "fake", Binaries: []string{name}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
