package engine

import "github.com/iRavenIO/preen/core/runlock"

// Hold takes the lock between updates and everything else, alone for an update.
// It never waits.
func (e *Engine) Hold(alone bool) (func(), error) {
	return runlock.Take(e.lockDir, alone)
}
