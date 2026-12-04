package act

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

// stopProcs stops the programs of an item. For each one the pid, start time
// and path are read again right before each signal. SIGTERM comes first and
// SIGKILL only after the grace. A program that is still there ends the
// finding with stop-failed.
func stopProcs(ctx context.Context, it *Item) (Reason, string) {
	grace, afterKill, poll := waits()
	for _, pr := range it.Procs {
		info, err := lookup(pr.PID, true)
		if err != nil {
			return ReasonStopFailed, "A running program could not be read."
		}
		if gone(info, pr) {
			continue
		}
		if r, line := sameProc(info, pr, it); r != "" {
			return r, line
		}
		if err := sendSignal(pr.PID, unix.SIGTERM); err != nil {
			if err == unix.ESRCH {
				continue
			}
			return ReasonStopFailed, "The running program could not be asked to end."
		}
		if waitGone(ctx, pr, grace, poll) {
			continue
		}
		// It is still there: look again at who it is before the hard signal.
		info, err = lookup(pr.PID, true)
		if err != nil {
			return ReasonStopFailed, "A running program could not be read."
		}
		if gone(info, pr) {
			continue
		}
		if r, line := sameProc(info, pr, it); r != "" {
			return r, line
		}
		if err := sendSignal(pr.PID, unix.SIGKILL); err != nil && err != unix.ESRCH {
			return ReasonStopFailed, "The running program could not be forced to end."
		}
		if !waitGone(ctx, pr, afterKill, poll) {
			return ReasonStopFailed, "A running program did not end, so its file stays where it is."
		}
	}
	return "", ""
}

// gone says whether the process of pr is no longer there: it ended, or the
// pid belongs to a program that started later.
func gone(info ProcInfo, pr Proc) bool {
	return !info.Exists || info.Zombie
}

func sameProc(info ProcInfo, pr Proc, it *Item) (Reason, string) {
	if info.Start != pr.Start || info.Path != pr.Path {
		return ReasonChanged, "A running program is not the one that was scanned, so nothing was signalled."
	}
	if info.UID != personUID() {
		return ReasonNeedsHelper, "A program of another user runs it. The helper must stop it."
	}
	return procRefusal(info, pr, it.Path, it.Target)
}

// waitGone waits up to d for the process to end. A pid that now has another
// start time counts as ended: the original is gone.
func waitGone(ctx context.Context, pr Proc, d, poll time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		info, err := lookup(pr.PID, false)
		if err == nil && (!info.Exists || info.Zombie || info.Start != pr.Start) {
			return true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(poll)
	}
}
