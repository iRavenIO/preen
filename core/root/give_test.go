//go:build preentest

package root

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"
)

// A test user can give a file to a group it is a member of. Group 12
// ("everyone") is one on a Mac, and none of the test files has it to begin
// with, so a change of group shows which object was given. No test runs as
// root and none changes an owner to somebody else.
const otherGroup = 12

func needGroup(t *testing.T) {
	t.Helper()
	gs, _ := os.Getgroups()
	for _, g := range gs {
		if g == otherGroup {
			if os.Getgid() == otherGroup {
				t.Skip("the test user's own group is the group the tests change to")
			}
			return
		}
	}
	t.Skip("the test user is not in group 12, the group the tests change to")
}

func statOf(t *testing.T, p string) unix.Stat_t {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func sameOwnerAndMode(a, b unix.Stat_t) bool {
	return a.Uid == b.Uid && a.Gid == b.Gid && a.Mode == b.Mode
}

// raceRounds is how many rounds each variant of the swap race runs.
const raceRounds = 400

// The second line behind TestGiveFollowsTheHandleNotTheName: a hand-over that
// looks the item up by name (fchownat, chown, lchown, a stat and then a change
// by name) can be beaten by a name swapped for a hard link to another file. In
// each round a second goroutine keeps swapping the name of the moved item, or
// of one of its children, with a hard link to a victim file; the victim must
// never change. Whether a swap lands in the short gap between two calls is a
// matter of chance, so this test may miss what the hooks test catches.
func TestGiveCannotBeRedirectedByASwap(t *testing.T) {
	needGroup(t)
	for _, kind := range []string{"file", "folder-child", "folder-top"} {
		t.Run(kind, func(t *testing.T) {
			base, _ := filepath.EvalSymlinks(t.TempDir())
			src, trash := filepath.Join(base, "src"), filepath.Join(base, "trash")
			os.Mkdir(src, 0o700)
			os.Mkdir(trash, 0o700)
			victim := filepath.Join(base, "victim")
			if err := os.WriteFile(victim, []byte("secret"), 0o644); err != nil {
				t.Fatal(err)
			}
			vst := statOf(t, victim)
			sfd, err := openFolder(src)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(sfd)
			tfd, err := openFolder(trash)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(tfd)
			var swaps atomic.Int64
			for i := 0; i < raceRounds; i++ {
				name := fmt.Sprintf("com.gone.app.helper%d", i)
				item := filepath.Join(src, name)
				// What the swapper swaps, in the Trash after the move.
				var a, b string
				switch kind {
				case "file":
					os.WriteFile(item, []byte("x"), 0o755)
					b = filepath.Join(trash, fmt.Sprintf("decoy%d", i))
					os.Link(victim, b)
					a = filepath.Join(trash, name)
				case "folder-child":
					os.Mkdir(item, 0o755)
					os.WriteFile(filepath.Join(item, "child"), []byte("x"), 0o644)
					os.Link(victim, filepath.Join(item, "decoy"))
					a = filepath.Join(trash, name, "child")
					b = filepath.Join(trash, name, "decoy")
				case "folder-top":
					os.Mkdir(item, 0o755)
					os.WriteFile(filepath.Join(item, "child"), []byte("x"), 0o644)
					d := filepath.Join(trash, fmt.Sprintf("decoy%d", i))
					os.Mkdir(d, 0o755)
					os.Link(victim, filepath.Join(d, "child"))
					a, b = filepath.Join(trash, name), d
				}
				want := identityOf(&[]unix.Stat_t{statOf(t, item)}[0])
				var stop, giving atomic.Bool
				var wg sync.WaitGroup
				wg.Add(1)
				go func() {
					defer wg.Done()
					for !stop.Load() {
						if unix.RenamexNp(a, b, unix.RENAME_SWAP) == nil && giving.Load() {
							swaps.Add(1)
						}
					}
				}()
				_, _, pr := renameAndGive(sfd, name, want, tfd, nil, func(efd int) (int, error) {
					giving.Store(true)
					defer giving.Store(false)
					return giveHandle(efd, uint32(os.Getuid()), otherGroup)
				})
				stop.Store(true)
				wg.Wait()
				// A swap of the item's own name between the rename and the check
				// after it ends the move as changed with nothing given (S1); any
				// other problem is a failure.
				if pr != nil && pr.reason != ReasonChanged {
					t.Fatalf("round %d: %s: %s", i, pr.reason, pr.detail)
				}
				if got := statOf(t, victim); !sameOwnerAndMode(vst, got) {
					t.Fatalf("round %d: the victim changed: gid %d mode %o, was gid %d mode %o", i, got.Gid, got.Mode, vst.Gid, vst.Mode)
				}
			}
			t.Logf("%d rounds, %d successful swaps while the item was being given", raceRounds, swaps.Load())
		})
	}
}

// The control of the race test: a by-name hand-over, as the first version of
// this package did it (stat the name, then change the owner by name), is
// beaten by the same swap. It only reports; whether a swap lands inside the
// short gap is a matter of chance.
func TestControlByNameHandOverLoses(t *testing.T) {
	needGroup(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	trash := filepath.Join(base, "trash")
	os.Mkdir(trash, 0o700)
	victim := filepath.Join(base, "victim")
	os.WriteFile(victim, []byte("secret"), 0o644)
	vst := statOf(t, victim)
	item := filepath.Join(trash, "item")
	os.WriteFile(item, []byte("x"), 0o755)
	decoy := filepath.Join(trash, "decoy")
	os.Link(victim, decoy)
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			unix.RenamexNp(item, decoy, unix.RENAME_SWAP)
		}
	}()
	fd, _ := openFolder(trash)
	defer unix.Close(fd)
	won := -1
	for i := 0; i < 100000 && won < 0; i++ {
		var st unix.Stat_t
		if unix.Fstatat(fd, "item", &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Nlink > 1 {
			continue
		}
		unix.Fchownat(fd, "item", os.Getuid(), otherGroup, unix.AT_SYMLINK_NOFOLLOW)
		if !sameOwnerAndMode(vst, statOf(t, victim)) {
			won = i
		}
	}
	stop.Store(true)
	wg.Wait()
	t.Logf("by-name hand-over: victim changed at attempt %d (-1: not within 100000)", won)
}

// Mutation caught: the owner or the bits of the tree are not changed, the
// setuid and setgid bits stay, or a child is given after the folder.
func TestGiveHandleGivesAFileAndAFolder(t *testing.T) {
	needGroup(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	f := filepath.Join(base, "f")
	os.WriteFile(f, []byte("x"), 0o644)
	os.Chmod(f, 0o755|os.ModeSetuid|os.ModeSetgid)
	if statOf(t, f).Mode&(unix.S_ISUID|unix.S_ISGID) == 0 {
		t.Skip("this file system does not keep setuid bits for this user")
	}
	d := filepath.Join(base, "d")
	os.MkdirAll(filepath.Join(d, "sub"), 0o755)
	os.WriteFile(filepath.Join(d, "sub", "g"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(d, "h"), []byte("x"), 0o644)
	os.Chmod(filepath.Join(d, "h"), 0o755|os.ModeSetuid)
	fd, _ := openFolder(base)
	defer unix.Close(fd)
	for _, name := range []string{"f", "d"} {
		efd, _, err := openEntry(fd, name)
		if err != nil {
			t.Fatal(err)
		}
		left, err := giveHandle(efd, uint32(os.Getuid()), otherGroup)
		unix.Close(efd)
		if err != nil || left != 0 {
			t.Fatalf("%s: left %d, %v", name, left, err)
		}
	}
	for _, p := range []string{f, d, filepath.Join(d, "sub"), filepath.Join(d, "sub", "g"), filepath.Join(d, "h")} {
		st := statOf(t, p)
		if st.Gid != otherGroup || st.Mode&(unix.S_ISUID|unix.S_ISGID) != 0 {
			t.Errorf("%s: gid %d mode %o", p, st.Gid, st.Mode)
		}
	}
	if statOf(t, filepath.Join(d, "h")).Mode&0o111 == 0 {
		t.Error("the permission bits other than setuid and setgid were cleared")
	}
}

// Mutation caught: a link is followed or given, a fifo is opened and given, a
// file with several links is given, or an entry on another volume is entered.
func TestGiveLeavesLinksAndOddEntriesAlone(t *testing.T) {
	needGroup(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	victim := filepath.Join(base, "victim")
	os.WriteFile(victim, []byte("secret"), 0o644)
	vst := statOf(t, victim)
	item := filepath.Join(base, "item")
	os.Mkdir(item, 0o755)
	os.WriteFile(filepath.Join(item, "plain"), []byte("x"), 0o644)
	os.Symlink(victim, filepath.Join(item, "link"))
	os.Symlink(item, filepath.Join(item, "dirlink"))
	if err := unix.Mkfifo(filepath.Join(item, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Link(victim, filepath.Join(item, "hard"))
	fd, _ := openFolder(base)
	defer unix.Close(fd)
	efd, _, err := openEntry(fd, "item")
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(efd)
	left, err := giveHandle(efd, uint32(os.Getuid()), otherGroup)
	if err != nil {
		t.Fatal(err)
	}
	if left != 4 {
		t.Errorf("left = %d, want 4 (two links, a fifo, a file with two links)", left)
	}
	if !sameOwnerAndMode(vst, statOf(t, victim)) {
		t.Error("the victim of a link or hard link was changed")
	}
	for _, n := range []string{"link", "dirlink", "fifo", "hard"} {
		if statOf(t, filepath.Join(item, n)).Gid == otherGroup {
			t.Errorf("%s was given", n)
		}
	}
	for _, p := range []string{item, filepath.Join(item, "plain")} {
		if statOf(t, p).Gid != otherGroup {
			t.Errorf("%s was not given", p)
		}
	}
}

// Mutation caught: the volume of a child is not compared with the item's.
func TestGiveLeavesAnotherVolumeAlone(t *testing.T) {
	needGroup(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	item := filepath.Join(base, "item")
	os.MkdirAll(filepath.Join(item, "mnt"), 0o755)
	os.WriteFile(filepath.Join(item, "mnt", "f"), []byte("x"), 0o644)
	n := 0
	t.Cleanup(SetVolumeForTest(func(role string, dev uint64) uint64 {
		if role != "item" {
			return dev
		}
		n++
		if n == 3 { // the top, the top again as the walk starts, then mnt
			return dev + 1
		}
		return dev
	}))
	fd, _ := openFolder(base)
	defer unix.Close(fd)
	efd, _, _ := openEntry(fd, "item")
	defer unix.Close(efd)
	left, err := giveHandle(efd, uint32(os.Getuid()), otherGroup)
	if err != nil || left != 1 {
		t.Fatalf("left %d, %v", left, err)
	}
	if statOf(t, filepath.Join(item, "mnt")).Gid == otherGroup || statOf(t, filepath.Join(item, "mnt", "f")).Gid == otherGroup {
		t.Error("the other volume was entered")
	}
	if statOf(t, item).Gid != otherGroup {
		t.Error("the item itself was not given")
	}
}

// Mutation caught: an item that is a link or a device is given.
func TestGiveRefusesWhatIsNotAFileOrFolder(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	unix.Mkfifo(filepath.Join(base, "fifo"), 0o644)
	fd, _ := openFolder(base)
	defer unix.Close(fd)
	efd, _, err := openEntry(fd, "fifo")
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(efd)
	if _, err := giveHandle(efd, uint32(os.Getuid()), uint32(os.Getgid())); err == nil {
		t.Error("a fifo was given")
	}
	os.Symlink("/etc", filepath.Join(base, "link"))
	if _, _, err := openEntry(fd, "link"); err == nil {
		t.Error("a link was opened")
	}
}

// Mutation caught: the entry is not opened with no-follow, or its identity is
// not compared with the one that was checked.
func TestRenameAndGiveChecksTheOpenedObject(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	src, trash := filepath.Join(base, "src"), filepath.Join(base, "trash")
	os.Mkdir(src, 0o700)
	os.Mkdir(trash, 0o700)
	os.WriteFile(filepath.Join(src, "a"), []byte("x"), 0o644)
	sfd, _ := openFolder(src)
	defer unix.Close(sfd)
	tfd, _ := openFolder(trash)
	defer unix.Close(tfd)
	want := identityOf(&[]unix.Stat_t{statOf(t, filepath.Join(src, "a"))}[0])
	gave := 0
	give := func(int) (int, error) { gave++; return 0, nil }
	os.Remove(filepath.Join(src, "a"))
	os.WriteFile(filepath.Join(src, "a"), []byte("y"), 0o644)
	if _, _, pr := renameAndGive(sfd, "a", want, tfd, nil, give); pr == nil || pr.reason != ReasonChanged || gave != 0 {
		t.Errorf("a replaced file: %+v gave %d", pr, gave)
	}
	os.Remove(filepath.Join(src, "a"))
	os.Symlink("/etc/hosts", filepath.Join(src, "a"))
	if _, _, pr := renameAndGive(sfd, "a", want, tfd, nil, give); pr == nil || pr.reason != ReasonChanged || gave != 0 {
		t.Errorf("a link: %+v", pr)
	}
	if es, _ := os.ReadDir(trash); len(es) != 0 {
		t.Error("something reached the Trash")
	}
}

// Mutation caught: EXDEV from the system is reported as another failure (or
// swallowed into a copy), and any other error is taken for another volume.
func TestMoveIntoMapsTheSystemErrors(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	src, trash := filepath.Join(base, "src"), filepath.Join(base, "trash")
	os.Mkdir(src, 0o700)
	os.Mkdir(trash, 0o700)
	os.WriteFile(filepath.Join(src, "a"), []byte("x"), 0o644)
	sfd, _ := openFolder(src)
	defer unix.Close(sfd)
	tfd, _ := openFolder(trash)
	defer unix.Close(tfd)
	prev := renameat
	defer func() { renameat = prev }()
	renameat = func(int, string, int, string, uint32) error { return unix.EXDEV }
	if _, err := moveInto(sfd, "a", tfd); err != errOtherVolume {
		t.Errorf("EXDEV: %v", err)
	}
	renameat = func(int, string, int, string, uint32) error { return unix.EPERM }
	if _, err := moveInto(sfd, "a", tfd); err == nil || err == errOtherVolume {
		t.Errorf("EPERM: %v", err)
	}
	calls := 0
	renameat = func(a int, n string, b int, to string, f uint32) error {
		calls++
		if calls < 3 {
			return unix.EEXIST
		}
		return prev(a, n, b, to, f)
	}
	final, err := moveInto(sfd, "a", tfd)
	if err != nil || final != "a 3" {
		t.Errorf("EEXIST twice: %q %v", final, err)
	}
	if exists(filepath.Join(src, "a")) || !exists(filepath.Join(trash, "a 3")) {
		t.Error("the item did not move by the third name")
	}
}

// Mutation caught: the plist is read from an object other than the one that
// was described (inode or device not compared).
func TestReadEntryMustBeTheDescribedObject(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(base, "a"), []byte("aaa"), 0o644)
	os.WriteFile(filepath.Join(base, "b"), []byte("bbb"), 0o644)
	fd, _ := openFolder(base)
	defer unix.Close(fd)
	stA, _ := statEntry(fd, "a")
	if b, err := readEntry(fd, "a", stA, 100); err != nil || string(b) != "aaa" {
		t.Fatalf("the described file: %q %v", b, err)
	}
	if _, err := readEntry(fd, "b", stA, 100); err == nil {
		t.Error("another file was read as the described one")
	}
	dev := stA
	dev.Dev++
	if _, err := readEntry(fd, "a", dev, 100); err == nil {
		t.Error("another device was read as the described one")
	}
	os.Symlink(filepath.Join(base, "a"), filepath.Join(base, "l"))
	stL, _ := statEntry(fd, "l")
	if _, err := readEntry(fd, "l", stL, 100); err == nil {
		t.Error("a link was read")
	}
	if _, err := readEntry(fd, "a", stA, 2); err == nil {
		t.Error("a file over the limit was read")
	}
}
