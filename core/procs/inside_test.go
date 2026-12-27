package procs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func insideSet(unreadable int, exes ...string) Set {
	var ps []Process
	for i, e := range exes {
		ps = append(ps, Process{PID: i + 1, Exe: e})
	}
	return NewSet(Snap{Procs: ps, Unreadable: unreadable})
}

func TestRunningInside(t *testing.T) {
	tests := []struct {
		name string
		exes []string
		dir  string
		who  string
		want bool
	}{
		{"inside", []string{"/a/Foo/bin/tool"}, "/a/Foo", "tool", true},
		{"inside an app", []string{"/a/Foo/Bar.app/Contents/MacOS/bar"}, "/a/Foo", "Bar", true},
		{"equal", []string{"/a/Foo"}, "/a/Foo", "Foo", true},
		{"sibling with common prefix", []string{"/a/FooBar/x"}, "/a/Foo", "", false},
		{"parent is not inside", []string{"/a/tool"}, "/a/Foo", "", false},
		{"case difference", []string{"/A/foo/Bin/Tool"}, "/a/FOO", "Tool", true},
		{"root", []string{"/a/b"}, "/", "b", true},
		{"nothing runs", nil, "/a/Foo", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			who, ok, err := insideSet(0, tc.exes...).RunningInside(tc.dir)
			if err != nil || ok != tc.want || who != tc.who {
				t.Errorf("got (%q, %v, %v), want (%q, %v, nil)", who, ok, err, tc.who, tc.want)
			}
		})
	}
}

func TestRunningInsideStartExe(t *testing.T) {
	s := NewSet(Snap{Procs: []Process{{PID: 1, Exe: "/x/other", StartExe: "/a/Foo/bin/tool"}}})
	if who, ok, err := s.RunningInside("/a/Foo"); err != nil || !ok || who != "other" {
		t.Errorf("got (%q, %v, %v), want (other, true, nil)", who, ok, err)
	}
}

func TestRunningInsideResolved(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "real")
	link := filepath.Join(root, "link")
	if err := os.MkdirAll(filepath.Join(real, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "bin", "tool"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	// The process runs from the real path; the question uses the link.
	s := insideSet(0, filepath.Join(real, "bin", "tool"))
	if who, ok, err := s.RunningInside(link); err != nil || !ok || who != "tool" {
		t.Errorf("link asked, real running: got (%q, %v, %v)", who, ok, err)
	}
	// The process runs from the link; the question uses the real path. The
	// snapshot records the resolved form of the executable as well.
	s = insideSet(0, filepath.Join(link, "bin", "tool"))
	if who, ok, err := s.RunningInside(real); err != nil || !ok || who != "tool" {
		t.Errorf("real asked, link running: got (%q, %v, %v)", who, ok, err)
	}
}

func TestRunningInsideRefusesBadDir(t *testing.T) {
	s := insideSet(0, "/a/Foo/x")
	for _, d := range []string{"", "a/Foo", "./Foo", "/a/Foo/", "/a//Foo", "/a/./Foo", "/a/Foo/../Foo"} {
		if _, ok, err := s.RunningInside(d); err == nil || ok {
			t.Errorf("dir %q: got ok=%v err=%v, want an error", d, ok, err)
		}
		if _, ok, err := RunningInside(d); err == nil || ok {
			t.Errorf("package func, dir %q: got ok=%v err=%v, want an error", d, ok, err)
		}
	}
}

func TestRunningInsideIncomplete(t *testing.T) {
	s := insideSet(1, "/x/y")
	if _, ok, err := s.RunningInside("/a/Foo"); ok || err != ErrIncomplete {
		t.Errorf("no match: ok=%v err=%v, want false ErrIncomplete", ok, err)
	}
	s = insideSet(1, "/a/Foo/x")
	if who, ok, err := s.RunningInside("/a/Foo"); !ok || err != nil || who != "x" {
		t.Errorf("match: got (%q, %v, %v), want (x, true, nil)", who, ok, err)
	}
}

func TestRunningInsideDeterministic(t *testing.T) {
	s := insideSet(0, "/a/Foo/zeta", "/a/Foo/alpha", "/a/Foo/mid")
	for i := 0; i < 20; i++ {
		if who, _, _ := s.RunningInside("/a/Foo"); !strings.EqualFold(who, "alpha") {
			t.Fatalf("who = %q, want alpha", who)
		}
	}
}
