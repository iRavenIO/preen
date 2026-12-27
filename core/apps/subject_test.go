//go:build preentest

package apps

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The index built as root asks the Subject, not the process: ~/Applications is
// the person's, "owned by the user" and "the folder the user can write" are
// measured for the person's user id and groups.
func TestBuildAsRootUsesTheSubjectNotTheProcess(t *testing.T) {
	f := newFake(t)
	own := f.app(f.apps, "Own.app", "com.example.own")
	home := f.app(f.user, "Home.app", "com.example.home")
	me := uint32(os.Getuid())
	gid := uint32(os.Getgid())

	// The person is the owner: bundle and folder are theirs.
	ix, err := BuildAsRoot(context.Background(), Subject{Home: f.home, UID: me, GIDs: []uint32{gid}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{own, home} {
		if a := find(t, ix, p); !a.OwnedByUser || !a.ParentWritable {
			t.Errorf("%s: owned %v writable %v", p, a.OwnedByUser, a.ParentWritable)
		}
	}

	// Another user id: nothing is theirs, and the folders (mode 0755) are not
	// writable for others. The process's own seams are not asked.
	t.Cleanup(SetUIDForTest(me))
	t.Cleanup(SetWritableForTest(func(string) bool { return true }))
	ix, err = BuildAsRoot(context.Background(), Subject{Home: f.home, UID: me + 1, GIDs: []uint32{gid + 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{own, home} {
		if a := find(t, ix, p); a.OwnedByUser || a.ParentWritable {
			t.Errorf("%s: owned %v writable %v", p, a.OwnedByUser, a.ParentWritable)
		}
	}

	// A folder the group can write is the person's when they are in the group.
	if err := os.Chmod(f.apps, 0o775); err != nil {
		t.Fatal(err)
	}
	if statOf(t, f.apps).Gid == gid {
		ix, _ = BuildAsRoot(context.Background(), Subject{Home: f.home, UID: me + 1, GIDs: []uint32{gid}})
		if a := find(t, ix, own); !a.ParentWritable {
			t.Error("a folder the group can write is not the person's, though they are in the group")
		}
		ix, _ = BuildAsRoot(context.Background(), Subject{Home: f.home, UID: me + 1, GIDs: []uint32{gid + 1}})
		if a := find(t, ix, own); a.ParentWritable {
			t.Error("a folder the group can write is the person's, though they are not in the group")
		}
	}
}

func TestBuildAsRootRefusesAnUnusablePerson(t *testing.T) {
	f := newFake(t)
	for name, s := range map[string]Subject{
		"root":         {Home: f.home, UID: 0, GIDs: []uint32{20}},
		"no groups":    {Home: f.home, UID: 501},
		"relative":     {Home: "home", UID: 501, GIDs: []uint32{20}},
		"not clean":    {Home: f.home + "/../x", UID: 501, GIDs: []uint32{20}},
		"empty":        {},
		"home missing": {Home: filepath.Join(f.home, "nope"), UID: 501, GIDs: []uint32{20}},
	} {
		if ix, err := BuildAsRoot(context.Background(), s); err == nil || ix != nil {
			t.Errorf("%s: built %v, %v", name, ix, err)
		}
	}
}

// A folder with an access list is not the person's to write, even when the mode
// bits say so, and a list that cannot be read counts as one.
func TestBuildAsRootAFolderWithAnAccessListIsNotWritable(t *testing.T) {
	f := newFake(t)
	own := f.app(f.apps, "Own.app", "com.example.own")
	me, gid := uint32(os.Getuid()), uint32(os.Getgid())
	sub := Subject{Home: f.home, UID: me, GIDs: []uint32{gid}}
	ix, _ := BuildAsRoot(context.Background(), sub)
	if !find(t, ix, own).ParentWritable {
		t.Fatal("without a list the owner can write the folder")
	}
	for name, stub := range map[string]func(string) (bool, error){
		"a list":        func(string) (bool, error) { return true, nil },
		"an unread one": func(string) (bool, error) { return false, os.ErrPermission },
	} {
		restore := SetFolderACLForTest(stub)
		ix, _ = BuildAsRoot(context.Background(), sub)
		restore()
		if find(t, ix, own).ParentWritable {
			t.Errorf("%s: the folder is writable", name)
		}
	}
}
