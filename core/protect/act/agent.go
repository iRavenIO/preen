package act

import (
	"context"

	"gitlab.com/koushamad/preen/core/startup"
)

// realTurnOff switches a launch agent of the person off through the Startup
// module: its own launchctl forms, the person's gui domain only. The agent is
// found in a fresh snapshot by its plist path.
func realTurnOff(ctx context.Context, log Logger, plist string, dry bool) (bool, string) {
	snap, err := startup.Take(ctx)
	if err != nil {
		return false, "The list of launch items could not be read."
	}
	for _, row := range snap.Rows {
		if row.Plist != plist {
			continue
		}
		res, err := startup.Disable(ctx, log, snap.ID, row.ID, dry)
		if err != nil {
			return false, "The Startup module refused: " + err.Error()
		}
		if res.State != startup.ResultDone {
			return false, res.Detail
		}
		return true, ""
	}
	return false, "The launch agent is not in the list of launch items."
}
