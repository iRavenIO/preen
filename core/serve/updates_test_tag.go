//go:build preentest

package serve

import (
	"context"
	"errors"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/updates"
)

// updatesSeam holds the stand-ins of a test build.
type updatesSeam struct {
	toolsStandIn   func(home string, log memory.Logger, protected func(string) bool) (updateTools, error)
	selfStandIn    func() selfTools
	updatesStandIn func(ctx context.Context, home string, progress func(done, total int)) (updates.List, error)
}

// checkUpdates never makes a real client in a test build: a test cannot reach
// the internet.
func (s *server) checkUpdates(ctx context.Context, home string, progress func(done, total int)) (updates.List, error) {
	if s.updatesStandIn == nil {
		return updates.List{}, errors.New("no stand-in for the check of updates")
	}
	return s.updatesStandIn(ctx, home, progress)
}

// updateTools never gives the real apps, Trash or client in a test build.
func (s *server) updateTools(home string, log memory.Logger, protected func(string) bool) (updateTools, error) {
	if s.toolsStandIn == nil {
		return updateTools{}, errors.New("no stand-in for an update")
	}
	return s.toolsStandIn(home, log, protected)
}

// selfTools never gives the real source or tools in a test build.
func (s *server) selfTools() (selfTools, error) {
	if s.selfStandIn == nil {
		return selfTools{}, errors.New("no stand-in for the update of Preen")
	}
	return s.selfStandIn(), nil
}
