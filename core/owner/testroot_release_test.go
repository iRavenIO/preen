//go:build !preentest

package owner

import (
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
)

// catalogueRoot does nothing in a release build: the catalogue uses the real
// home folder's name only to check paths, and touches nothing.
func catalogueRoot(t *testing.T) { t.Helper() }

// script writes an executable shell script into a fresh folder and vets it
// with Resolve, the only way to get a Binary.
func script(t *testing.T, body string) Binary {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "tool")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := Resolve(catalogue.Tool{ID: "fake", Binaries: []string{p}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
