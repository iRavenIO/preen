package procs

import (
	"os"
	"os/exec"
	"slices"
	"testing"
)

// The reads are of this test and of one child that it starts.
func TestVersionBelongsToTheSameProcess(t *testing.T) {
	me, err := Version(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	pid := cmd.Process.Pid
	got, err := Version(pid)
	if err != nil {
		t.Fatal(err)
	}
	_, start, err := Parent(pid)
	if err != nil || got.Start != start || got.UID != uint32(os.Getuid()) {
		t.Fatalf("%+v, start %d, %v", got, start, err)
	}
	if got.IDVersion == me.IDVersion || got.ParentUnique != me.Unique || got.Unique == me.Unique {
		t.Fatalf("child %+v of %+v", got, me)
	}
	rows, err := TableAll()
	if err != nil || !slices.ContainsFunc(rows, func(r Row) bool { return r.PID == pid && r.Start == start && r.UID == got.UID }) {
		t.Fatal("the child is not in the table", err)
	}
	if path, err := ExeOf(pid, start); err != nil || path != "/bin/sleep" {
		t.Fatal(path, err)
	}
	if _, err := ExeOf(pid, start+1); err == nil {
		t.Error("a path for another start")
	}
	cmd.Process.Kill()
	cmd.Wait()
	if _, err := Version(pid); err == nil {
		t.Error("an identity for a process that ended")
	}
}
