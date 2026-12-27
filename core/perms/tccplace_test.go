//go:build preentest

package perms

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every process, file and folder of these tests is made by the test. Nothing
// reads a real process, a real database or the real container.

const testUUID = "0A1B2C3D-4E5F-6789-ABCD-EF0123456789"

const simulatorTccd = "/Library/Developer/CoreSimulator/Volumes/iOS_23A1/Library/Developer/CoreSimulator/Profiles/Runtimes/iOS 26.0.simruntime/Contents/Resources/RuntimeRoot/System/Library/PrivateFrameworks/TCC.framework/Support/tccd"

func containerFile(uuid string) string {
	return containerRootPath + "/" + uuid + "/Data/Library/Application Support/com.apple.TCC/TCC.db"
}

func myUID() uint32 { return uint32(os.Getuid()) }

type container struct {
	f    fixture
	root string
	dir  string // the folder that holds TCC.db
	file string
}

// newContainer makes a fake home, a fake container with a version 37 database
// and a process list with one tccd that holds the container file open.
func newContainer(t *testing.T) container {
	t.Helper()
	f := newFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetContainerRootForTest(root))
	t.Cleanup(SetMacOSMajorForTest(27))
	dir := filepath.Join(root, testUUID, "Data", "Library", "Application Support", "com.apple.TCC")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "TCC.db")
	if err := BuildDatabaseForTest(file, v37(37)+rowsV37); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	c := container{f: f, root: root, dir: dir, file: file}
	setProcs(t, []ProcForTest{{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath}},
		map[int][]string{100: {containerFile(testUUID)}})
	return c
}

// setProcs sets the process list and the open files by process.
func setProcs(t *testing.T, procs []ProcForTest, files map[int][]string) {
	t.Helper()
	t.Cleanup(SetProcessesForTest(func() ([]ProcForTest, error) { return procs, nil }))
	t.Cleanup(SetOpenFilesForTest(func(pid int) ([]string, error) {
		f, ok := files[pid]
		if !ok {
			return nil, errors.New("not a process of the test")
		}
		return f, nil
	}))
}

func TestContainerIsRead(t *testing.T) {
	c := newContainer(t)
	r := read(PersonDB)
	if r.State != StateOK || r.Place != PlaceContainer || r.Version != 37 || len(r.Rows) != 8 || r.Reason != "" {
		t.Fatalf("%+v", r)
	}
	if s := r.Source(); s.Place != PlaceContainer || s.State != StateOK {
		t.Errorf("source %+v", s)
	}
	// The system database does not come from the container.
	c.f.build(t, SystemDB, v37(37)+rowsV37)
	if s := read(SystemDB); s.State != StateOK || s.Place != "" {
		t.Errorf("system %+v", s)
	}
}

func TestLegacyPathOnMacOS27(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(SetMacOSMajorForTest(27))
	f.build(t, PersonDB, v37(37)+rowsV37)
	// The system reports the path with its links resolved.
	setProcs(t, []ProcForTest{{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath}},
		map[int][]string{100: {resolved(t, f.file(PersonDB)), "/dev/null"}})
	r := read(PersonDB)
	if r.State != StateOK || r.Place != PlaceLegacy || len(r.Rows) != 8 {
		t.Fatalf("%+v", r)
	}
}

func TestOldMacOSNeverAsksForProcesses(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(SetMacOSMajorForTest(26))
	f.build(t, PersonDB, v37(37)+rowsV37)
	t.Cleanup(SetProcessesForTest(func() ([]ProcForTest, error) {
		t.Error("the process list was read on an old macOS")
		return nil, nil
	}))
	r := read(PersonDB)
	if r.State != StateOK || r.Place != PlaceLegacy {
		t.Fatalf("%+v", r)
	}
}

func TestTwoTccdOfThePersonTheSimulatorOneIsNotPicked(t *testing.T) {
	c := newContainer(t)
	asked := map[int]bool{}
	procs := []ProcForTest{
		{PID: 200, UID: myUID(), PPID: 1, Path: simulatorTccd},
		{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath},
		{PID: 300, UID: myUID() + 1, PPID: 1, Path: tccdPath},    // another user's
		{PID: 400, UID: myUID(), PPID: 77, Path: tccdPath},       // not started by launchd
		{PID: 500, UID: myUID(), PPID: 1, Path: tccdPath + "-x"}, // another program
	}
	t.Cleanup(SetProcessesForTest(func() ([]ProcForTest, error) { return procs, nil }))
	t.Cleanup(SetOpenFilesForTest(func(pid int) ([]string, error) {
		asked[pid] = true
		if pid == 100 {
			return []string{containerFile(testUUID)}, nil
		}
		return []string{containerFile("FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF")}, nil
	}))
	r := read(PersonDB)
	if r.State != StateOK || r.Place != PlaceContainer {
		t.Fatalf("%+v", r)
	}
	for _, pid := range []int{200, 300, 400, 500} {
		if asked[pid] {
			t.Errorf("the open files of process %d were read", pid)
		}
	}
	_ = c
}

func TestOnlyTheWrongTccdIsNotFound(t *testing.T) {
	newContainer(t)
	for name, p := range map[string]ProcForTest{
		"simulator":    {PID: 200, UID: myUID(), PPID: 1, Path: simulatorTccd},
		"other user":   {PID: 300, UID: myUID() + 1, PPID: 1, Path: tccdPath},
		"not launchd":  {PID: 400, UID: myUID(), PPID: 2, Path: tccdPath},
		"another name": {PID: 500, UID: myUID(), PPID: 1, Path: "/usr/local/bin/tccd"},
	} {
		t.Run(name, func(t *testing.T) {
			setProcs(t, []ProcForTest{p}, map[int][]string{p.PID: {containerFile(testUUID)}})
			wantUnknown(t, read(PersonDB), ReasonNotFound)
		})
	}
}

func TestNoProcessAndNoListAreNotFound(t *testing.T) {
	newContainer(t)
	setProcs(t, nil, nil)
	wantUnknown(t, read(PersonDB), ReasonNotFound)
	t.Cleanup(SetProcessesForTest(func() ([]ProcForTest, error) { return nil, errors.New("no") }))
	wantUnknown(t, read(PersonDB), ReasonNotFound)
}

func TestTwoSystemTccdAreAmbiguous(t *testing.T) {
	newContainer(t)
	setProcs(t, []ProcForTest{
		{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath},
		{PID: 101, UID: myUID(), PPID: 1, Path: tccdPath},
	}, map[int][]string{100: {containerFile(testUUID)}, 101: {containerFile(testUUID)}})
	r := read(PersonDB)
	wantUnknown(t, r, ReasonAmbiguous)
	if !strings.Contains(r.Detail, "more than one place") {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestOpenFilesFailureIsNotFound(t *testing.T) {
	newContainer(t)
	setProcs(t, []ProcForTest{{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath}}, map[int][]string{})
	wantUnknown(t, read(PersonDB), ReasonNotFound)
}

func TestPathShapes(t *testing.T) {
	good := containerFile(testUUID)
	cases := map[string]string{
		"lower-case UUID":     strings.Replace(good, testUUID, strings.ToLower(testUUID), 1),
		"short UUID":          strings.Replace(good, testUUID, testUUID[:35], 1),
		"letter G in UUID":    strings.Replace(good, testUUID, "0G1B2C3D-4E5F-6789-ABCD-EF0123456789", 1),
		"hyphen misplaced":    strings.Replace(good, testUUID, "0A1B2C3D4-E5F-6789-ABCD-EF0123456789", 1),
		"extra component":     strings.Replace(good, "/Data/", "/Data/x/", 1),
		"missing component":   strings.Replace(good, "/Data/Library", "/Data", 1),
		"var instead":         strings.Replace(good, "/private/var", "/var", 1),
		"dot dot":             strings.Replace(good, "/Data/Library", "/Data/../Data/Library", 1),
		"double slash":        strings.Replace(good, "/Data/Library", "/Data//Library", 1),
		"another file":        strings.Replace(good, "TCC.db", "TCC.db-wal", 1),
		"another folder":      strings.Replace(good, "ProtectedSystem", "ProtectedSystem2", 1),
		"relative":            strings.TrimPrefix(good, "/"),
		"trailing slash":      good + "/",
		"container root only": containerRootPath,
		"legacy of another":   "/Users/other/Library/Application Support/com.apple.TCC/TCC.db",
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			newContainer(t)
			setProcs(t, []ProcForTest{{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath}}, map[int][]string{100: {p}})
			wantUnknown(t, read(PersonDB), ReasonNotFound)
		})
	}
}

func TestOtherFilesOfTccdAreIgnored(t *testing.T) {
	newContainer(t)
	setProcs(t, []ProcForTest{{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath}}, map[int][]string{100: {
		"/dev/null", "/private/var/db/other.db", containerFile(testUUID), containerFile(testUUID),
	}})
	if r := read(PersonDB); r.State != StateOK {
		t.Fatalf("%+v", r)
	}
}

func TestSeveralDatabasesAreAmbiguous(t *testing.T) {
	c := newContainer(t)
	c.f.build(t, PersonDB, v37(37)+rowsV37)
	for name, files := range map[string][]string{
		"two containers":       {containerFile(testUUID), containerFile("FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF")},
		"container and legacy": {containerFile(testUUID), resolved(t, c.f.file(PersonDB))},
	} {
		t.Run(name, func(t *testing.T) {
			setProcs(t, []ProcForTest{{PID: 100, UID: myUID(), PPID: 1, Path: tccdPath}}, map[int][]string{100: files})
			wantUnknown(t, read(PersonDB), ReasonAmbiguous)
		})
	}
}

func TestChainRefusals(t *testing.T) {
	type tc struct {
		reason string
		set    func(t *testing.T, c container)
	}
	cases := map[string]tc{
		"link for the UUID folder": {ReasonLink, func(t *testing.T, c container) {
			real := filepath.Join(c.root, "real")
			if err := os.Rename(filepath.Join(c.root, testUUID), real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, filepath.Join(c.root, testUUID)); err != nil {
				t.Fatal(err)
			}
		}},
		"link for a folder below": {ReasonLink, func(t *testing.T, c container) {
			lib := filepath.Join(c.root, testUUID, "Data", "Library")
			if err := os.Rename(lib, lib+"-real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(lib+"-real", lib); err != nil {
				t.Fatal(err)
			}
		}},
		"link for the file": {ReasonLink, func(t *testing.T, c container) {
			if err := os.Rename(c.file, c.file+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(c.file+".real", c.file); err != nil {
				t.Fatal(err)
			}
		}},
		"link for the container folder": {ReasonLink, func(t *testing.T, c container) {
			link := c.root + "-link"
			if err := os.Symlink(c.root, link); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(SetContainerRootForTest(link))
		}},
		"UUID folder open to the group": {ReasonWritableByOther, func(t *testing.T, c container) {
			if err := os.Chmod(filepath.Join(c.root, testUUID), 0o770); err != nil {
				t.Fatal(err)
			}
		}},
		"folder below open to others": {ReasonWritableByOther, func(t *testing.T, c container) {
			if err := os.Chmod(c.dir, 0o707); err != nil {
				t.Fatal(err)
			}
		}},
		"container folder open to the group": {ReasonWritableByOther, func(t *testing.T, c container) {
			if err := os.Chmod(c.root, 0o770); err != nil {
				t.Fatal(err)
			}
		}},
		"file writable by the group": {ReasonWritableByOther, func(t *testing.T, c container) {
			if err := os.Chmod(c.file, 0o664); err != nil {
				t.Fatal(err)
			}
		}},
		"folders of another owner": {ReasonWrongOwner, func(t *testing.T, c container) {
			t.Cleanup(SetExpectedOwnerForTest(PersonDB, myUID()+1))
		}},
		"container folder of another owner": {ReasonWrongOwner, func(t *testing.T, c container) {
			t.Cleanup(SetContainerRootOwnerForTest(myUID() + 1))
		}},
		"another device": {ReasonOtherDevice, func(t *testing.T, c container) {
			t.Cleanup(SetDataDeviceForTest(func() (uint64, error) { return 0xdead, nil }))
		}},
		"device not known": {ReasonOpenFailed, func(t *testing.T, c container) {
			t.Cleanup(SetDataDeviceForTest(func() (uint64, error) { return 0, errors.New("no") }))
		}},
		"file over the size cap": {ReasonTooLarge, func(t *testing.T, c container) {
			if err := os.Truncate(c.file, maxDatabaseBytes+1); err != nil {
				t.Fatal(err)
			}
		}},
		"no file": {ReasonNotFound, func(t *testing.T, c container) {
			if err := os.Remove(c.file); err != nil {
				t.Fatal(err)
			}
		}},
		"file is a folder": {ReasonNotRegular, func(t *testing.T, c container) {
			if err := os.Remove(c.file); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(c.file, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		"unknown schema version": {ReasonUntestedVersion, func(t *testing.T, c container) {
			if err := os.Remove(c.file); err != nil {
				t.Fatal(err)
			}
			if err := BuildDatabaseForTest(c.file, v37(99)+rowsV37); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(c.file, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		"not a database": {ReasonNotDatabase, func(t *testing.T, c container) {
			if err := os.WriteFile(c.file, []byte(strings.Repeat("not a database ", 100)), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for name, k := range cases {
		t.Run(name, func(t *testing.T) {
			c := newContainer(t)
			k.set(t, c)
			r := read(PersonDB)
			wantUnknown(t, r, k.reason)
			if r.Place != PlaceContainer {
				t.Errorf("place %q", r.Place)
			}
		})
	}
}

func TestFileAtTheSizeCap(t *testing.T) {
	c := newContainer(t)
	// Exactly at the cap is not refused for size (the sparse tail is read as
	// the database it extends).
	if err := os.Truncate(c.file, maxDatabaseBytes); err != nil {
		t.Fatal(err)
	}
	if r := read(PersonDB); r.Reason == ReasonTooLarge {
		t.Fatalf("at the cap: %+v", r)
	}
	if err := os.Truncate(c.file, maxDatabaseBytes+1); err != nil {
		t.Fatal(err)
	}
	if r := read(PersonDB); r.Reason != ReasonTooLarge {
		t.Fatalf("%+v", r)
	}
	// The system database has the same cap.
	c.f.build(t, SystemDB, v37(37)+rowsV37)
	if err := os.Truncate(c.f.file(SystemDB), maxDatabaseBytes+1); err != nil {
		t.Fatal(err)
	}
	wantUnknown(t, read(SystemDB), ReasonTooLarge)
}

func TestFileReplacedDuringTheReadIsChanged(t *testing.T) {
	c := newContainer(t)
	t.Cleanup(SetAfterReadForTest(func(w Which) {
		if w != PersonDB {
			return
		}
		other := c.file + ".new"
		if err := BuildDatabaseForTest(other, v37(37)+rowsV37); err != nil {
			t.Error(err)
			return
		}
		os.Chmod(other, 0o644)
		os.Rename(other, c.file)
	}))
	wantUnknown(t, read(PersonDB), ReasonChanged)
}

func TestMacOSRefuses(t *testing.T) {
	for _, tc := range []struct {
		fda  bool
		want string
	}{{true, ReasonMacOSRefuses}, {false, ReasonNoAccess}} {
		c := newContainer(t)
		t.Cleanup(SetFullDiskAccessForTest(tc.fda))
		// The system refuses the folder as it does without access.
		if err := os.Chmod(filepath.Join(c.root, testUUID), 0); err != nil {
			t.Fatal(err)
		}
		r := read(PersonDB)
		os.Chmod(filepath.Join(c.root, testUUID), 0o700)
		wantUnknown(t, r, tc.want)
		if r.Place != PlaceContainer {
			t.Errorf("place %q", r.Place)
		}
	}
	// The same holds for the old place and for the system's database.
	f := newFixture(t)
	t.Cleanup(SetMacOSMajorForTest(26))
	t.Cleanup(SetFullDiskAccessForTest(true))
	if err := os.MkdirAll(f.folder(PersonDB), 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chmod(f.folder(PersonDB), 0)
	defer os.Chmod(f.folder(PersonDB), 0o700)
	wantUnknown(t, read(PersonDB), ReasonMacOSRefuses)
	if err := os.MkdirAll(f.folder(SystemDB), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(f.folder(SystemDB), 0)
	defer os.Chmod(f.folder(SystemDB), 0o755)
	wantUnknown(t, read(SystemDB), ReasonMacOSRefuses)
	t.Cleanup(SetFullDiskAccessForTest(false))
	wantUnknown(t, read(SystemDB), ReasonNoAccess)
}

func TestNothingIsWrittenToAContainer(t *testing.T) {
	c := newContainer(t)
	sum := func() [32]byte {
		b, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(b)
	}
	beforeList, beforeSum := listing(t, c.root), sum()
	st0, _ := os.Stat(c.file)
	for i := 0; i < 3; i++ {
		if r := read(PersonDB); r.State != StateOK {
			t.Fatalf("%+v", r)
		}
	}
	if got := listing(t, c.root); got != beforeList {
		t.Errorf("the container changed:\n%s\n---\n%s", beforeList, got)
	}
	if sum() != beforeSum {
		t.Error("the database changed")
	}
	st1, _ := os.Stat(c.file)
	if !st0.ModTime().Equal(st1.ModTime()) {
		t.Error("the modification time changed")
	}
	for _, n := range []string{"TCC.db-wal", "TCC.db-shm", "TCC.db-journal"} {
		if _, err := os.Lstat(filepath.Join(c.dir, n)); err == nil {
			t.Errorf("%s was made", n)
		}
	}
}

func TestContainerWithALogIsMayBeBehind(t *testing.T) {
	c := newContainer(t)
	if err := os.WriteFile(filepath.Join(c.dir, "TCC.db-wal"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := read(PersonDB); r.State != StateOK || !r.MayBeBehind {
		t.Fatalf("%+v", r)
	}
}

func TestNotificationsMovedOnMacOS27(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "Library", "Preferences"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetMacOSMajorForTest(27))
	r := ReadNotifications(context.Background())
	wantListUnknown(t, r, SourceNotifications, ReasonMoved)
	if !strings.Contains(r.Source.Detail, "macOS 27 keeps notification settings") {
		t.Errorf("detail %q", r.Source.Detail)
	}
	t.Cleanup(SetMacOSMajorForTest(28))
	wantListUnknown(t, ReadNotifications(context.Background()), SourceNotifications, ReasonMoved)
	// Before macOS 27 the file is read as it was.
	t.Cleanup(SetMacOSMajorForTest(26))
	wantListUnknown(t, ReadNotifications(context.Background()), SourceNotifications, ReasonNotFound)
}

func TestNewReasonSentences(t *testing.T) {
	for reason, want := range map[string]string{
		ReasonNotFound:     "macOS keeps your privacy choices in a place Preen could not find just now.",
		ReasonAmbiguous:    "macOS showed more than one place for your privacy choices, so Preen does not read any.",
		ReasonMacOSRefuses: "macOS keeps this list to itself on this version.",
		ReasonNoAccess:     "Give Preen Full Disk Access to see them",
	} {
		if got := ReasonText(reason); got != want {
			t.Errorf("%s: %q", reason, got)
		}
	}
	for _, r := range []string{ReasonMoved, ReasonOtherDevice} {
		if ReasonText(r) == "Preen could not read it" {
			t.Errorf("%s has no sentence", r)
		}
	}
}

func TestContainerUUIDForm(t *testing.T) {
	if containerUUID(containerFile(testUUID)) != testUUID {
		t.Error("the good form is not accepted")
	}
	for _, u := range []string{"", "x", testUUID + "0"} {
		if containerUUID(containerFile(u)) != "" {
			t.Errorf("%q accepted", u)
		}
	}
}

func TestRootEngineNeverReadsThePersonsDatabase(t *testing.T) {
	c := newContainer(t)
	c.f.build(t, PersonDB, v37(37)+rowsV37)
	t.Cleanup(SetEffectiveUIDForTest(0))
	t.Cleanup(SetProcessesForTest(func() ([]ProcForTest, error) {
		t.Error("the root engine looked for the person's tccd")
		return nil, nil
	}))
	r := read(PersonDB)
	wantUnknown(t, r, ReasonRootEngine)
	// The system database is still read by root.
	c.f.build(t, SystemDB, v37(37)+rowsV37)
	if s := read(SystemDB); s.State != StateOK {
		t.Errorf("system %+v", s)
	}
}
