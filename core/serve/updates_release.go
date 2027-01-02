//go:build !preentest

package serve

import (
	"context"
	"os"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/trash"
	"github.com/iRavenIO/preen/core/updates"
)

// updatesSeam is empty in a release build: nothing stands in for the check or
// for an update.
type updatesSeam struct{}

// checkUpdates is the one place of serve that makes the client of the internet.
func (s *server) checkUpdates(ctx context.Context, home string, progress func(done, total int)) (updates.List, error) {
	return updates.Check(ctx, updates.New(), home, progress)
}

// updateTools gives what an update and its Sweep work with: the running apps,
// the Trash and the opening of an app of this Mac.
func (s *server) updateTools(home string, log memory.Logger, protected func(string) bool) (updateTools, error) {
	d, err := updates.NewDeps(home)
	mover := trash.Default()
	return updateTools{deps: d, trash: mover,
		replace: updates.NewReplaceDeps(executor.SystemApps(), log, mover, memory.ReopenApp, protected)}, err
}

// selfTools gives the real source and tools, and the team that signed this
// program.
func (s *server) selfTools() (selfTools, error) {
	return selfTools{web: updates.New(), team: func() (string, error) {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		f, err := codesig.New().Program(exe)
		return f.Team(), err
	}}, nil
}
