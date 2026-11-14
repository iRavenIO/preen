//go:build !preentest

package root

import (
	"context"
	"os"
	"os/user"
	"strconv"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/procs"
)

// In a release build every one of these asks the system. Nothing here can be
// set, and no variable or setting changes where a path resolves. SUDO_UID is
// the one environment variable the package reads: it names the person that
// sudo ran the engine for, and it is trusted only when the engine is root.

func effectiveUID() uint32 { return uint32(os.Geteuid()) }

func realUID() uint32 { return uint32(os.Getuid()) }

// sudoUID returns the text of SUDO_UID and whether it is set.
func sudoUID() (string, bool) { return os.LookupEnv("SUDO_UID") }

// lookupPerson reads the person from the user database.
func lookupPerson(uid uint32) (Person, error) {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return Person{}, err
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return Person{}, err
	}
	return Person{UID: uid, GID: uint32(gid), Home: u.HomeDir}, nil
}

// volumeID is the volume a folder or an item is on. The role says which of the
// two the figure is for; a release build ignores it.
func volumeID(_ string, st *unix.Stat_t) uint64 { return uint64(uint32(st.Dev)) }

// giveToPerson hands the object behind the handle efd over to the person and
// says how many entries were left as they were.
func giveToPerson(efd int, uid, gid uint32) (int, error) {
	return giveHandle(efd, uid, gid)
}

// runningExes lists the executable of every process of every user, the path
// it was started from included when that differs, and how many processes
// could not be inspected.
func runningExes() (exes []string, unreadable int, err error) {
	snap, err := procs.SnapshotAll()
	if err != nil {
		return nil, 0, err
	}
	for _, p := range snap.Procs {
		exes = append(exes, p.Exe)
		if p.StartExe != "" {
			exes = append(exes, p.StartExe)
		}
	}
	return exes, snap.Unreadable, nil
}

// beforeMove is called right before an item is renamed. It does nothing.
func beforeMove() {}

// afterEntryStat, afterEntryOpen and afterItemMoved mark three moments of
// giving an item away: a child's name was described and is about to be
// opened; a child was opened and is about to be given; the item was renamed
// into the Trash and is about to be given. They do nothing.
func afterEntryStat(string) {}

func afterEntryOpen(string) {}

func afterItemMoved(string) {}

// The two launchctl questions are answered by launchctl_release.go.
func launchctlBootout(ctx context.Context, label string) (exit int, tail string, err error) {
	return runBootout(ctx, label)
}

func launchctlLoaded(ctx context.Context, label string) (bool, string, error) {
	return runLoaded(ctx, label)
}
