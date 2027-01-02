package selfupdate

import (
	"context"
	"os"
	"testing"
)

// The release workflow runs this on the package it is about to publish: a
// package that an installed Preen would refuse is never published. It needs
// the signed and notarised package, so it is skipped elsewhere.
func TestThePublishedPackageIsTaken(t *testing.T) {
	pkg := os.Getenv("PREEN_RELEASE_PKG")
	if pkg == "" {
		t.Skip("PREEN_RELEASE_PKG is not set")
	}
	got, err := Check(context.Background(), Tools{}, pkg, t.TempDir(), os.Getenv("PREEN_RELEASE_TEAM"), "0.0.0")
	if err != nil || got != os.Getenv("PREEN_RELEASE_VERSION") {
		t.Fatalf("version %q, error %v", got, err)
	}
}
