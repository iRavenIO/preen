// Package owed keeps the record of apps that a clean quit and has not yet
// opened again, so that the next start can open them after an engine ended in
// between (design: quit, clean, reopen).
package owed

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// MaxEntries is the most owed reopens the record holds; MaxAge the oldest
// that is still opened.
const (
	MaxEntries = 50
	MaxAge     = 24 * time.Hour
)

// selfPrefix starts every bundle id of Preen, which is never opened.
const selfPrefix = "dev.koushamad.preen"

// Entry is one owed reopen. PID is the process that will open it: while that
// process lives, no other does.
type Entry struct {
	Name       string    `json:"name"`
	BundlePath string    `json:"bundle_path"`
	BundleID   string    `json:"bundle_id"`
	At         time.Time `json:"at"`
	PID        int       `json:"pid"`
}

// Record is the file of owed reopens in its own folder.
type Record struct{ Dir string }

func (r Record) file() string { return filepath.Join(r.Dir, "owed.json") }

// Add notes a reopen that is about to be owed.
func (r Record) Add(name, path, id string, now time.Time) error {
	return r.update(func(list []Entry) []Entry {
		list = without(list, path, id)
		list = append(list, Entry{Name: name, BundlePath: path, BundleID: id, At: now, PID: os.Getpid()})
		return list[max(len(list)-MaxEntries, 0):]
	})
}

// Done takes out the reopen of one app.
func (r Record) Done(path, id string) error {
	return r.update(func(list []Entry) []Entry { return without(list, path, id) })
}

// Take takes out every entry that no living process will open, and returns
// those that may be opened now: at most a day old, not Preen, not running and
// a real folder at the path. They are out of the record before the caller opens
// them, so an app that crashes is not opened in a loop. running saying it
// cannot tell means the app is not opened.
func (r Record) Take(now time.Time, running func(id string) (bool, error)) ([]Entry, error) {
	var mine []Entry
	err := r.update(func(list []Entry) []Entry {
		var kept []Entry
		for _, e := range list {
			if e.PID > 0 && e.PID != os.Getpid() && !errors.Is(unix.Kill(e.PID, 0), unix.ESRCH) {
				kept = append(kept, e)
				continue
			}
			mine = append(mine, e)
		}
		return kept
	})
	if err != nil {
		return nil, err
	}
	var open []Entry
	for _, e := range mine {
		age := now.Sub(e.At)
		id := strings.ToLower(e.BundleID)
		if age < 0 || age > MaxAge || id == "" || id == selfPrefix || strings.HasPrefix(id, selfPrefix+".") {
			continue
		}
		if st, err := os.Lstat(e.BundlePath); err != nil || !st.IsDir() {
			continue
		}
		if on, err := running(e.BundleID); err != nil || on {
			continue
		}
		open = append(open, e)
	}
	return open, nil
}

func without(list []Entry, path, id string) []Entry {
	out := list[:0:0]
	for _, e := range list {
		if e.BundlePath != path || e.BundleID != id {
			out = append(out, e)
		}
	}
	return out
}

// update reads, changes and writes the record under a lock. A damaged record
// is put aside and read as empty, so nothing in it is opened.
func (r Record) update(change func([]Entry) []Entry) error {
	if r.Dir == "" {
		return errors.New("owed: no folder")
	}
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(r.Dir, "lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	var list []Entry
	data, err := os.ReadFile(r.file())
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if json.Unmarshal(data, &list) != nil || len(list) > MaxEntries {
			list = nil
			if err := os.Rename(r.file(), r.file()+".damaged"); err != nil {
				return err
			}
		}
	}
	out, err := json.Marshal(change(list))
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(r.Dir, "owed-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(out)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), r.file())
}
