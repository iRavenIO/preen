// Package sharedlist ends the person's own copy of sharedfilelistd, the service
// of macOS that keeps the lists of recent items in memory.
// macOS starts it again when it is needed. It signals one exact program and
// nothing else, with SIGTERM only, never as root.
package sharedlist

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/procs"
)

// Program is the one path a process must have to be signalled.
const Program = "/System/Library/CoreServices/sharedfilelistd"

// System is what End asks of the Mac. Real gives the one of this Mac, which a
// test build does not have.
type System struct {
	// UID is the person.
	UID uint32
	// List gives the person's processes that run Program.
	List func() ([]int, error)
	Look func(pid int, wantPath bool) (procs.Info, error)
	// Vet checks that Program is a file of the sealed system volume.
	Vet    func(path string) error
	Signal func(pid int, sig unix.Signal) error
	// Wait is how long the process may take to end, Pause the time between two
	// looks.
	Wait, Pause time.Duration
}

// End ends the service. It returns true when there is none, or when the one
// that ran is gone, and false when the person has to log out and in.
func End(ctx context.Context, s System) bool {
	if s.UID == 0 || s.List == nil {
		return false
	}
	pids, err := s.List()
	if err != nil {
		return false
	}
	done := true
	for _, pid := range pids {
		if !endOne(ctx, s, pid) {
			done = false
		}
	}
	return done
}

func (s System) ours(i procs.Info) bool {
	return i.UID == s.UID && i.Path == Program
}

func endOne(ctx context.Context, s System, pid int) bool {
	first, err := s.Look(pid, true)
	switch {
	case err != nil:
		return false
	case !first.Exists || first.Zombie || !s.ours(first):
		return true // the service of the person does not run under this pid
	}
	if s.Vet(Program) != nil {
		return false
	}
	// Who it is, again, right before the signal.
	now, err := s.Look(pid, true)
	switch {
	case err != nil:
		return false
	case !now.Exists || now.Zombie || now.Start != first.Start:
		return true // the one that was seen has ended
	case !s.ours(now):
		return false
	}
	if err := s.Signal(pid, unix.SIGTERM); err != nil {
		return errors.Is(err, unix.ESRCH)
	}
	deadline := time.Now().Add(s.Wait)
	for {
		i, err := s.Look(pid, false)
		if err == nil && (!i.Exists || i.Zombie || i.Start != first.Start) {
			return true
		}
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(s.Pause)
	}
}
