//go:build preentest

package root

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/records"
)

// The tests of the second review of R3 (docs/research/review-r3-second.md).

// setACL puts an access list entry on a path, or skips the test.
func setACL(t *testing.T, p string) {
	t.Helper()
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow list", p).CombinedOutput(); err != nil {
		t.Skipf("chmod +a: %v %s", err, out)
	}
	if out, _ := exec.Command("/bin/ls", "-led", p).CombinedOutput(); !strings.Contains(string(out), "everyone") {
		t.Skipf("no access list was set: %s", out)
	}
}

func TestHasACLReadsTheListByDescriptor(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := func() int {
		fd, err := unix.Open(f, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { unix.Close(fd) })
		return fd
	}
	if has, err := hasACL(open()); err != nil || has {
		t.Fatalf("a file with no list: %v %v", has, err)
	}
	setACL(t, f)
	fd := open()
	if has, err := hasACL(fd); err != nil || !has {
		t.Fatalf("a file with a list: %v %v", has, err)
	}
	if err := clearACL(fd); err != nil {
		t.Fatal(err)
	}
	if has, err := hasACL(fd); err != nil || has {
		t.Fatalf("after the list was cleared: %v %v", has, err)
	}
}

// Note 3: a staging level with an access list is refused, even with mode 0700,
// and nothing is made inside it.
// Mutation caught: rootOnly looks at the mode only.
func TestRestoreRefusesAStagingFolderWithAnAccessList(t *testing.T) {
	for _, level := range []string{stagingOwnName, stagingOwnName + "/" + stagingName} {
		t.Run(level, func(t *testing.T) {
			mw := newMWorld(t)
			dir, res := mw.movedFolder()
			own := mw.lib("Application Support", stagingOwnName)
			mw.mkdir(filepath.Join(own, stagingName))
			os.Chmod(own, 0o700)
			os.Chmod(filepath.Join(own, stagingName), 0o700)
			setACL(t, mw.lib("Application Support", filepath.FromSlash(level)))
			_, err := mw.restore(res.ID)
			me := wantMoveError(t, err, StateRefused, ReasonStaging)
			if !strings.Contains(me.Detail, "access list") {
				t.Errorf("detail %q", me.Detail)
			}
			if exists(dir) || len(mw.staged()) != 0 || !exists(mw.trashPath("com.example.cache")) {
				t.Errorf("something moved or was made: staged %v", mw.staged())
			}
		})
	}
}

// Point 9: a staging folder with a file flag set (immutable) is refused.
func TestRestoreRefusesAStagingFolderWithAFlag(t *testing.T) {
	for _, level := range []string{stagingOwnName, stagingOwnName + "/" + stagingName} {
		t.Run(level, func(t *testing.T) {
			mw := newMWorld(t)
			dir, res := mw.movedFolder()
			own := mw.lib("Application Support", stagingOwnName)
			mw.mkdir(filepath.Join(own, stagingName))
			os.Chmod(own, 0o700)
			os.Chmod(filepath.Join(own, stagingName), 0o700)
			flagged := mw.lib("Application Support", filepath.FromSlash(level))
			if err := unix.Chflags(flagged, ufImmutable); err != nil {
				t.Skip("cannot set uchg:", err)
			}
			clearFlags(t, flagged)
			_, err := mw.restore(res.ID)
			me := wantMoveError(t, err, StateRefused, ReasonStaging)
			if !strings.Contains(me.Detail, "file flag") {
				t.Errorf("detail %q", me.Detail)
			}
			if exists(dir) || len(mw.staged()) != 0 {
				t.Errorf("something was put back or made: %v", mw.staged())
			}
		})
	}
}

// rewritePre changes the entry record "pre" of a move on disk, as a damaged or
// forged record would be.
func rewritePre(t *testing.T, mw *mworld, id string, change func(m map[string]any)) {
	t.Helper()
	p := filepath.Join(mw.store.Dir(), "restore", id+".pre.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	b, _ = json.Marshal(m)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Note 4: the name in the record must be the last name of the place, and a plain
// name. It goes straight to the calls that make and rename.
// Mutation caught: loadRestore does not look at Name.
func TestRestoreRefusesABadNameInTheRecord(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "../x", "x\x00y", "other", "/", "com.example.cache/"} {
		t.Run(strings.ReplaceAll(name, "\x00", "NUL"), func(t *testing.T) {
			mw := newMWorld(t)
			dir, res := mw.movedFolder()
			rewritePre(t, mw, res.ID, func(m map[string]any) { m["name"] = name })
			_, err := mw.restore(res.ID)
			wantMoveError(t, err, StateRefused, ReasonNoRecord)
			if exists(dir) || len(mw.staged()) != 0 {
				t.Error("something was put back or made")
			}
			dry := Options{DryRun: true}
			if _, err := mw.m.Restore(context.Background(), res.ID, dry); err == nil {
				t.Error("the dry run accepted it")
			}
		})
	}
}

// Note 5: a setuid or setgid entry that is not the person's is refused, whoever
// owns it; the person's own is not.
// Mutation caught: only root's entries are refused.
func TestMoveRefusesASetIDEntryThatIsNotThePersons(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "tool"), "x")
	tool := statOf(t, filepath.Join(dir, "tool")).Ino
	for _, mode := range []os.FileMode{0o755 | os.ModeSetuid, 0o755 | os.ModeSetgid} {
		os.Chmod(filepath.Join(dir, "tool"), mode)
		for _, c := range []struct {
			uid     uint32
			refused bool
		}{{0, true}, {1, true}, {241, true}, {499, true}, {uint32(os.Getuid()), false}} {
			entryUID = func(st *unix.Stat_t) uint32 {
				if st.Ino == tool {
					return c.uid
				}
				return 0
			}
			r := mw.req(dir)
			r.DryRun = true
			_, err := mw.m.Move(context.Background(), r)
			if c.refused {
				wantMoveError(t, err, StateRefused, ReasonSetID)
			} else if err != nil {
				t.Errorf("a set-id entry of the person: %v", err)
			}
		}
	}
	// And with no set-id bit, a system account's entry is moved, as before.
	os.Chmod(filepath.Join(dir, "tool"), 0o755)
	entryUID = func(st *unix.Stat_t) uint32 {
		if st.Ino == tool {
			return 241
		}
		return 0
	}
	r := mw.req(dir)
	r.DryRun = true
	if _, err := mw.m.Move(context.Background(), r); err != nil {
		t.Errorf("a system account's plain entry: %v", err)
	}
}

// Note 6: the survey reads whether any entry has extended attributes (names
// only); the answer is in the dry run, the record and the Restore texts, which
// say that attributes are not put back.
// Mutation caught: the attributes are not looked at; the Restore text says
// "byte for byte" with no word about attributes.
func TestExtendedAttributesAreReportedAndNotPutBack(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	f := filepath.Join(dir, "a")
	mw.write(f, "aaa")
	mw.write(filepath.Join(dir, "plain"), "p")
	if err := unix.Setxattr(f, "dev.koushamad.preen.test", []byte("v"), 0); err != nil {
		t.Skip("cannot set an attribute:", err)
	}
	dry := mw.req(dir)
	dry.DryRun = true
	dres, err := mw.m.Move(context.Background(), dry)
	if err != nil || !dres.Attributes {
		t.Fatalf("dry run: %+v %v", dres, err)
	}
	res, err := mw.move(dir)
	if err != nil || !res.Attributes {
		t.Fatalf("move: %+v %v", res, err)
	}
	var pre preRecord
	mustJSON(t, mw.store, res.ID, "pre", &pre)
	if !pre.Attributes {
		t.Error("the entry record does not say that there are attributes")
	}
	dr, err := mw.m.Restore(context.Background(), res.ID, Options{DryRun: true})
	if err != nil || !strings.Contains(strings.Join(dr.Steps, " "), "Extended attributes are not put back, and the item had some") {
		t.Errorf("dry restore %+v %v", dr, err)
	}
	got, err := mw.restore(res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Detail, "Extended attributes are not put back, and the item had some") ||
		strings.Contains(got.Detail, "every file was checked byte for byte") {
		t.Errorf("detail %q", got.Detail)
	}
	buf := make([]byte, 4096)
	n, _ := unix.Listxattr(f, buf)
	if strings.Contains(string(buf[:max(n, 0)]), "dev.koushamad.preen.test") {
		t.Error("the restored file has the attribute")
	}
}

// Whatever the survey found, the Restore text says that attributes are not put
// back, and says what it found.
func TestRestoreTextAlwaysSaysAttributesAreNotPutBack(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	got, err := mw.restore(res.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := "the item had none that were found"
	if res.Attributes {
		want = "and the item had some"
	}
	if !strings.Contains(got.Detail, "Extended attributes are not put back") || !strings.Contains(got.Detail, want) ||
		!strings.Contains(got.Detail, "byte for byte") {
		t.Errorf("detail %q, want it to say %q", got.Detail, want)
	}
}

// Note 8: the name in the Trash is swapped after the rename and before the check
// of it. Nothing is given. The message does not say the item is still in its
// place; the log gets a moved line with the name that was moved to, so that
// nothing is lost, and then the failed line.
// Mutation caught: the old text ("still in its place"); no moved line.
func TestTheNameInTheTrashSwappedAfterTheRename(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "real")
	aside := filepath.Join(mw.home, "aside")
	swaps := 0
	t.Cleanup(SetGiveHooksForTest(nil, nil, func(name string) {
		swaps++
		os.Rename(mw.trashPath(name), aside)
		os.WriteFile(mw.trashPath(name), []byte("decoy"), 0o644)
	}))
	res, err := mw.move(p)
	me := wantMoveError(t, err, StateFailed, ReasonChanged)
	if swaps != 1 {
		t.Fatalf("swaps %d", swaps)
	}
	for _, bad := range []string{"still in its place", "is still in"} {
		if strings.Contains(me.Detail, bad) {
			t.Errorf("the message says %q: %s", bad, me.Detail)
		}
	}
	for _, want := range []string{"Nothing was given to you", "not handed over", "com.example.cache", "is not known"} {
		if !strings.Contains(me.Detail, want) {
			t.Errorf("the message does not say %q: %s", want, me.Detail)
		}
	}
	if mw.chownCount() != 0 {
		t.Errorf("%d owners were changed", mw.chownCount())
	}
	if b, _ := os.ReadFile(aside); string(b) != "real" {
		t.Error("the checked item is not where the swap put it")
	}
	mw.wantLines("move:asked:", "move:moved:changed", "move:failed:changed")
	lines, _ := mw.store.RootLines(res.ID)
	if len(lines) != 3 || lines[1].State != records.RootMoved || lines[1].TrashedTo != trashed("com.example.cache") ||
		lines[1].Restorable || !strings.Contains(lines[1].Detail, "Nothing was given to you") {
		t.Errorf("lines %+v", lines)
	}
	// Restore is not offered for it.
	_, err = mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonNoRecord)
}

// Point 9: the old place's parent is swapped for another folder between the first
// and the second look at it.
// Mutation caught: the second look does not compare the folder with the one that
// was held and recorded.
func TestRestoreWhenTheParentIsSwappedBeforeTheSecondLook(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	swapped := 0
	onStep(t, func(stage string) {
		if stage == "built" {
			swapped++
			os.Rename(mw.caches, mw.caches+".aside")
			mw.mkdir(mw.caches)
		}
	})
	_, err := mw.restore(res.ID)
	me := wantMoveError(t, err, StateRefused, ReasonChanged)
	if swapped != 1 || !strings.Contains(me.Detail, "not the one") {
		t.Errorf("swapped %d, detail %q", swapped, me.Detail)
	}
	if es, _ := os.ReadDir(mw.caches); len(es) != 0 {
		t.Errorf("something was put in the new folder: %v", es)
	}
	if exists(filepath.Join(mw.caches+".aside", "com.example.cache")) || exists(dir) {
		t.Error("something was put back")
	}
	if len(mw.staged()) != 0 || !exists(mw.trashPath("com.example.cache")) {
		t.Errorf("staging %v", mw.staged())
	}
}

// The parent is swapped after the second look and before the rename: the rename
// goes through the folder that is held, so the swapped-in folder is never
// written, and the copy is in the folder that was held (the one that was moved).
func TestRestoreWhenTheParentIsSwappedAtTheRename(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	swapped := 0
	onStep(t, func(stage string) {
		if stage == "rename" {
			swapped++
			os.Rename(mw.caches, mw.caches+".aside")
			mw.mkdir(mw.caches)
		}
	})
	if _, err := mw.restore(res.ID); err != nil {
		t.Fatal(err)
	}
	if swapped != 1 {
		t.Fatalf("swapped %d", swapped)
	}
	if es, _ := os.ReadDir(mw.caches); len(es) != 0 || exists(dir) {
		t.Errorf("the swapped-in folder was written: %v", es)
	}
	if b, _ := os.ReadFile(filepath.Join(mw.caches+".aside", "com.example.cache", "a")); string(b) != "aaa" {
		t.Errorf("the copy is not in the folder that was held: %q", b)
	}
	if len(mw.staged()) != 0 {
		t.Errorf("staging %v", mw.staged())
	}
}

// Point 9: a file changes in the middle of the copy (after its first chunk, with
// its size kept): the hash does not match, nothing is put back, the attempt is
// cleared.
// Mutation caught: the copy is not hashed against the record.
func TestRestoreWhenAFileChangesInTheMiddleOfTheCopy(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	big := make([]byte, 3<<20)
	for i := range big {
		big[i] = byte(i % 251)
	}
	mw.mkdir(dir)
	if err := os.WriteFile(filepath.Join(dir, "big"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := mw.move(dir)
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	onStep(t, func(stage string) {
		if stage == "chunk:big" && changed == 0 {
			changed++
			f, err := os.OpenFile(filepath.Join(mw.trashPath("com.example.cache"), "big"), os.O_WRONLY, 0)
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			f.WriteAt([]byte{0xff, 0xfe, 0xfd}, 2<<20)
		}
	})
	_, err = mw.restore(res.ID)
	me := wantMoveError(t, err, StateRefused, ReasonChanged)
	if changed != 1 || !strings.Contains(me.Detail, "big was changed") {
		t.Errorf("changed %d, detail %q", changed, me.Detail)
	}
	if exists(dir) || len(mw.staged()) != 0 {
		t.Errorf("something was put back, or the attempt was not cleared: %v", mw.staged())
	}
}
