// Package runlock is the one lock between an update of an app and whatever else
// moves or changes files of apps: a clean, an uninstall, a change of a startup
// item, a move to quarantine. An update holds it alone; the others share it.
// The system lets the lock of a process go when the process ends, so a lock
// left by a dead process never holds anyone back.
package runlock

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ErrHeld says the other side holds the lock.
var ErrHeld = errors.New("an app is being updated, or a clean is running; try again when it has ended")

// Take takes the lock in dir without waiting, alone for an update, and gives
// the function that lets it go.
func Take(dir string, alone bool) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "run.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	how := unix.LOCK_SH
	if alone {
		how = unix.LOCK_EX
	}
	if err := unix.Flock(int(f.Fd()), how|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrHeld
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}
