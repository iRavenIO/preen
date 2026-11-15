package engine

import (
	"context"
	"errors"
	"fmt"

	"gitlab.com/koushamad/preen/core/startup"
)

// ErrUnknownSnapshot means the engine holds no startup list with the given id:
// it was never taken here, or it is too old. The person looks again.
var ErrUnknownSnapshot = errors.New("engine: no such startup list, look again")

// ErrBadStartupAction means the action is not one of the three of StartupChange.
var ErrBadStartupAction = errors.New("engine: the action is not disable, enable or remove")

// The actions of StartupChange.
const (
	StartupDisable = "disable"
	StartupEnable  = "enable"
	StartupRemove  = "remove"
)

// StartupSnapshot reads the list of startup items. The list is kept by package
// startup, a few at a time and for a short while, so that a change can name it
// by its id. It needs no special rights and changes nothing.
func (e *Engine) StartupSnapshot(ctx context.Context) (*startup.Snapshot, error) {
	return startup.Take(ctx)
}

// StartupChange acts on one row of a list this engine took: it switches the
// item off, switches it on, or moves its plist to the Trash. It never takes a
// path, a label or a domain: the row is named by the id of the list and the id
// of the row. Every check is made by package startup, which also writes the
// lines of the operations log. With dryRun it makes the checks and changes
// nothing, and writes no line.
//
// ErrUnknownSnapshot, ErrUnknownRow and ErrBadStartupAction mean that nothing
// was asked and no line was written. An error that wraps startup.ErrLog comes
// with the result.
func (e *Engine) StartupChange(ctx context.Context, snapshotID, row, action string, dryRun bool) (startup.Result, error) {
	var act func(context.Context, startup.Logger, string, string, bool) (startup.Result, error)
	switch action {
	case StartupDisable:
		act = startup.Disable
	case StartupEnable:
		act = startup.Enable
	case StartupRemove:
		act = startup.Remove
	default:
		return startup.Result{}, fmt.Errorf("%w: %q", ErrBadStartupAction, action)
	}
	snap, ok := startup.Find(snapshotID)
	if !ok {
		return startup.Result{}, ErrUnknownSnapshot
	}
	found := false
	for i := range snap.Rows {
		if snap.Rows[i].ID == row {
			found = true
			break
		}
	}
	if !found {
		return startup.Result{}, fmt.Errorf("%w: %q", ErrUnknownRow, row)
	}
	return act(ctx, e.store, snapshotID, row, dryRun)
}

// StartupVisible says whether the engine announces the startup module to the
// app. A release build never does, until the module is released; a test build
// does when a test says so.
func (e *Engine) StartupVisible() bool { return startupVisible() }
