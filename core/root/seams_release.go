//go:build !preentest

package root

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/procs"
)

// In a release build every one of these asks the system. Nothing here can be
// set, and no variable or setting changes where a path resolves. SUDO_UID and
// SUDO_USER are the only environment variables the package reads. SUDO_UID
// names the person that sudo ran the engine for and is trusted only when the
// engine is root. The value of SUDO_USER is used only by a test build.

func effectiveUID() uint32 { return uint32(os.Geteuid()) }

func realUID() uint32 { return uint32(os.Getuid()) }

// sudoUID returns the text of SUDO_UID and whether it is set.
func sudoUID() (string, bool) { return os.LookupEnv("SUDO_UID") }

// sudoUser returns the text of SUDO_USER and whether it is set. The account
// name is only used by a test build.
func sudoUser(string) (string, bool) { return os.LookupEnv("SUDO_USER") }

// auditUID is the audit user id of the process: the id set at login, which
// sudo and the environment cannot change. An id that is not set is an error.
func auditUID() (uint32, error) { return auditUserID() }

// lookupPerson reads the user from the user database.
func lookupPerson(uid uint32) (UserEntry, error) {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return UserEntry{}, err
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return UserEntry{}, err
	}
	if u.Username == "" {
		return UserEntry{}, errors.New("root: the user database gave no account name")
	}
	return UserEntry{UID: uid, GID: uint32(gid), Name: u.Username, Home: u.HomeDir}, nil
}

// lookupGroups reads the ids of the groups of the user from the user database.
func lookupGroups(uid uint32) ([]uint32, error) {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return nil, err
	}
	names, err := u.GroupIds()
	if err != nil {
		return nil, err
	}
	out := make([]uint32, 0, len(names))
	for _, n := range names {
		g, err := strconv.ParseUint(n, 10, 32)
		if err != nil {
			return nil, err
		}
		out = append(out, uint32(g))
	}
	return out, nil
}

// adminMember says whether the user is a member of the admin group: the group
// of the people who may administer the Mac. The system's membership call
// follows nested groups. A group database that cannot be read is an error, and
// the caller refuses.
func adminMember(uid, gid uint32) (bool, error) {
	g, err := user.LookupGroup("admin")
	if err != nil {
		return false, err
	}
	adminGID, err := strconv.ParseUint(g.Gid, 10, 32)
	if err != nil {
		return false, err
	}
	if uint32(adminGID) == gid {
		return true, nil
	}
	return checkMembership(uid, uint32(adminGID))
}

// rootHome is root's home folder as the user database names it.
func rootHome() (string, error) {
	u, err := user.LookupId("0")
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// volumeID is the volume a folder or an item is on. The role says which of the
// two the figure is for; a release build ignores it.
func volumeID(_ string, st *unix.Stat_t) uint64 { return uint64(uint32(st.Dev)) }

// giveToPerson hands the object behind the handle efd over to the person and
// says how many entries were left as they were. Only an entry that is in ids,
// as the survey met it, is given.
func giveToPerson(efd int, uid, gid uint32, ids map[fileKey]stamp) (int, error) {
	ho, err := handOverRecord(efd, uid, gid, ids, false)
	return ho.left, err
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

// rootRunningExes lists the executables of the processes that root runs, to
// tell a background item of an app from the app the person has open. An error
// or a process that could not be read gives an empty answer: the sentence that
// needs it is then left out, nothing else changes.
func rootRunningExes() []string {
	snap, err := procs.SnapshotFor([]uint32{0})
	if err != nil {
		return nil
	}
	var exes []string
	for _, p := range snap.Procs {
		exes = append(exes, p.Exe)
	}
	return exes
}

// beforeMove is called right before an item is renamed. It does nothing.
func beforeMove() {}

// beforeRename is called between the last look at an item and its rename into
// the Trash. It does nothing.
func beforeRename() {}

// restoreStep marks the moments of a Restore: after the early check, after a
// folder of the item was listed, after the copy was built, right before the
// copy is renamed into the old place. It does nothing.
func restoreStep(string) {}

// stagingOwner is the user Restore's staging folders must belong to: root.
func stagingOwner() uint32 { return 0 }

// afterEntryStat, afterEntryOpen and afterItemMoved mark three moments of
// giving an item away: a child's name was described and is about to be
// opened; a child was opened and is about to be given; the item was renamed
// into the Trash and is about to be given. They do nothing.
func afterEntryStat(string) {}

func afterEntryOpen(string) {}

func afterItemMoved(string) {}

// The two launchctl questions are answered by launchctl_release.go.
func launchctlBootout(ctx context.Context, c caller, label string) (exit int, tail string, err error) {
	return runBootout(ctx, c, label)
}

// launchctlBootoutAgent stops one agent of the person in the graphical domain.
func launchctlBootoutAgent(ctx context.Context, c caller, p Person, label string) (exit int, tail string, err error) {
	return runBootoutAgent(ctx, c, p, label)
}

func launchctlLoaded(ctx context.Context, c caller, label string) (bool, string, error) {
	return runLoaded(ctx, c, label)
}

// launchctlForm runs one form of the switch actions: disable, enable, bootstrap
// or the read of the overrides of the system domain.
func launchctlForm(ctx context.Context, c caller, f daemonForm, label string) (runOutput, error) {
	return runSwitchForm(ctx, c, f, label)
}

// bundleSigner reads and checks the signature of a bundle (package codesig).
func bundleSigner() bundleSignerAPI { return codesig.New() }

// fullDiskAccess says whether Preen has Full Disk Access on this Mac: whether
// the folder macOS keeps its own privacy database in can be opened, which not
// even root may do without the grant. It only opens the folder for reading.
func fullDiskAccess() bool {
	fd, err := openFolder("/Library/Application Support/com.apple.TCC")
	if err != nil {
		return false
	}
	unix.Close(fd)
	return true
}

// beforeLoad is called right before the plist of an enabled daemon is looked at
// again for the last time before it is loaded. It does nothing.
func beforeLoad() {}

// plistOwner is the user a launch daemon's plist must belong to: root.
func plistOwner() uint32 { return 0 }

// folderOwner and programOwner are the users the folders of the launch daemons
// and the program of a daemon must belong to: root.
func folderOwner(string) uint32 { return 0 }

func programOwner(string) uint32 { return 0 }

// selfPID is the engine's own process id, and parentPID gives the parent of
// any process, whoever owns it.
func selfPID() int { return os.Getpid() }

func parentPID(pid int) (int, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	return int(kp.Eproc.Ppid), nil
}

// selfExe is the path of the engine's own executable with its links followed,
// "" when it cannot be told.
func selfExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = r
	}
	return filepath.Clean(exe)
}
