//go:build !preentest

package main

import (
	"context"

	"github.com/iRavenIO/preen/core/updates"
)

// checkUpdates is the one place of the command line that makes the client of
// the internet.
func checkUpdates(ctx context.Context, home string) (updates.List, error) {
	return updates.Check(ctx, updates.New(), home, nil)
}
