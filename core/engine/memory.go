package engine

import (
	"context"
	"errors"
	"fmt"

	"gitlab.com/koushamad/preen/core/memory"
)

// ErrUnknownRow means the snapshot has no row with the given key. The person
// looks again.
var ErrUnknownRow = errors.New("engine: the snapshot has no such row, look again")

// MemorySnapshot reads the memory figures and the consumers. The snapshot is
// kept by package memory, a few at a time and for a short while, so that a
// quit can name it by its id. It needs no special rights and changes nothing.
func (e *Engine) MemorySnapshot(ctx context.Context) (*memory.Snapshot, error) {
	return memory.Take(ctx)
}

// MemoryQuit asks the app of one row of a snapshot this engine took to quit,
// or with force to be quit by force. It never takes a pid: the row is named by
// the snapshot id and the row key. Every check is made by package memory,
// which also writes the lines of the operations log. memory.ErrNoSnapshot and
// ErrUnknownRow mean nothing was asked and no line was written; an error that
// wraps memory.ErrLog comes with the result.
func (e *Engine) MemoryQuit(ctx context.Context, snapshotID, row string, force bool) (memory.Result, error) {
	snap, ok := memory.Find(snapshotID)
	if !ok {
		return memory.Result{}, memory.ErrNoSnapshot
	}
	found := false
	for i := range snap.Rows {
		if snap.Rows[i].Key == row {
			found = true
			break
		}
	}
	if !found {
		return memory.Result{}, fmt.Errorf("%w: %q", ErrUnknownRow, row)
	}
	return memory.Quit(ctx, e.store, snapshotID, row, force)
}

// MemoryFree empties the file cache through package memory, which runs the
// system's tool only when the engine itself is root and refuses otherwise.
// The refusal is a result, not an error, and is written to the log.
func (e *Engine) MemoryFree(ctx context.Context) (memory.FreeResult, error) {
	return memory.Free(ctx, e.store)
}
