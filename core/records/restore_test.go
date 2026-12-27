package records

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const idA = "0123456789abcdef0123456789abcdef"

func TestRestoreFilesRoundTrip(t *testing.T) {
	s, dir := open(t)
	if _, err := s.GetRestore(idA, "pre"); !errors.Is(err, ErrNoRestoreFile) {
		t.Fatalf("a file that is not there: %v", err)
	}
	if err := s.PutRestore(idA, "pre", []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRestore(idA, "pre")
	if err != nil || string(got) != `{"a":1}` {
		t.Fatalf("get: %q %v", got, err)
	}
	fi, _ := os.Stat(filepath.Join(dir, "restore", idA+".pre.json"))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(filepath.Join(dir, "restore")); fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", fi.Mode().Perm())
	}
	// Never replaced.
	if err := s.PutRestore(idA, "pre", []byte("other")); err == nil {
		t.Error("a record was replaced")
	}
	if got, _ := s.GetRestore(idA, "pre"); string(got) != `{"a":1}` {
		t.Error("the record changed")
	}
	// Names are checked: no path can be made from an id or a stage.
	for _, id := range []string{"", "../x", idA + "0", strings.ToUpper(idA), "0123456789abcdef0123456789abcde/"} {
		if err := s.PutRestore(id, "pre", nil); err == nil {
			t.Errorf("id %q accepted", id)
		}
		if _, err := s.GetRestore(id, "pre"); err == nil {
			t.Errorf("id %q read", id)
		}
	}
	if err := s.PutRestore(idA, "../post", nil); err == nil {
		t.Error("stage accepted")
	}
}

func TestRestoreFilesRefuseLinksAndStrangers(t *testing.T) {
	s, dir := open(t)
	if err := s.PutRestore(idA, "post", []byte("x")); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "restore", idA+".post.json")
	// A second name for the file.
	if err := os.Link(f, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetRestore(idA, "post"); err == nil {
		t.Error("a file with two names was read")
	}
	os.Remove(filepath.Join(dir, "other"))
	// A link in the place of the file.
	os.Rename(f, f+".aside")
	os.Symlink(f+".aside", f)
	if _, err := s.GetRestore(idA, "post"); err == nil {
		t.Error("a link was read")
	}
	if err := s.PutRestore(idA, "post", []byte("y")); err == nil {
		t.Error("a file was written through a link")
	}
	// The folder is a link.
	os.RemoveAll(filepath.Join(dir, "restore"))
	os.Mkdir(filepath.Join(dir, "elsewhere"), 0o700)
	os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "restore"))
	if err := s.PutRestore(idA, "pre", []byte("z")); err == nil {
		t.Error("written through a linked folder")
	}
	if es, _ := os.ReadDir(filepath.Join(dir, "elsewhere")); len(es) != 0 {
		t.Errorf("a file was made where the link led: %v", es)
	}
}

func TestRootLinesByID(t *testing.T) {
	s, _ := open(t)
	idB := strings.Repeat("b", 32)
	for _, r := range []RootRecord{
		{Action: "move", State: RootAsked, ID: idA}, {Action: "move", State: RootDone, ID: idA, Entries: 3, Restorable: true},
		{Action: "move", State: RootDone, ID: idB}, {Action: "restore", State: RootDone, Of: idA},
		{Action: "free", State: RootDone},
	} {
		if err := s.AppendRoot(r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.RootLines(idA)
	if err != nil || len(got) != 3 || got[1].Entries != 3 || !got[1].Restorable || got[2].Of != idA {
		t.Fatalf("lines %+v %v", got, err)
	}
	if _, err := s.RootLines("x"); err == nil {
		t.Error("a bad id was searched for")
	}
}

func TestLockRunInOneProcess(t *testing.T) {
	s, dir := open(t)
	rel, err := s.LockRun()
	if err != nil {
		t.Fatal(err)
	}
	other, _ := Open(dir)
	if _, err := other.LockRun(); !errors.Is(err, ErrRunLocked) {
		t.Fatalf("a second run took the lock: %v", err)
	}
	rel()
	rel() // twice is fine
	rel2, err := other.LockRun()
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	rel2()
}

func TestLockRunRefusesAStrangeFile(t *testing.T) {
	s, dir := open(t)
	lock := filepath.Join(dir, lockName)
	os.WriteFile(filepath.Join(dir, "target"), nil, 0o600)
	os.Symlink(filepath.Join(dir, "target"), lock)
	if _, err := s.LockRun(); err == nil {
		t.Error("the lock was taken through a link")
	}
	os.Remove(lock)
	os.WriteFile(lock, nil, 0o600)
	os.Link(lock, filepath.Join(dir, "second-name"))
	if _, err := s.LockRun(); err == nil {
		t.Error("the lock was taken on a file with two names")
	}
}

// The lock of a process that is alive and the lock of one that died. The child
// is the test binary itself, started to hold the lock.
func TestLockRunLiveAndDeadProcess(t *testing.T) {
	if dir := os.Getenv("PREEN_TEST_LOCK_DIR"); dir != "" {
		s, err := Open(dir)
		if err != nil {
			os.Exit(2)
		}
		if _, err := s.LockRun(); err != nil {
			os.Stdout.WriteString("BUSY\n")
			os.Exit(3)
		}
		os.Stdout.WriteString("LOCKED\n")
		time.Sleep(time.Minute) // until it is killed
		os.Exit(0)
	}
	s, dir := open(t)
	child := func() (*exec.Cmd, *bufio.Reader) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLockRunLiveAndDeadProcess$")
		cmd.Env = append(os.Environ(), "PREEN_TEST_LOCK_DIR="+dir)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd, bufio.NewReader(out)
	}
	cmd, out := child()
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	if line, _ := out.ReadString('\n'); line != "LOCKED\n" {
		t.Fatalf("the child did not take the lock: %q", line)
	}
	// Alive: the lock is held, and the error names its process.
	_, err := s.LockRun()
	if !errors.Is(err, ErrRunLocked) || !strings.Contains(err.Error(), strconv.Itoa(cmd.Process.Pid)) {
		t.Fatalf("a live run's lock was taken, or not named: %v", err)
	}
	// A second child cannot take it either.
	cmd2, out2 := child()
	if line, _ := out2.ReadString('\n'); line != "BUSY\n" {
		t.Errorf("a second process took the lock of a live one: %q", line)
	}
	cmd2.Wait()
	// Dead (killed, so it cleaned nothing up): the lock file is still there, with
	// its process id, and the lock is free.
	cmd.Process.Kill()
	cmd.Wait()
	if b, _ := os.ReadFile(filepath.Join(dir, lockName)); !strings.HasPrefix(string(b), strconv.Itoa(cmd.Process.Pid)) {
		t.Fatalf("the lock file does not name the dead process: %q", b)
	}
	rel, err := s.LockRun()
	if err != nil {
		t.Fatalf("the lock of a dead run was not free: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, lockName)); !strings.HasPrefix(string(b), strconv.Itoa(os.Getpid())) {
		t.Errorf("the lock file was not updated: %q", b)
	}
	rel()
}

// The folder that holds the entry records names the entries and the hashes of
// root's files: a folder that others can reach is refused, for a read and for a
// write.
// Mutation caught: the mode of the folder is not looked at.
func TestRestoreFolderMustBeOwnersAlone(t *testing.T) {
	s, dir := open(t)
	if err := s.PutRestore(idA, "pre", []byte("x")); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "restore")
	for _, mode := range []os.FileMode{0o750, 0o705, 0o755, 0o770, 0o777, 0o701} {
		if err := os.Chmod(folder, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetRestore(idA, "pre"); err == nil || !strings.Contains(err.Error(), "reached by others") {
			t.Errorf("mode %o: read gave %v", mode, err)
		}
		if err := s.PutRestore(idA, "post", []byte("y")); err == nil {
			t.Errorf("mode %o: a file was written", mode)
		}
	}
	for _, mode := range []os.FileMode{0o700, 0o500} {
		os.Chmod(folder, mode)
		if got, err := s.GetRestore(idA, "pre"); err != nil || string(got) != "x" {
			t.Errorf("mode %o: %q %v", mode, got, err)
		}
	}
	os.Chmod(folder, 0o700)
}

// A write that fails or stops after the file was made leaves no record under
// the name, and no leftover: a later try stores the whole record. A record
// that is there is never replaced.
func TestPutRestoreLeavesNoTornRecord(t *testing.T) {
	s, dir := open(t)
	restoreWriteHook = func(string) error { return errors.New("disk full") }
	err := s.PutRestore(idA, "post", []byte(`{"a":1}`))
	restoreWriteHook = func(string) error { return nil }
	if err == nil {
		t.Fatal("the failed write was not reported")
	}
	if _, err := s.GetRestore(idA, "post"); !errors.Is(err, ErrNoRestoreFile) {
		t.Fatalf("a torn record is under the name: %v", err)
	}
	if es, _ := os.ReadDir(filepath.Join(dir, "restore")); len(es) != 0 {
		t.Fatalf("left behind: %v", es)
	}
	if err := s.PutRestore(idA, "post", []byte(`{"a":2}`)); err != nil {
		t.Fatalf("the try after a failed write: %v", err)
	}
	if got, err := s.GetRestore(idA, "post"); err != nil || string(got) != `{"a":2}` {
		t.Fatalf("get %q %v", got, err)
	}
	if err := s.PutRestore(idA, "post", []byte(`{"a":3}`)); err == nil {
		t.Fatal("a record was replaced")
	}
	if got, _ := s.GetRestore(idA, "post"); string(got) != `{"a":2}` {
		t.Fatalf("the record changed: %q", got)
	}
	if es, _ := os.ReadDir(filepath.Join(dir, "restore")); len(es) != 1 {
		t.Fatalf("files %v", es)
	}
}
