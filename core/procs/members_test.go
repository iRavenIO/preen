package procs

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func memberSnap() Snap {
	return Snap{Procs: []Process{
		{PID: 30, Exe: "/Apps/Alpha.app/Contents/MacOS/Alpha", BundleIDs: []string{"com.example.alpha"}},
		{PID: 10, Exe: "/Apps/Alpha.app/Contents/Library/LoginItems/Helper.app/Contents/MacOS/Helper", BundleIDs: []string{"com.example.alpha.helper", "com.example.alpha"}},
		{PID: 20, Exe: "/Support/Alpha/updater", BundleIDs: nil},
		{PID: 40, Exe: "/Apps/Alphabet.app/Contents/MacOS/Alphabet", BundleIDs: []string{"com.example.alphabet"}},
		{PID: 50, Exe: "/Elsewhere/Copy.app/Contents/MacOS/Copy", BundleIDs: []string{"COM.Example.Alpha"}},
		{PID: 60, Exe: "/Moved/Renamed", StartExe: "/Apps/Alpha.app/Contents/MacOS/Old"},
		{PID: 70, Exe: "/usr/bin/other"},
	}}
}

func TestMembersByFolderAndID(t *testing.T) {
	got, err := memberSnap().Members([]string{"/Apps/Alpha.app", "/Support/Alpha"}, []string{"com.example.alpha"})
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	names := map[int]string{}
	for _, m := range got {
		pids = append(pids, m.PID)
		names[m.PID] = m.Name
	}
	if !reflect.DeepEqual(pids, []int{10, 20, 30, 50, 60}) {
		t.Fatalf("%v", pids)
	}
	if names[30] != "Alpha" || names[20] != "updater" || names[10] != "Alpha" || names[50] != "Copy" {
		t.Errorf("%v", names)
	}
}

func TestMembersNoPrefixMatch(t *testing.T) {
	got, err := memberSnap().Members([]string{"/Apps/Alpha.app"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range got {
		if m.PID == 40 {
			t.Error("a sibling that shares a name prefix matched")
		}
	}
	got, _ = memberSnap().Members(nil, []string{"com.example.alph"})
	if len(got) != 0 {
		t.Errorf("an id prefix matched: %v", got)
	}
}

func TestMembersCaseInsensitive(t *testing.T) {
	got, err := memberSnap().Members([]string{"/apps/ALPHA.app"}, []string{"COM.example.ALPHABET"})
	if err != nil || len(got) < 3 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestMembersInvalidInput(t *testing.T) {
	for _, dirs := range [][]string{{"relative"}, {"/a/../b"}, {"/a/"}} {
		if _, err := memberSnap().Members(dirs, nil); err == nil {
			t.Errorf("%v was accepted", dirs)
		}
	}
	for _, owners := range [][]string{{"nodot"}, {"/abs/path"}, {"bad id.x"}} {
		if _, err := memberSnap().Members(nil, owners); err == nil {
			t.Errorf("%v was accepted", owners)
		}
	}
}

func TestMembersIncomplete(t *testing.T) {
	s := Snap{Unreadable: 2, Procs: []Process{{PID: 1, Exe: "/x/y"}}}
	if _, err := s.Members([]string{"/Apps/Alpha.app"}, nil); !errors.Is(err, ErrIncomplete) {
		t.Errorf("%v", err)
	}
	s.Procs = append(s.Procs, Process{PID: 2, Exe: "/Apps/Alpha.app/Contents/MacOS/Alpha"})
	got, err := s.Members([]string{"/Apps/Alpha.app"}, nil)
	if err != nil || len(got) != 1 {
		t.Errorf("a match is a match: %v %v", got, err)
	}
	if got, err := (Snap{Unreadable: 3}).Members(nil, nil); err != nil || len(got) != 0 {
		t.Errorf("nothing asked: %v %v", got, err)
	}
}

func TestMembersMatchedIsTheFolderAsGiven(t *testing.T) {
	dir := t.TempDir()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := Snap{Procs: []Process{{PID: 1, Exe: real + "/App.app/Contents/MacOS/App"}, {PID: 2, Exe: "/x/y", BundleIDs: []string{"Com.Example.Id"}}}}
	got, err := s.Members([]string{dir}, []string{"com.example.id"})
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].Matched != dir || got[1].Matched != "com.example.id" {
		t.Errorf("matched %q %q", got[0].Matched, got[1].Matched)
	}
}

func TestSeenSaysNothingAboutWhatWasNotSeen(t *testing.T) {
	s := Snap{Unreadable: 5, Procs: []Process{{PID: 1, Exe: "/x/y"}}}
	got, err := s.Seen([]string{"/Apps/Alpha.app"}, nil)
	if err != nil || len(got) != 0 {
		t.Errorf("%v %v", got, err)
	}
}

func TestCouldBelongRules(t *testing.T) {
	unseen := func(pid int, owner bool, uid uint32, ppid int, name string) Unseen {
		return Unseen{PID: pid, OwnerKnown: owner, UID: uid, PPID: ppid, Name: name}
	}
	snap := Snap{Unreadable: 7, Unseen: []Unseen{
		unseen(10, true, 0, 1, "launchd2"),           // root, other name, parent outside: cannot be
		unseen(11, true, 0, 1, "Alpha"),              // the program's name
		unseen(12, true, 501, 1, "other"),            // me, other name: cannot be
		unseen(13, true, 502, 1, "other"),            // another person: always counts
		unseen(14, false, 0, 0, ""),                  // the table does not answer: counts
		unseen(15, true, 0, 30, "worker"),            // child of a program of the set
		unseen(16, true, 0, 15, "grandchild"),        // child of a child
		unseen(17, true, 400, 1, "AlphaWithAVeryLo"), // a system user, the name cut to 16
		unseen(18, true, 0, 1, "ALPHA"),              // the name, in another case
	}}
	got := snap.CouldBelong(501, []int{30}, []string{"Alpha", "AlphaWithAVeryLongNameX"}, false)
	var pids []int
	for _, u := range got {
		pids = append(pids, u.PID)
	}
	// 7 counted and 9 described: no entry is missing, so nothing is unbounded.
	want := []int{11, 13, 14, 15, 16, 17, 18}
	if !reflect.DeepEqual(pids, want) {
		t.Errorf("could belong %v, want %v", pids, want)
	}
	// A count with no entry for it is not bounded and counts.
	more := Snap{Unreadable: 3, Unseen: []Unseen{unseen(10, true, 0, 1, "launchd2")}}
	if got := more.CouldBelong(501, nil, []string{"Alpha"}, false); len(got) != 2 {
		t.Errorf("an unbounded count: %v", got)
	}
	if got := (Snap{}).CouldBelong(501, nil, nil, false); len(got) != 0 {
		t.Errorf("nothing unread: %v", got)
	}
}

func TestCouldBelongAnyOfMineWhenNoNamesAreKnown(t *testing.T) {
	snap := Snap{Unreadable: 3, Unseen: []Unseen{
		{PID: 11, OwnerKnown: true, UID: 501, PPID: 1, Name: "x"},
		{PID: 12, OwnerKnown: true, UID: 0, PPID: 1, Name: "y"},
		{PID: 13, OwnerKnown: true, UID: 205, PPID: 1, Name: "z"},
	}}
	got := snap.CouldBelong(501, nil, nil, true)
	if len(got) != 1 || got[0].PID != 11 {
		t.Errorf("%v", got)
	}
	if got := snap.CouldBelong(501, nil, nil, false); len(got) != 0 {
		t.Errorf("with the names known and none matching: %v", got)
	}
}

// The kernel keeps 16 bytes of the name. Both sides are cut at 16 bytes and
// then compared without regard to case.
func TestCouldBelongComparesNamesAsTheKernelStoresThem(t *testing.T) {
	// A name cut inside a character: 7 two-byte letters and the first byte of
	// an eighth make 15 bytes and a half; with ten of them the cut is at 16.
	name := strings.Repeat("\u00e9", 10) // 20 bytes
	comm := name[:16]
	// A name whose lower case has another length: U+0130 is two bytes and its
	// lower case three. Cut first, the two sides are the same eight letters.
	dotted := strings.Repeat("\u0130", 10)
	for _, c := range []struct{ label, program, comm string }{
		{"cut inside a character", name, comm},
		{"another case", "AlphaProgram", "alphaprogram"},
		{"a longer name cut at 16", "AlphaProgramLongName", "AlphaProgramLong"},
		{"the lower case has another length", dotted, dotted[:16]},
	} {
		snap := Snap{Unreadable: 1, Unseen: []Unseen{{PID: 5, OwnerKnown: true, UID: 0, PPID: 1, Name: c.comm}}}
		if got := snap.CouldBelong(501, nil, []string{c.program}, false); len(got) != 1 {
			t.Errorf("%s: missed (%q against %q)", c.label, c.program, c.comm)
		}
	}
	snap := Snap{Unreadable: 1, Unseen: []Unseen{{PID: 5, OwnerKnown: true, UID: 0, PPID: 1, Name: "AlphaProgramLonX"}}}
	if got := snap.CouldBelong(501, nil, []string{"AlphaProgramLongName"}, false); len(got) != 0 {
		t.Errorf("a different name matched: %v", got)
	}
	if cutName("short") != "short" || len(cutName(strings.Repeat("a", 40))) != 16 {
		t.Error("cutName")
	}
}
