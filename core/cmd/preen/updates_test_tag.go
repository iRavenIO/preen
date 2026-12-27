//go:build preentest

package main

import (
	"context"
	"errors"

	"github.com/iRavenIO/preen/core/updates"
)

// updatesStandIn stands in for the check in a test build, which never makes a
// real client.
var updatesStandIn func(ctx context.Context, home string) (updates.List, error)

func checkUpdates(ctx context.Context, home string) (updates.List, error) {
	if updatesStandIn == nil {
		return updates.List{}, errors.New("no stand-in for the check of updates")
	}
	return updatesStandIn(ctx, home)
}
