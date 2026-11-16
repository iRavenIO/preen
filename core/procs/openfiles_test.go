package procs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

func fileIno(st os.FileInfo) uint64 { return st.Sys().(*syscall.Stat_t).Ino }

func fileAt(pid int, name, path string, dev, ino uint64) OpenFile {
	return OpenFile{PID: pid, Name: name, Dev: dev, Ino: ino, Path: path}
}

func TestOpenMatchByIdentityAndByPath(t *testing.T) {
	l := OpenList{Files: []OpenFile{
		fileAt(40, "Preview", "/private/var/x/film.mov", 1, 500),
		fileAt(41, "Finder", "/Users/p/other.txt", 1, 600),
	}}
	got := l.Match([]OpenTarget{
		{Paths: []string{"/Users/p/film.mov"}, Dev: 1, Ino: 500}, // same file, another path
		{Paths: []string{"/private/var/x/film.mov"}},             // same path, no identity
		{Paths: []string{"/Users/p/film.mov"}, Dev: 2, Ino: 500}, // same inode on another device
		{Paths: []string{"/Users/P/OTHER.txt"}, Dev: 1, Ino: 1},  // path, other case
		{Paths: []string{"/Users/p/free.txt"}, Dev: 1, Ino: 700},
	})
	want := []OpenState{{By: "Preview"}, {By: "Preview"}, {}, {By: "Finder"}, {}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A folder path does not match a file open inside it for the system, so a
// package is matched by the paths of the open files.
func TestOpenMatchPackageByFilesInside(t *testing.T) {
	l := OpenList{Files: []OpenFile{
		fileAt(5, "Tool", "/a/Foo.app/Contents/MacOS/x", 1, 9),
		fileAt(6, "Other", "/a/FooBar/x", 1, 10),
	}}
	tests := []struct {
		name string
		t    OpenTarget
		want OpenState
	}{
		{"inside", OpenTarget{Paths: []string{"/a/Foo.app"}, Tree: true}, OpenState{By: "Tool"}},
		{"inside, other case", OpenTarget{Paths: []string{"/A/FOO.APP/"}, Tree: true}, OpenState{By: "Tool"}},
		{"second form of the path", OpenTarget{Paths: []string{"/links/Foo.app", "/a/Foo.app"}, Tree: true}, OpenState{By: "Tool"}},
		{"sibling with a common prefix", OpenTarget{Paths: []string{"/a/Foo"}, Tree: true}, OpenState{}},
		{"a file is not a tree", OpenTarget{Paths: []string{"/a/Foo.app"}}, OpenState{}},
		{"the folder itself is open", OpenTarget{Paths: []string{"/a/FooBar/x"}, Tree: true}, OpenState{By: "Other"}},
		{"no path, no identity", OpenTarget{Tree: true}, OpenState{}},
	}
	for _, tc := range tests {
		if got := l.Match([]OpenTarget{tc.t})[0]; got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestOpenMatchNamesTheLowestPidAndFallsBack(t *testing.T) {
	l := OpenList{Files: []OpenFile{
		fileAt(90, "Late", "/f", 1, 1),
		fileAt(12, "", "/f", 1, 1),
		fileAt(50, "Middle", "/f", 1, 1),
	}}
	if got := l.Match([]OpenTarget{{Paths: []string{"/f"}, Dev: 1, Ino: 1}})[0]; got.By != "process 12" {
		t.Errorf("by %q", got.By)
	}
	l.Files[1].Name = "Early"
	if got := l.Match([]OpenTarget{{Paths: []string{"/f"}}})[0]; got.By != "Early" {
		t.Errorf("by %q", got.By)
	}
}

// An incomplete look cannot say that nothing has an item open. What it did find
// open is open.
func TestOpenIncompleteListAnswersUnknownForWhatItDidNotFind(t *testing.T) {
	l := OpenList{Incomplete: true, Why: "x", Files: []OpenFile{fileAt(3, "App", "/f", 1, 1)}}
	got := l.Match([]OpenTarget{{Paths: []string{"/f"}}, {Paths: []string{"/g"}, Dev: 1, Ino: 2}})
	want := []OpenState{{By: "App"}, {Unknown: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := (OpenList{}).Match([]OpenTarget{{Paths: []string{"/g"}}}); got[0] != (OpenState{}) {
		t.Errorf("a complete look that finds nothing: %+v", got)
	}
	if got := (OpenList{}).Match(nil); len(got) != 0 {
		t.Errorf("no targets: %+v", got)
	}
}

// OpenBy answers from the pass it takes through the seam, and a pass that failed
// as a whole leaves every target unknown.
func TestOpenByUsesOnePass(t *testing.T) {
	prev := openList
	defer func() { openList = prev }()
	passes := 0
	openList = func() OpenList {
		passes++
		return OpenList{Files: []OpenFile{fileAt(1, "A", "/x", 1, 1)}}
	}
	got := OpenBy([]OpenTarget{{Paths: []string{"/x"}}, {Paths: []string{"/y"}}, {Paths: []string{"/z"}}})
	if passes != 1 || got[0].By != "A" || got[1] != (OpenState{}) || got[2] != (OpenState{}) {
		t.Errorf("passes %d, got %+v", passes, got)
	}
	openList = func() OpenList { return OpenList{Incomplete: true, Why: "no process list"} }
	for _, s := range OpenBy([]OpenTarget{{Paths: []string{"/x"}}, {Paths: []string{"/y"}}}) {
		if !s.Unknown || s.By != "" {
			t.Errorf("a failed pass: %+v", s)
		}
	}
}

func TestOpenCollectCountsFailuresAndKeepsTheRest(t *testing.T) {
	ofPID := func(pid int) ([]OpenFile, error) {
		switch pid {
		case 2:
			return nil, errors.New("not permitted")
		case 3:
			return nil, nil // ended
		}
		return []OpenFile{fileAt(pid, "", "/f", 1, uint64(pid))}, nil
	}
	names := map[int]string{1: "/Applications/One.app/Contents/MacOS/one", 4: "/usr/bin/four"}
	l := collect([]int{1, 2, 3, 4}, ofPID, func(pid int) string { return names[pid] })
	if !l.Incomplete || l.Why != "not permitted" || len(l.Files) != 2 || l.Files[0].Name != "One" || l.Files[1].Name != "four" {
		t.Errorf("%+v", l)
	}
	l = collect([]int{1, 3}, ofPID, func(int) string { return "/x/n" })
	if l.Incomplete || len(l.Files) != 1 {
		t.Errorf("a process that ended is no failure: %+v", l)
	}
}

// A descriptor that the system refuses to describe in one of its own programs is
// counted and does not make the list incomplete; in any other program it does.
func TestOpenCollectSystemProgramsMayRefuseDescriptors(t *testing.T) {
	refused := func(pid int) ([]OpenFile, error) {
		return []OpenFile{fileAt(pid, "", "/f", 1, uint64(pid))}, &fdRefusals{pid: pid, n: 3, err: syscall.EPERM}
	}
	exes := map[int]string{
		1: "/System/Library/CoreServices/lsd", 2: "/usr/libexec/dmd", 3: "/Applications/Editor.app/Contents/MacOS/editor",
		4: "", 5: "/Users/p/bin/tool",
	}
	exe := func(pid int) string { return exes[pid] }
	l := collect([]int{1, 2}, refused, exe)
	if l.Incomplete || l.SystemRefused != 6 || len(l.Files) != 2 {
		t.Errorf("system programs: %+v", l)
	}
	for _, pid := range []int{3, 4, 5} {
		l := collect([]int{pid}, refused, exe)
		if !l.Incomplete || l.SystemRefused != 0 || len(l.Files) != 1 || l.Why == "" {
			t.Errorf("pid %d (%q): %+v", pid, exes[pid], l)
		}
	}
	// Another kind of failure in a system program is still a failure.
	other := func(pid int) ([]OpenFile, error) { return nil, errors.New("boom") }
	if l := collect([]int{1}, other, exe); !l.Incomplete {
		t.Errorf("%+v", l)
	}
}

func TestVanishedErrors(t *testing.T) {
	for _, e := range []syscall.Errno{syscall.ESRCH, syscall.EBADF, syscall.ENOENT} {
		if !vanished(e) {
			t.Errorf("%v is a vanished process or descriptor", e)
		}
	}
	for _, e := range []syscall.Errno{syscall.EPERM, syscall.EACCES, syscall.EINVAL} {
		if vanished(e) {
			t.Errorf("%v is a failure", e)
		}
	}
}

// The system call itself, on one process of the test's own making: a tail that
// holds a file in a temporary folder open. No process list is read.
func TestRealOpenFilesOfOneProcess(t *testing.T) {
	dir := t.TempDir()
	held := filepath.Join(dir, "sub", "held.txt")
	if err := os.MkdirAll(filepath.Dir(held), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(held, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/bin/tail", "-f", held)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Skipf("no tail: %v", err)
	}
	pid := cmd.Process.Pid
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()
	var found []OpenFile
	for i := 0; i < 100 && len(found) == 0; i++ {
		files, err := realOpenFilesOfPID(pid)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if filepath.Base(f.Path) == "held.txt" {
				found = append(found, f)
			}
		}
		if len(found) == 0 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if len(found) == 0 {
		t.Fatal("the open file was not listed")
	}
	st, err := os.Stat(held)
	if err != nil {
		t.Fatal(err)
	}
	f := found[0]
	if f.PID != pid || f.Ino != fileIno(st) || f.Path == "" {
		t.Errorf("%+v", f)
	}
	if name := displayName(exePath(pid)); name != "tail" {
		t.Errorf("name %q", name)
	}
	// Matched as a file by identity, as a package by the folder above it, and not
	// by a folder that merely holds it as a file does (the system's own answer).
	l := collect([]int{pid}, realOpenFilesOfPID, exePath)
	if l.Incomplete {
		t.Fatalf("incomplete: %s", l.Why)
	}
	resolved, _ := filepath.EvalSymlinks(filepath.Dir(held))
	got := l.Match([]OpenTarget{
		{Paths: []string{held}, Dev: f.Dev, Ino: f.Ino},
		{Paths: []string{filepath.Dir(held), resolved}, Tree: true},
		{Paths: []string{filepath.Dir(held)}, Dev: f.Dev, Ino: 1},
	})
	if got[0].By != "tail" || got[1].By != "tail" || got[2].By != "" {
		t.Errorf("matches %+v", got)
	}
	// After the process has ended it has no open files and no error.
	cmd.Process.Kill()
	cmd.Wait()
	files, err := realOpenFilesOfPID(pid)
	if err != nil || len(files) != 0 {
		t.Errorf("an ended process: %v, %v", files, err)
	}
}
