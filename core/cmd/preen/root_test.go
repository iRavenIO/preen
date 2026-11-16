//go:build preentest

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/records"
	rootengine "gitlab.com/koushamad/preen/core/root"
)

const goneID = "com.gone.app"

// rootWorld makes a fake home with a Trash, a fake system root with the
// folders of /Library and one folder an app left behind. The root engine's
// seams say it is root, for the person who owns the fake home.
func rootWorld(t *testing.T) (home, item, personDir string) {
	t.Helper()
	home = fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for _, d := range []string{"Applications", "System/Applications", "Library/LaunchDaemons",
		"Library/LaunchAgents", "Library/PrivilegedHelperTools", "Library/Application Support", "Users/person", "private/var/root"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Root's own log place, as part 5's commands open it (root.OpenRootLog).
	os.Chmod(filepath.Join(sys, "private/var/root"), 0o750)
	t.Cleanup(rootengine.SetRootHomeForTest("/var/root"))
	personDir = filepath.Join(sys, "Users/person")
	if err := os.Mkdir(filepath.Join(personDir, ".Trash"), 0o700); err != nil {
		t.Fatal(err)
	}
	item = filepath.Join(sys, "Library/Application Support", goneID)
	put(t, filepath.Join(item, "a.bin"), 1)
	old := time.Now().Add(-90 * 24 * time.Hour)
	os.Chtimes(filepath.Join(item, "a.bin"), old, old)
	os.Chtimes(item, old, old)
	uid := uint32(os.Getuid())
	if uid < 501 {
		t.Skip("the person must have a user id of at least 501")
	}
	t.Cleanup(rootengine.SetRealUIDForTest(uid))
	t.Cleanup(rootengine.SetSudoUIDForTest(strconv.Itoa(int(uid)), true))
	t.Cleanup(rootengine.SetPersonLookupForTest(func(u uint32) (rootengine.UserEntry, error) {
		return rootengine.UserEntry{UID: u, GID: uint32(os.Getgid()), Home: "/Users/person"}, nil
	}))
	t.Cleanup(rootengine.SetGiveForTest(func(int, uint32, uint32) (int, error) { return 0, nil }))
	return home, item, personDir
}

const supportPath = "/Library/Application Support/" + goneID

// Mutation caught: the command acts, or opens the log, without root.
func TestRootActionsNeedSudo(t *testing.T) {
	home, item, _ := rootWorld(t)
	for _, args := range [][]string{
		{"root", "free"},
		{"root", "remove-system-file", goneID, supportPath},
		{"root", "stop-daemon", goneID, goneID},
	} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "sudo preen root") || !strings.Contains(r.err, "nothing was done") {
			t.Errorf("%v: code %d stderr %q", args, r.code, r.err)
		}
	}
	if !exists(filepath.Join(item, "a.bin")) || exists(filepath.Join(home, "Library/Application Support/preen")) {
		t.Error("something was done or logged")
	}
}

// Mutation caught: a dry run needs root, changes the tree or creates the log.
func TestRootDryRunChangesNothing(t *testing.T) {
	home, _, _ := rootWorld(t)
	before := snapshot(t, home)
	for _, args := range [][]string{
		{"root", "remove-system-file", "--dry-run", goneID, supportPath},
		{"root", "free", "--dry-run"},
	} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "Dry run") || !strings.Contains(r.stdout, "nothing is deleted") && !strings.Contains(r.stdout, "purge") {
			t.Errorf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
	if !same(before, snapshot(t, home)) {
		t.Error("the home changed")
	}
	if exists(filepath.Join(home, "Library/Application Support/preen")) {
		t.Error("a dry run created the log folder")
	}
	// A refused dry run says why and exits as a failure.
	r := runCmd(t, opts{}, "root", "remove-system-file", "--dry-run", "com.apple.x", "/Library/Application Support/com.apple.x")
	if r.code != exitFailed || !strings.Contains(r.stdout, "refused (apple)") {
		t.Errorf("code %d out %q", r.code, r.stdout)
	}
	r = runCmd(t, opts{}, "root", "stop-daemon", "--dry-run", "com.apple.x", "com.apple.x")
	if r.code != exitFailed || !strings.Contains(r.stdout, "refused (apple)") {
		t.Errorf("stop-daemon: code %d out %q", r.code, r.stdout)
	}
}

// Mutation caught: the real run does not move the item, or leaves no lines.
func TestRootRemoveAsRootMovesToTrashAndLogs(t *testing.T) {
	_, item, person := rootWorld(t)
	t.Cleanup(rootengine.SetEffectiveUIDForTest(0))
	r := runCmd(t, opts{root: true}, "root", "remove-system-file", goneID, supportPath)
	if r.code != exitOK || !strings.Contains(r.stdout, "was moved to your Trash") || !strings.Contains(r.stdout, "Recorded in") {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if exists(item) || !exists(filepath.Join(person, ".Trash", goneID, "a.bin")) {
		t.Error("the item did not move")
	}
	lr := result{stdout: rootLogText(t, person)}
	if !strings.Contains(lr.stdout, "root  asked remove-system-file") || !strings.Contains(lr.stdout, "did remove-system-file") {
		t.Errorf("log: %q", lr.stdout)
	}
	// A second run is refused: the item is gone.
	r = runCmd(t, opts{root: true}, "root", "remove-system-file", goneID, supportPath)
	if r.code != exitFailed || !strings.Contains(r.stdout, "refused (gone)") {
		t.Errorf("code %d out %q", r.code, r.stdout)
	}
}

func TestRootUsageAndHelp(t *testing.T) {
	rootWorld(t)
	if r := runCmd(t, opts{}, "root", "remove-system-file", goneID); r.code != exitUsage {
		t.Errorf("one argument: code %d", r.code)
	}
	if r := runCmd(t, opts{}, "root"); r.code != exitUsage {
		t.Errorf("no action: code %d", r.code)
	}
	for _, a := range [][]string{{"root", "--help"}, {"root", "free", "--help"}, {"root", "remove-system-file", "--help"}, {"root", "stop-daemon", "--help"}} {
		r := runCmd(t, opts{}, a...)
		if r.code != exitOK || !strings.Contains(r.stdout, "--dry-run") && !strings.Contains(r.stdout, "dry-run") {
			t.Errorf("%v: code %d", a, r.code)
		}
		if a[len(a)-2] != "root" && !strings.Contains(r.stdout, "ever deleted") && a[1] != "stop-daemon" {
			t.Errorf("%v: help does not say nothing is deleted", a)
		}
	}
	if r := runCmd(t, opts{}, "root", "stop-daemon", "--help"); !strings.Contains(r.stdout, "Nothing is removed") {
		t.Error("stop-daemon help")
	}
}

// Mutation caught: the command does not say how many entries stayed owned by
// someone other than the person, or what that means for emptying the Trash.
func TestRootRemoveSaysWhatWasLeft(t *testing.T) {
	_, _, person := rootWorld(t)
	t.Cleanup(rootengine.SetEffectiveUIDForTest(0))
	t.Cleanup(rootengine.SetGiveForTest(func(int, uint32, uint32) (int, error) { return 2, nil }))
	r := runCmd(t, opts{root: true}, "root", "remove-system-file", goneID, supportPath)
	if r.code != exitOK || !exists(filepath.Join(person, ".Trash", goneID)) {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	for _, s := range []string{
		"2 entries of the item stayed owned by someone other than you",
		"You can still move the item out of the Trash, but emptying the Trash may need an administrator.",
	} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("out %q lacks %q", r.stdout, s)
		}
	}
}

// rootLogText reads root's own log (the engine's, in root's home, not the
// person's) as lines "root  asked <action>" and "root  did <action>".
func rootLogText(t *testing.T, personDir string) string {
	t.Helper()
	sys := filepath.Dir(filepath.Dir(personDir))
	st, err := records.Open(filepath.Join(sys, "private/var/root/Library/Application Support/preen"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	err = st.ReadEntries(func(e records.Entry) error {
		if e.Root == nil {
			return nil
		}
		switch e.Root.State {
		case records.RootAsked:
			fmt.Fprintf(&b, "root  asked %s\n", e.Root.Action)
		case records.RootDone:
			fmt.Fprintf(&b, "root  did %s\n", e.Root.Action)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// personDirOf is the person's folder in the fake system root of rootWorld.
func personDirOf(t *testing.T) string {
	t.Helper()
	p, err := paths.SystemPath("/Users/person")
	if err != nil {
		t.Fatal(err)
	}
	return p
}
