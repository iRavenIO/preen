package procs

import (
	"os"
	"syscall"
	"testing"
)

// withUIDs makes the user of the test's own process read as uid with the
// error given, and every other process read as gone, for the length of the
// test.
func withUIDs(t *testing.T, uid uint, errno syscall.Errno) {
	t.Helper()
	prev := readUID
	me := os.Getpid()
	readUID = func(pid int) (uint, bool, syscall.Errno) {
		if pid != me {
			return 0, false, syscall.ESRCH
		}
		return uid, false, errno
	}
	t.Cleanup(func() { readUID = prev })
}

// Mutation caught: SnapshotAll keeps only some users (the caller's, or root's)
// rather than every user.
func TestSnapshotAllSeesEveryUser(t *testing.T) {
	withUIDs(t, 4242, 0)
	all, err := SnapshotAll()
	if err != nil || !hasPID(all, os.Getpid()) {
		t.Fatalf("a process of user 4242 is missing: %v", err)
	}
	if all.Unreadable != 0 {
		t.Errorf("unreadable %d, want 0", all.Unreadable)
	}
	// The per-user lists still keep to their users.
	if s, _ := SnapshotFor([]uint32{uint32(os.Getuid())}); hasPID(s, os.Getpid()) {
		t.Error("SnapshotFor took a process of user 4242 for the caller's")
	}
	if s, _ := Snapshot(); hasPID(s, os.Getpid()) {
		t.Error("Snapshot took a process of user 4242 for the caller's")
	}
}

// Mutation caught: a process whose user cannot be read is passed over in
// silence by SnapshotAll, or a process that has exited is counted.
func TestSnapshotAllCountsAProcessWhoseUserCannotBeRead(t *testing.T) {
	withUIDs(t, 0, syscall.EPERM)
	// The process table does not answer either.
	withKinfo(t, func(int) (kinfo, syscall.Errno) { return kinfo{}, syscall.EPERM })
	all, err := SnapshotAll()
	if err != nil {
		t.Fatal(err)
	}
	if all.Unreadable != 1 || hasPID(all, os.Getpid()) {
		t.Errorf("unreadable %d, has the process %v; want 1 and false", all.Unreadable, hasPID(all, os.Getpid()))
	}
	if len(all.Unseen) != 1 || all.Unseen[0].PID != os.Getpid() || all.Unseen[0].OwnerKnown {
		t.Errorf("unseen %+v", all.Unseen)
	}
	withUIDs(t, 0, syscall.ESRCH)
	all, err = SnapshotAll()
	if err != nil || all.Unreadable != 0 {
		t.Errorf("a process that exited was counted: unreadable %d, %v", all.Unreadable, err)
	}
	// Snapshot keeps its behaviour: such a process is not its user's, and the
	// process table is not asked.
	asked := false
	withKinfo(t, func(int) (kinfo, syscall.Errno) { asked = true; return kinfo{UID: uint32(os.Getuid())}, 0 })
	withUIDs(t, uint(os.Getuid()), syscall.EPERM)
	if s, _ := Snapshot(); s.Unreadable != 0 || hasPID(s, os.Getpid()) {
		t.Errorf("Snapshot changed: unreadable %d", s.Unreadable)
	}
	if _, err := SnapshotFor([]uint32{uint32(os.Getuid())}); err != nil || asked {
		t.Errorf("SnapshotFor asked the process table: %v", err)
	}
	if asked {
		t.Error("Snapshot asked the process table")
	}
}

// The real list, without a stand-in, holds the caller and a process of root.
func TestSnapshotAllHoldsTheCallerAndRoot(t *testing.T) {
	all, err := SnapshotAll()
	if err != nil {
		t.Fatal(err)
	}
	if !hasPID(all, os.Getpid()) {
		t.Error("the caller's own process is missing")
	}
	if os.Getuid() != 0 && !hasPID(all, 1) && all.Unreadable == 0 {
		t.Error("launchd (pid 1, root's) is neither listed nor counted as unreadable")
	}
}

// withKinfo replaces the read of the process table for the length of the test.
func withKinfo(t *testing.T, f func(pid int) (kinfo, syscall.Errno)) {
	t.Helper()
	prev := readKinfo
	readKinfo = f
	t.Cleanup(func() { readKinfo = prev })
}

// A process whose user proc_pidinfo refuses, as root's and the system's are, is
// read from the process table and is listed, not counted as unreadable.
// Mutation caught: the fallback dropped, or used for Snapshot and SnapshotFor.
func TestSnapshotAllReadsTheOwnerFromTheProcessTable(t *testing.T) {
	withUIDs(t, 0, syscall.EPERM)
	withKinfo(t, func(pid int) (kinfo, syscall.Errno) { return kinfo{UID: 0, PPID: 1, Name: "daemon"}, 0 })
	all, err := SnapshotAll()
	if err != nil || all.Unreadable != 0 || len(all.Unseen) != 0 || !hasPID(all, os.Getpid()) {
		t.Fatalf("unreadable %d, unseen %v, listed %v, %v", all.Unreadable, all.Unseen, hasPID(all, os.Getpid()), err)
	}
	// A process that left between the two reads is not counted at all.
	withKinfo(t, func(pid int) (kinfo, syscall.Errno) { return kinfo{}, syscall.ESRCH })
	withUIDs(t, 0, syscall.EPERM)
	all, _ = SnapshotAll()
	if all.Unreadable != 0 || len(all.Unseen) != 0 || hasPID(all, os.Getpid()) {
		t.Errorf("a process that exited was counted: %d %v", all.Unreadable, all.Unseen)
	}
}

// A process whose program cannot be read: noted with the table's answer for the
// system-wide list, skipped when the table says it has exited, and counted as
// before, without asking the table, for the per-user lists.
func TestNoteAProcessWhoseProgramCannotBeRead(t *testing.T) {
	asked := 0
	withKinfo(t, func(pid int) (kinfo, syscall.Errno) {
		asked++
		switch pid {
		case 1:
			return kinfo{UID: 0, PPID: 0, Name: "launchd"}, 0
		case 2:
			return kinfo{}, syscall.ESRCH
		}
		return kinfo{}, syscall.EPERM
	})
	var s Snap
	if !s.note(true, 1) || len(s.Unseen) != 1 || s.Unseen[0].Name != "launchd" || !s.Unseen[0].OwnerKnown {
		t.Errorf("a known process: %+v", s.Unseen)
	}
	if s.note(true, 2) || len(s.Unseen) != 1 {
		t.Errorf("a process that exited was noted: %+v", s.Unseen)
	}
	if !s.note(true, 3) || len(s.Unseen) != 2 || s.Unseen[1].OwnerKnown {
		t.Errorf("a process the table refuses: %+v", s.Unseen)
	}
	before := asked
	var own Snap
	if !own.note(false, 2) || len(own.Unseen) != 0 || asked != before {
		t.Errorf("the per-user lists changed: %+v asked %d", own.Unseen, asked-before)
	}
}

// The real process table answers for every process of this Mac, root's too.
func TestRealProcessTableAnswersForLaunchd(t *testing.T) {
	k, e := readKinfo(1)
	if e != 0 || k.UID != 0 || k.Name == "" {
		t.Errorf("pid 1: %+v %v", k, e)
	}
	me, e := readKinfo(os.Getpid())
	if e != 0 || me.UID != uint32(os.Getuid()) || me.PPID != os.Getppid() {
		t.Errorf("own pid: %+v %v", me, e)
	}
	if _, e := readKinfo(1 << 30); e == 0 {
		t.Error("a pid that does not exist was read")
	}
}
