//go:build preentest

package root

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/records"
)

// mworld is a fake machine for the root mover: the world of the other tests
// (fake system root, the person's home and Trash) with /Library/Caches, the
// real log place of root in a temporary folder, and the calls that need root
// replaced. The test user plays both the person and root: every file is its
// own, so "owned by root" is the owner view of the test, and a change of owner
// to anybody but the test user is recorded and not made.
type mworld struct {
	*world
	store  *faultStore
	m      *Mover
	caches string

	cmu    sync.Mutex
	chowns []chownCall
	links  []chownCall // owners given to new links by Restore
}

type chownCall struct {
	uid, gid uint32
	ino      uint64 // the object whose owner was changed
}

// faultStore is root's log place that can be told to fail.
type faultStore struct {
	*records.Store
	mu        sync.Mutex
	failState records.RootState
	failPut   string
	puts      []string
	// failMarker makes the marker of a Restore fail to be written.
	failMarker bool
	// failHasMarker makes the check for a marker fail.
	failHasMarker bool
}

func (f *faultStore) HasRestoreMarker(id string) (bool, error) {
	f.mu.Lock()
	fail := f.failHasMarker
	f.mu.Unlock()
	if fail {
		return false, errors.New("i/o error")
	}
	return f.Store.HasRestoreMarker(id)
}

func (f *faultStore) PutRestoreMarker(id string) error {
	f.mu.Lock()
	fail := f.failMarker
	f.mu.Unlock()
	if fail {
		return errors.New("disk full")
	}
	return f.Store.PutRestoreMarker(id)
}

func (f *faultStore) AppendRoot(r records.RootRecord) error {
	f.mu.Lock()
	fail := f.failState != "" && r.State == f.failState
	f.mu.Unlock()
	if fail {
		return errors.New("disk full")
	}
	return f.Store.AppendRoot(r)
}

func (f *faultStore) PutRestore(id, stage string, data []byte) error {
	f.mu.Lock()
	fail := f.failPut == stage
	f.puts = append(f.puts, stage)
	f.mu.Unlock()
	if fail {
		return errors.New("disk full")
	}
	return f.Store.PutRestore(id, stage, data)
}

func newMWorld(t *testing.T) *mworld {
	t.Helper()
	return mworldOf(t, newWorld(t))
}

// newMWorldAt is newMWorld on the folders of another test: its child process.
func newMWorldAt(t *testing.T, sys, eng string) *mworld {
	t.Helper()
	return mworldOf(t, newWorldAt(t, sys, eng))
}

func mworldOf(t *testing.T, w *world) *mworld {
	t.Helper()
	st, err := records.Open(filepath.Join(w.eng, "root-records"))
	if err != nil {
		t.Fatal(err)
	}
	mw := &mworld{world: w, store: &faultStore{Store: st}, caches: filepath.Join(w.sys, "Library", "Caches")}
	w.mkdir(mw.caches)
	m, err := NewMover(mw.store)
	if err != nil {
		t.Fatal(err)
	}
	mw.m = m
	// The test user is root for the owner checks, and the chown of the hand-over
	// and of Restore is recorded; one to the user's own uid is made.
	prevUID, prevChown, prevLookup, prevLink := entryUID, chownFd, lookupOwner, chownLinkAt
	entryUID = func(*unix.Stat_t) uint32 { return 0 }
	chownFd = func(fd int, uid, gid uint32) error {
		var st unix.Stat_t
		unix.Fstat(fd, &st)
		mw.cmu.Lock()
		mw.chowns = append(mw.chowns, chownCall{uid, gid, st.Ino})
		mw.cmu.Unlock()
		if uid == uint32(os.Getuid()) {
			return unix.Fchown(fd, int(uid), int(gid))
		}
		return nil
	}
	chownLinkAt = func(dir int, name string, uid, gid uint32) error {
		st, _ := statEntry(dir, name)
		mw.cmu.Lock()
		mw.links = append(mw.links, chownCall{uid, gid, st.Ino})
		mw.cmu.Unlock()
		return nil
	}
	lookupOwner = func(name string) (uint32, bool) {
		if name == "_nobody" {
			return 241, true
		}
		return 0, false
	}
	t.Cleanup(func() { entryUID, chownFd, lookupOwner, chownLinkAt = prevUID, prevChown, prevLookup, prevLink })
	prevRec, prevSurvey, prevCrash, prevVol, prevHash := maxRecordEntries, maxSurveyEntries, crashAt, entryVolume, maxHashBytes
	prevFlags, prevSpace, prevACL, prevMode := entryFlags, freeSpace, clearACLFd, chmodFd
	t.Cleanup(func() {
		maxRecordEntries, maxSurveyEntries, crashAt, entryVolume, maxHashBytes = prevRec, prevSurvey, prevCrash, prevVol, prevHash
		entryFlags, freeSpace, clearACLFd, chmodFd = prevFlags, prevSpace, prevACL, prevMode
	})
	return mw
}

func (mw *mworld) chownCount() int {
	mw.cmu.Lock()
	defer mw.cmu.Unlock()
	return len(mw.chowns)
}

// cache makes a file of the given size in /Library/Caches.
func (mw *mworld) cache(name, content string) string {
	p := filepath.Join(mw.caches, name)
	mw.write(p, content)
	return p
}

// logical is the path as macOS names it: below the fake system root.
func (mw *mworld) logical(p string) string { return strings.TrimPrefix(p, mw.sys) }

func (mw *mworld) req(p string, owners ...string) MoveRequest {
	mw.t.Helper()
	if len(owners) == 0 {
		owners = []string{"root"}
	}
	st := statOf(mw.t, p)
	return MoveRequest{Path: mw.logical(p), ExpectedOwners: owners, Identity: Identity{
		Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT,
		Birth: time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec))}}
}

func (mw *mworld) move(p string, owners ...string) (MoveResult, error) {
	mw.t.Helper()
	return mw.m.Move(context.Background(), mw.req(p, owners...))
}

func wantMoveError(t *testing.T, err error, state, reason string) *MoveError {
	t.Helper()
	var me *MoveError
	if !errors.As(err, &me) {
		t.Fatalf("error = %v, want a MoveError %s/%s", err, state, reason)
	}
	if me.State != state || me.Reason != reason {
		t.Fatalf("got %s/%s (%s), want %s/%s", me.State, me.Reason, me.Detail, state, reason)
	}
	return me
}

// lines are the root lines of the log, as "action:state:reason".
func (mw *mworld) lines() []string {
	mw.t.Helper()
	var out []string
	err := mw.store.ReadEntries(func(e records.Entry) error {
		if e.Root != nil {
			out = append(out, e.Root.Action+":"+string(e.Root.State)+":"+e.Root.Reason)
		}
		return nil
	})
	if err != nil {
		mw.t.Fatal(err)
	}
	return out
}

func (mw *mworld) wantLines(want ...string) {
	mw.t.Helper()
	got := mw.lines()
	if strings.Join(got, " ") != strings.Join(want, " ") {
		mw.t.Fatalf("root log = %v, want %v", got, want)
	}
}

func (mw *mworld) trashPath(name string) string { return filepath.Join(mw.home, ".Trash", name) }

// untouched says that nothing was moved or given: the paths are where they were
// and no owner was changed.
func (mw *mworld) untouched(paths ...string) {
	mw.t.Helper()
	for _, p := range paths {
		if !exists(p) {
			mw.t.Errorf("%s is gone", p)
		}
	}
	if n := len(mw.trashNames()); n != 0 {
		mw.t.Errorf("the Trash holds %v", mw.trashNames())
	}
	if n := mw.chownCount(); n != 0 {
		mw.t.Errorf("%d owners were changed", n)
	}
}

func TestMoveFileToTheTrashAndGiveIt(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	before := statOf(t, p)
	res, err := mw.move(p)
	if err != nil {
		t.Fatal(err)
	}
	if exists(p) {
		t.Error("the item is still in its place")
	}
	if !exists(mw.trashPath("com.example.cache")) {
		t.Errorf("the item is not in the Trash: %v", mw.trashNames())
	}
	after := statOf(t, mw.trashPath("com.example.cache"))
	if after.Ino != before.Ino || after.Dev != before.Dev {
		t.Error("what is in the Trash is not the object that moved")
	}
	if res.TrashedTo != personHome+"/.Trash/com.example.cache" || !res.Restorable || res.Entries != 1 || len(res.ID) != 32 {
		t.Errorf("result %+v", res)
	}
	if mw.chownCount() != 1 {
		t.Errorf("owner changes: %d, want one (the file)", mw.chownCount())
	}
	mw.wantLines("move:asked:", "move:moved:", "move:done:")
	var ids []string
	mw.store.ReadEntries(func(e records.Entry) error {
		if e.Root != nil {
			ids = append(ids, e.Root.ID)
		}
		return nil
	})
	if len(ids) != 3 || ids[0] != res.ID || ids[1] != res.ID || ids[2] != res.ID {
		t.Errorf("the lines do not carry the id %s: %v", res.ID, ids)
	}
	for _, stage := range []string{"pre", "post"} {
		if _, err := mw.store.GetRestore(res.ID, stage); err != nil {
			t.Errorf("record %s: %v", stage, err)
		}
	}
	if strings.Contains(mw.store.Dir(), mw.home) {
		t.Error("the records are in the person's home")
	}
}

func TestMoveFolderRecordsEveryEntry(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "a"), "aaa")
	mw.write(filepath.Join(dir, "sub", "b"), "bb")
	mw.write(filepath.Join(dir, "sub", "deeper", "c"), "c")
	os.Symlink("a", filepath.Join(dir, "link"))
	res, err := mw.move(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Entries != 7 || !res.Restorable {
		t.Fatalf("result %+v, want 7 entries, restorable", res)
	}
	var pre preRecord
	var post postRecord
	mustJSON(t, mw.store, res.ID, "pre", &pre)
	mustJSON(t, mw.store, res.ID, "post", &post)
	if len(pre.Entries) != 7 || len(post.Entries) != 7 || pre.Place != "/Library/Caches/com.example.cache" || post.TrashName != "com.example.cache" {
		t.Errorf("pre %+v post %+v", pre, post)
	}
	// 6 files and folders were given (not the link): item, a, sub, b, deeper, c.
	if mw.chownCount() != 6 {
		t.Errorf("owner changes: %d, want 6", mw.chownCount())
	}
	got := map[string]entryRec{}
	for _, e := range post.Entries {
		got[e.Path] = e
	}
	if !got["a"].Given || got["link"].Given || got["sub/deeper/c"].CSec == 0 {
		t.Errorf("post entries %+v", got)
	}
}

func mustJSON(t *testing.T, s *faultStore, id, stage string, into any) {
	t.Helper()
	data, err := s.GetRestore(id, stage)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

func TestMoveRefusesALinkedTrash(t *testing.T) {
	mw := newMWorld(t)
	decoy := filepath.Join(mw.sys, "Library", "LaunchDaemons")
	trash := filepath.Join(mw.home, ".Trash")
	if err := os.Remove(trash); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(decoy, trash); err != nil {
		t.Fatal(err)
	}
	p := mw.cache("com.example.cache", "data")
	_, err := mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonNoTrash)
	if !exists(p) {
		t.Error("the item moved")
	}
	if es, _ := os.ReadDir(decoy); len(es) != 0 {
		t.Errorf("something was dropped where the link led: %v", es)
	}
	if mw.chownCount() != 0 {
		t.Error("an owner was changed")
	}
	mw.wantLines("move:asked:", "move:refused:no-trash")
}

func TestMoveRefusesATrashOwnedByAnotherUser(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	mw.m.person = func() (Person, string) {
		pe, why := resolvePerson()
		pe.uid++ // the Trash is the test user's, so it is not this person's
		return pe, why
	}
	_, err := mw.move(p, "any")
	wantMoveError(t, err, StateRefused, ReasonNoTrash)
	mw.untouched(p)
}

func TestMoveRefusesATrashOnAnotherDevice(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	defer SetVolumeForTest(func(role string, dev uint64) uint64 {
		if role == "trash" {
			return dev + 1
		}
		return dev
	})()
	_, err := mw.move(p)
	wantMoveError(t, err, StateFailed, ReasonOtherVolume)
	mw.untouched(p)
}

func TestMoveRefusesAHardLinkInsideAFolder(t *testing.T) {
	mw := newMWorld(t)
	victim := filepath.Join(mw.sys, "Library", "victim")
	mw.write(victim, "secret")
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "fine"), "x")
	mw.mkdir(filepath.Join(dir, "sub"))
	if err := os.Link(victim, filepath.Join(dir, "sub", "linked")); err != nil {
		t.Fatal(err)
	}
	_, err := mw.move(dir)
	me := wantMoveError(t, err, StateRefused, ReasonHardLinks)
	if !strings.Contains(me.Detail, "sub/linked") {
		t.Errorf("detail %q does not name the entry", me.Detail)
	}
	mw.untouched(dir, victim)
}

func TestMoveRefusesAFileWithTwoNames(t *testing.T) {
	mw := newMWorld(t)
	victim := filepath.Join(mw.sys, "Library", "victim")
	mw.write(victim, "secret")
	p := filepath.Join(mw.caches, "x")
	if err := os.Link(victim, p); err != nil {
		t.Fatal(err)
	}
	_, err := mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonHardLinks)
	mw.untouched(p, victim)
}

func TestMoveRefusesAnEntryOnAnotherDeviceInsideAFolder(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "fine"), "x")
	mw.write(filepath.Join(dir, "mnt", "y"), "y")
	entryVolume = func(rel string, st *unix.Stat_t) uint64 {
		if rel == "mnt" {
			return uint64(uint32(st.Dev)) + 1
		}
		return uint64(uint32(st.Dev))
	}
	_, err := mw.move(dir)
	wantMoveError(t, err, StateRefused, ReasonOtherDevice)
	mw.untouched(dir)
}

func TestMoveRefusesAnItemSwappedForALinkBetweenTheCheckAndTheMove(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	target := filepath.Join(mw.sys, "Library", "LaunchDaemons", "com.example.plist")
	mw.write(target, "plist")
	aside := p + ".aside"
	defer SetBeforeMoveForTest(func() {
		os.Rename(p, aside)
		os.Symlink(target, p)
	})()
	_, err := mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonChanged)
	if st := statOf(t, p); uint32(st.Mode)&unix.S_IFMT != unix.S_IFLNK {
		t.Error("the link was replaced")
	}
	if !exists(aside) || !exists(target) {
		t.Error("the original or the target is gone")
	}
	if n := mw.trashNames(); len(n) != 0 || mw.chownCount() != 0 {
		t.Errorf("trash %v, owner changes %d", n, mw.chownCount())
	}
}

func TestMoveRefusesAnItemSwappedForAnotherObject(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	defer SetBeforeMoveForTest(func() {
		os.Rename(p, p+".aside")
		os.WriteFile(p, []byte("other"), 0o644)
	})()
	_, err := mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonChanged)
	if b, _ := os.ReadFile(p); string(b) != "other" || len(mw.trashNames()) != 0 {
		t.Error("the swapped object was moved")
	}
}

func TestMoveRefusesAParentFolderSwappedBetweenTheCheckAndTheMove(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	orig := mw.caches + ".orig"
	defer SetBeforeMoveForTest(func() {
		os.Rename(mw.caches, orig)
		mw.mkdir(mw.caches)
		os.WriteFile(p, []byte("decoy"), 0o644)
	})()
	_, err := mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonChanged)
	if b, _ := os.ReadFile(p); string(b) != "decoy" {
		t.Error("the decoy in the new folder was touched")
	}
	if b, _ := os.ReadFile(filepath.Join(orig, "com.example.cache")); string(b) != "data" {
		t.Error("the original item was touched")
	}
	if len(mw.trashNames()) != 0 || mw.chownCount() != 0 {
		t.Error("something moved or was given")
	}
}

func TestMoveRefusesALinkInThePath(t *testing.T) {
	mw := newMWorld(t)
	// /Library/Caches is a link to another folder.
	real := filepath.Join(mw.sys, "Library", "RealCaches")
	mw.mkdir(real)
	mw.write(filepath.Join(real, "x"), "x")
	// The request carries the identity of the file, so that only the link refuses.
	req := mw.req(filepath.Join(real, "x"))
	req.Path = "/Library/Caches/x"
	os.Remove(mw.caches)
	os.Symlink(real, mw.caches)
	for _, dry := range []bool{true, false} {
		req.DryRun = dry
		_, err := mw.m.Move(context.Background(), req)
		wantMoveError(t, err, StateRefused, ReasonLink)
	}
	if !exists(filepath.Join(real, "x")) || len(mw.trashNames()) != 0 {
		t.Error("something moved")
	}
}

func TestMoveRefusesTheRestrictedFlag(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	// On the item.
	entryFlags = func(st *unix.Stat_t) uint32 {
		if st.Ino == statOf(t, p).Ino {
			return sfRestricted
		}
		return 0
	}
	defer func() { entryFlags = func(st *unix.Stat_t) uint32 { return st.Flags } }()
	_, err := mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonRestricted)
	// On a folder above it.
	caches := statOf(t, mw.caches).Ino
	entryFlags = func(st *unix.Stat_t) uint32 {
		if st.Ino == caches {
			return sfRestricted
		}
		return 0
	}
	_, err = mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonRestricted)
	mw.untouched(p)
}

func TestMoveChecksTheExpectedOwner(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	other := uint32(70000)
	entryUID = func(*unix.Stat_t) uint32 { return other }
	// root is expected, another person's account owns the file.
	_, err := mw.move(p, "root")
	wantMoveError(t, err, StateRefused, ReasonOwnerUnexpected)
	// "any" is root, system accounts and the person, never another account.
	_, err = mw.move(p, "any")
	wantMoveError(t, err, StateRefused, ReasonOwnerUnexpected)
	// A system account the entry names.
	entryUID = func(*unix.Stat_t) uint32 { return 241 }
	_, err = mw.move(p, "root")
	wantMoveError(t, err, StateRefused, ReasonOwnerUnexpected)
	if _, err = mw.move(mw.cache("sys.cache", "x"), "_nobody"); err != nil {
		t.Fatalf("a system account the entry names: %v", err)
	}
	// A name that is not in the user database is not an owner.
	entryUID = func(*unix.Stat_t) uint32 { return 0 }
	_, err = mw.move(p, "_nosuchuser")
	wantMoveError(t, err, StateRefused, ReasonOwnerUnexpected)
	// No expected owner at all.
	_, err = mw.m.Move(context.Background(), MoveRequest{Path: mw.logical(p)})
	wantMoveError(t, err, StateRefused, ReasonNoOwners)
	// The person's own file under "any".
	entryUID = func(*unix.Stat_t) uint32 { return mw.uid }
	if _, err = mw.move(p, "any"); err != nil {
		t.Fatalf("the person's own file under any: %v", err)
	}
}

func TestMoveIsRefusedByTheRootLists(t *testing.T) {
	mw := newMWorld(t)
	keychains := filepath.Join(mw.sys, "Library", "Keychains")
	mw.write(filepath.Join(keychains, "login.keychain"), "k")
	unlisted := filepath.Join(mw.sys, "Library", "Foo")
	mw.write(filepath.Join(unlisted, "x"), "x")
	for _, p := range []string{filepath.Join(keychains, "login.keychain"), filepath.Join(unlisted, "x")} {
		st := statOf(t, p)
		req := MoveRequest{Path: mw.logical(p), ExpectedOwners: []string{"root"}, Identity: Identity{Dev: uint64(uint32(st.Dev)), Ino: st.Ino}}
		_, err := mw.m.Move(context.Background(), req)
		var me *MoveError
		if !errors.As(err, &me) || me.State != StateRefused || (me.Reason != ReasonProtected && me.Reason != ReasonNotAllowed) {
			t.Errorf("%s: %v", p, err)
		}
		if !exists(p) {
			t.Errorf("%s moved", p)
		}
	}
	mw.untouched()
}

func TestMoveNeedsRootAndAPerson(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	restore := SetEffectiveUIDForTest(501)
	_, err := mw.move(p)
	restore()
	wantMoveError(t, err, StateRefused, ReasonNeedsRoot)
	defer SetSudoUIDForTest("", false)()
	_, err = mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonNoPerson)
	mw.untouched(p)
}

func TestMoveDryRunChangesNothing(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "a"), "a")
	snap := mw.snapshot()
	r := mw.req(dir)
	r.DryRun = true
	res, err := mw.m.Move(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Steps) != 1 || res.Entries != 2 || !res.Restorable {
		t.Errorf("result %+v", res)
	}
	after := mw.snapshot()
	if strings.Join(snap, "\n") != strings.Join(after, "\n") {
		t.Error("a dry run changed the machine")
	}
	if len(mw.lines()) != 0 || mw.chownCount() != 0 {
		t.Errorf("a dry run wrote lines or changed owners: %v", mw.lines())
	}
	// A dry run refuses what a real run refuses.
	mw.write(filepath.Join(dir, "sub", "x"), "x")
	os.Link(filepath.Join(dir, "sub", "x"), filepath.Join(dir, "y"))
	_, err = mw.m.Move(context.Background(), r)
	wantMoveError(t, err, StateRefused, ReasonHardLinks)
}

func TestMoveNameInTheTrashNeverCollides(t *testing.T) {
	mw := newMWorld(t)
	mw.write(filepath.Join(mw.home, ".Trash", "x"), "already there")
	p := mw.cache("x", "new")
	res, err := mw.move(p)
	if err != nil {
		t.Fatal(err)
	}
	if res.TrashedTo != personHome+"/.Trash/x 2" {
		t.Errorf("trashed to %s", res.TrashedTo)
	}
	if b, _ := os.ReadFile(mw.trashPath("x")); string(b) != "already there" {
		t.Error("the file in the Trash was overwritten")
	}
}

func TestRecordOverTheCapMovesButCannotBeRestored(t *testing.T) {
	mw := newMWorld(t)
	maxRecordEntries = 3
	dir := filepath.Join(mw.caches, "com.example.cache")
	for i := 0; i < 10; i++ {
		mw.write(filepath.Join(dir, fmt.Sprintf("f%d", i)), "x")
	}
	res, err := mw.move(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Restorable || res.Entries != 11 || !strings.Contains(res.Detail, "Restore is not available") {
		t.Fatalf("result %+v", res)
	}
	var pre preRecord
	mustJSON(t, mw.store, res.ID, "pre", &pre)
	if !pre.Capped || pre.Restorable || len(pre.Entries) != 3 || pre.Count != 11 {
		t.Errorf("the record does not say it is over the cap: %+v", pre)
	}
	if _, err := mw.store.GetRestore(res.ID, "post"); !errors.Is(err, records.ErrNoRestoreFile) {
		t.Errorf("a post record was made for an item over the cap: %v", err)
	}
	// The hand-over was done all the same.
	if mw.chownCount() != 11 {
		t.Errorf("owner changes %d, want 11", mw.chownCount())
	}
	if exists(dir) || !exists(mw.trashPath("com.example.cache")) {
		t.Error("the item did not move")
	}
	_, err = mw.m.Restore(context.Background(), res.ID, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotRestorable)
	if !exists(mw.trashPath("com.example.cache")) {
		t.Error("restore moved an item with no record")
	}
}

func TestSurveyBounds(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	for i := 0; i < 10; i++ {
		mw.write(filepath.Join(dir, fmt.Sprintf("f%d", i)), "x")
	}
	maxSurveyEntries = 5
	_, err := mw.move(dir)
	wantMoveError(t, err, StateRefused, ReasonTooLarge)
	maxSurveyEntries = 1000
	deep := filepath.Join(mw.caches, "deep")
	cur := deep
	for i := 0; i < 5; i++ {
		cur = filepath.Join(cur, "d")
	}
	mw.mkdir(cur)
	prev := maxSurveyDepth
	maxSurveyDepth = 3
	defer func() { maxSurveyDepth = prev }()
	_, err = mw.move(deep)
	wantMoveError(t, err, StateRefused, ReasonTooDeep)
	mw.untouched(dir, deep)
}

// The crash points: a failure after the rename leaves the item in the Trash and
// a clear line; Restore says there is no record and moves nothing; nothing is
// deleted.
func TestCrashBetweenTheRenameAndTheHandOver(t *testing.T) {
	lines := map[string][]string{
		stageAfterRename:    {"move:asked:", "move:failed:not-given"},
		stageAfterMovedLine: {"move:asked:", "move:moved:", "move:failed:not-given"},
		stageAfterHandover:  {"move:asked:", "move:moved:", "move:failed:not-given"},
	}
	for _, stage := range []string{stageAfterRename, stageAfterMovedLine, stageAfterHandover} {
		t.Run(stage, func(t *testing.T) {
			mw := newMWorld(t)
			dir := filepath.Join(mw.caches, "com.example.cache")
			mw.write(filepath.Join(dir, "a"), "a")
			crashAt = func(s string) error {
				if s == stage {
					return errors.New("simulated crash")
				}
				return nil
			}
			res, err := mw.move(dir)
			me := wantMoveError(t, err, StateFailed, ReasonNotGiven)
			if !strings.Contains(me.Detail, "Restore is not available") || !strings.Contains(me.Detail, "in your Trash") {
				t.Errorf("detail %q", me.Detail)
			}
			if res.TrashedTo != personHome+"/.Trash/com.example.cache" || !exists(mw.trashPath("com.example.cache")) {
				t.Errorf("the item is not in the Trash: %+v %v", res, mw.trashNames())
			}
			if exists(dir) {
				t.Error("the item is still in its place as well")
			}
			if b, _ := os.ReadFile(filepath.Join(mw.trashPath("com.example.cache"), "a")); string(b) != "a" {
				t.Error("the content was damaged")
			}
			mw.wantLines(lines[stage]...)
			if stage != stageAfterHandover && mw.chownCount() != 0 {
				t.Errorf("%d owners were changed before the hand-over", mw.chownCount())
			}
			if _, err := mw.store.GetRestore(res.ID, "post"); !errors.Is(err, records.ErrNoRestoreFile) {
				t.Errorf("a post record exists: %v", err)
			}
			// The move line is not a done line: Restore refuses it, says why.
			crashAt = func(string) error { return nil }
			_, err = mw.m.Restore(context.Background(), res.ID, Options{})
			wantMoveError(t, err, StateRefused, ReasonNoRecord)
			if !exists(mw.trashPath("com.example.cache")) || exists(dir) {
				t.Error("restore moved something")
			}
		})
	}
}

func TestAPostRecordThatCannotBeStoredIsSaidAndRestoreRefuses(t *testing.T) {
	mw := newMWorld(t)
	mw.store.failPut = "post"
	p := mw.cache("com.example.cache", "data")
	res, err := mw.move(p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Restorable || !strings.Contains(res.Detail, "Restore is not available") {
		t.Errorf("result %+v", res)
	}
	_, err = mw.m.Restore(context.Background(), res.ID, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotRestorable)
}

func TestNothingMovesWhenThePreRecordCannotBeStored(t *testing.T) {
	mw := newMWorld(t)
	mw.store.failPut = "pre"
	p := mw.cache("com.example.cache", "data")
	_, err := mw.move(p)
	wantMoveError(t, err, StateFailed, ReasonRecordFailed)
	mw.untouched(p)
}

func TestNothingMovesWhenTheAskedLineCannotBeWritten(t *testing.T) {
	mw := newMWorld(t)
	mw.store.failState = records.RootAsked
	p := mw.cache("com.example.cache", "data")
	_, err := mw.move(p)
	if !errors.Is(err, ErrLog) {
		t.Fatalf("error %v", err)
	}
	mw.untouched(p)
}

func TestTheLockRefusesASecondRun(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "data")
	// Another run, as a second Store on the same folder (another open file).
	other, err := records.Open(mw.store.Dir())
	if err != nil {
		t.Fatal(err)
	}
	release, err := other.LockRun()
	if err != nil {
		t.Fatal(err)
	}
	_, err = mw.move(p)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("a move ran while another run held the lock: %v", err)
	}
	if _, _, err := mw.m.Begin(context.Background()); !errors.Is(err, ErrBusy) {
		t.Errorf("Begin: %v", err)
	}
	mw.untouched(p)
	release()
	// The lock is free again; a move takes and gives it up by itself.
	if _, err := mw.move(p); err != nil {
		t.Fatalf("after the other run ended: %v", err)
	}
	ctx, end, err := mw.m.Begin(context.Background())
	if err != nil {
		t.Fatalf("the lock was not given up: %v", err)
	}
	// While a run holds it, moves made with the run's context go on; a second
	// Begin is busy, and so is a request of this same process that is not the
	// run's (the daemon will be one process with many clients).
	if _, _, err := mw.m.Begin(context.Background()); !errors.Is(err, ErrBusy) {
		t.Errorf("second Begin: %v", err)
	}
	if _, err := mw.m.Move(ctx, mw.req(mw.cache("two", "2"))); err != nil {
		t.Errorf("a move inside the run: %v", err)
	}
	if _, err := mw.move(mw.cache("three", "3")); !errors.Is(err, ErrBusy) {
		t.Errorf("a move outside the run, in the same process: %v", err)
	}
	if _, err := mw.m.Restore(context.Background(), strings.Repeat("c", 32), Options{}); !errors.Is(err, ErrBusy) {
		t.Errorf("a restore outside the run, in the same process: %v", err)
	}
	end()
	if _, err := mw.m.Move(ctx, mw.req(mw.cache("four", "4"))); err != nil {
		t.Errorf("after the run, a move with its old context takes the lock for itself: %v", err)
	}
	if _, end, err := mw.m.Begin(context.Background()); err != nil {
		t.Errorf("after the run: %v", err)
	} else {
		end()
	}
}

func TestTheMoverIsNotTheTrashMover(t *testing.T) {
	// The mover has no Move(path) string method: it cannot be handed to code
	// that moves by the Trash API, and nothing in the package can call it.
	var m any = &Mover{}
	if _, ok := m.(interface {
		Move(absPath string) (string, error)
	}); ok {
		t.Error("the root mover has the shape of the Trash mover")
	}
}
