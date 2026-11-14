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
	all, err := SnapshotAll()
	if err != nil {
		t.Fatal(err)
	}
	if all.Unreadable != 1 || hasPID(all, os.Getpid()) {
		t.Errorf("unreadable %d, has the process %v; want 1 and false", all.Unreadable, hasPID(all, os.Getpid()))
	}
	withUIDs(t, 0, syscall.ESRCH)
	all, err = SnapshotAll()
	if err != nil || all.Unreadable != 0 {
		t.Errorf("a process that exited was counted: unreadable %d, %v", all.Unreadable, err)
	}
	// Snapshot keeps its behaviour: such a process is not its user's.
	withUIDs(t, uint(os.Getuid()), syscall.EPERM)
	if s, _ := Snapshot(); s.Unreadable != 0 || hasPID(s, os.Getpid()) {
		t.Errorf("Snapshot changed: unreadable %d", s.Unreadable)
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
