package memory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/records"
)

// purgeBinary is the one command Free ever runs: the system's own tool that
// empties the file cache. It is named here and nowhere else.
const purgeBinary = "/usr/sbin/purge"

// The reasons that come with the outcome of a Free, besides the ones shared
// with a quit (busy, cancelled, log-failed).
const (
	ReasonNeedsRoot     = "needs-root"     // the engine is not root
	ReasonToolUntrusted = "tool-untrusted" // purge or a folder above it failed the checks
	ReasonNoIdentity    = "no-identity"    // the engine could not read who it runs as
	ReasonRunError      = "run-error"      // the command could not be started or waited for
	ReasonTimeout       = "timeout"        // the command ran out of time and was stopped
	ReasonExitStatus    = "exit-status"    // the command ended with a non-zero status
)

// ErrPurgeTimeout is what the run seam returns when its own time limit ended
// the command. A caller's own deadline or cancel is returned as the context's
// error instead, so the two are told apart.
var ErrPurgeTimeout = errors.New("memory: the command ran out of time")

// How long Free runs purge at most, and how long it waits after the command
// before it reads the figures again. Variables so that tests can shorten them.
var (
	purgeTimeout = 60 * time.Second
	freePause    = time.Second
)

// FreeResult is what became of one Free. Before and After are the memory
// figures around the command, read through the same seam as a snapshot; they
// are nil when they could not be read or no command was run. Nothing is
// computed from them: whoever shows the result decides what to say. Exit is
// the exit status of the command, and -1 when it did not run or was ended by
// a signal.
type FreeResult struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	Exit   int    `json:"exit"`
	Before *Stats `json:"before,omitempty"`
	After  *Stats `json:"after,omitempty"`
}

// StateDone is the outcome of a Free whose command ran and ended with status
// 0. The other outcomes are StateRefused and StateFailed.
const StateDone = "done"

// FreeLogger takes the lines of one Free. *records.Store is one.
type FreeLogger interface {
	AppendFree(records.FreeRecord) error
}

// fileMeta is what the checks of the command need to know about one path,
// read without following a link.
type fileMeta struct {
	Mode fs.FileMode
	UID  uint32
}

// freeMu guards freeBusy: one Free at a time.
var (
	freeMu   sync.Mutex
	freeBusy bool
)

// Free empties the system's file cache by running /usr/sbin/purge. It does
// so only when the engine itself is root: the person is asked for the right
// by whoever starts the engine, never by Free. The command is run by its
// absolute path, after the file and every folder above it were found owned
// by root and closed to everyone else, with a fixed environment, no
// arguments and a timeout.
//
// A "asked" line is written before the command is run and an outcome line
// after, and a refusal leaves one line. If the first cannot be written
// nothing is run. An error means no command was run, or, when it wraps
// ErrLog, that a line could not be written: with the Result when the
// command did not run because of it (failed, log-failed) or when only the
// outcome line is missing.
func Free(ctx context.Context, l FreeLogger) (FreeResult, error) {
	if l == nil {
		return FreeResult{}, errors.New("memory: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return FreeResult{}, err
	}
	freeMu.Lock()
	if freeBusy {
		freeMu.Unlock()
		return freeOnce(l, FreeResult{State: StateRefused, Reason: ReasonBusy, Exit: -1,
			Detail: "another free up is under way"})
	}
	freeBusy = true
	freeMu.Unlock()
	defer func() { freeMu.Lock(); freeBusy = false; freeMu.Unlock() }()

	res := FreeResult{Exit: -1}
	me, err := selfIdentity()
	if err != nil {
		res.State, res.Reason, res.Detail = StateFailed, ReasonNoIdentity, err.Error()
		return freeOnce(l, res)
	}
	if me.EUID != 0 {
		res.State, res.Reason = StateRefused, ReasonNeedsRoot
		res.Detail = "emptying the file cache needs the engine to run as root"
		return freeOnce(l, res)
	}
	if why := vetPurge(); why != "" {
		res.State, res.Reason, res.Detail = StateFailed, ReasonToolUntrusted, why
		return freeOnce(l, res)
	}

	if before, err := readStats(); err == nil {
		res.Before = &before
	}
	if err := writeFree(l, records.FreeAsked, res); err != nil {
		res.State, res.Reason = StateFailed, ReasonLogFailed
		res.Detail = "the operations log could not be written, so nothing was run: " + err.Error()
		return res, fmt.Errorf("%w: %v", ErrLog, err)
	}

	exit, tail, runErr := runPurge(ctx)
	res.Exit = exit
	// The figures settle a moment after the command ended. The pause ends
	// early when the caller stops waiting.
	t := time.NewTimer(freePause)
	select {
	case <-ctx.Done():
		t.Stop()
	case <-t.C:
	}
	if after, err := readStats(); err == nil {
		res.After = &after
	}
	switch {
	case errors.Is(runErr, ErrPurgeTimeout) && ctx.Err() == nil:
		// Our own limit, with the caller still waiting.
		res.State, res.Reason = StateFailed, ReasonTimeout
		res.Detail = "the command was stopped after it ran out of time"
	case errors.Is(runErr, ErrPurgeTimeout) || errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded):
		res.State, res.Reason = StateFailed, ReasonCancelled
		res.Detail = "the caller stopped waiting; the command was stopped"
	case runErr != nil:
		res.State, res.Reason, res.Detail = StateFailed, ReasonRunError, runErr.Error()
	case exit != 0:
		res.State, res.Reason = StateFailed, ReasonExitStatus
		res.Detail = fmt.Sprintf("the command ended with status %d", exit)
		if exit < 0 {
			res.Detail = "the command was ended from outside before it finished"
		}
	default:
		res.State = StateDone
	}
	if tail != "" && res.State != StateDone {
		res.Detail += ": " + tail
	}
	return freeOnce(l, res)
}

// freeOnce writes the one line of an outcome and returns the result. A line
// that cannot be written is noted in the result and wrapped in ErrLog.
func freeOnce(l FreeLogger, res FreeResult) (FreeResult, error) {
	if err := writeFree(l, records.FreeState(res.State), res); err != nil {
		note := "the operations log could not be written: " + err.Error()
		if res.Detail != "" {
			res.Detail += "; " + note
		} else {
			res.Detail = note
		}
		return res, fmt.Errorf("%w: %v", ErrLog, err)
	}
	return res, nil
}

func writeFree(l FreeLogger, state records.FreeState, r FreeResult) error {
	rec := records.FreeRecord{
		State:  state,
		Reason: r.Reason,
		Detail: r.Detail,
		Exit:   r.Exit,
	}
	if r.Before != nil {
		f, c := r.Before.Free, r.Before.Cached
		rec.FreeBefore, rec.CachedBefore = &f, &c
	}
	if r.After != nil {
		f, c := r.After.Free, r.After.Cached
		rec.FreeAfter, rec.CachedAfter = &f, &c
	}
	return l.AppendFree(rec)
}

// vetPurge checks the command and every folder above it, without following a
// link: each must exist as what it should be (a regular file, a folder), be
// owned by root and be closed to the group and to others for writing. It
// returns the reason in words, empty when all is well.
func vetPurge() string {
	path := purgeBinary
	m, err := statNoFollow(path)
	if err != nil {
		return "purge cannot be looked at: " + err.Error()
	}
	switch {
	case m.Mode&fs.ModeSymlink != 0:
		return "purge is a link"
	case !m.Mode.IsRegular():
		return "purge is not a regular file"
	case m.UID != 0:
		return "purge is not owned by root"
	case m.Mode.Perm()&0o022 != 0:
		return "purge can be written by the group or others"
	case m.Mode.Perm()&0o111 == 0:
		return "purge cannot be run"
	}
	for _, dir := range []string{"/usr/sbin", "/usr", "/"} {
		m, err := statNoFollow(dir)
		if err != nil {
			return dir + " cannot be looked at: " + err.Error()
		}
		switch {
		case m.Mode&fs.ModeSymlink != 0:
			return dir + " is a link"
		case !m.Mode.IsDir():
			return dir + " is not a folder"
		case m.UID != 0:
			return dir + " is not owned by root"
		case m.Mode.Perm()&0o022 != 0:
			return dir + " can be written by the group or others"
		}
	}
	return ""
}
