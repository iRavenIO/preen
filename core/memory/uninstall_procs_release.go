//go:build !preentest

package memory

import "gitlab.com/koushamad/preen/core/procs"

// procSnapshot reads the system-wide list of processes, every user's, as the
// executor's checks do.
func procSnapshot() (procs.Snap, error) { return procs.SnapshotAll() }
