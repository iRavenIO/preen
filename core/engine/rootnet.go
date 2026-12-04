package engine

import (
	"context"

	"gitlab.com/koushamad/preen/core/netview"
	"gitlab.com/koushamad/preen/core/root"
)

// NetSnapshot reads the connections of every process on the Mac for the
// person (phase 3, section 9). It takes no path, pid or filter from anyone,
// takes no lock of a run (it changes nothing) and leaves countries, host names
// and notes to the engine that shows the list.
func (e *RootEngine) NetSnapshot(ctx context.Context, p root.Person) (netview.Report, error) {
	if err := e.authorize(p); err != nil {
		return netview.Report{}, err
	}
	return netview.TakeAll(ctx, netview.DefaultSource())
}
