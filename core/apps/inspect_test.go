//go:build preentest

package apps

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestInspectBundleOrdinary(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Notes Pro.app", "com.example.NotesPro")
	got, err := InspectBundle(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "com.example.NotesPro" || !got.OwnedByUser || got.OwnerUID != uint32(os.Getuid()) || !got.ParentWritable ||
		got.SystemExtension || got.HasDaemon {
		t.Errorf("%+v", got)
	}
	if got.Dev == 0 || got.Dev != got.ParentDev || got.Dev != got.Identity.Dev || got.Identity.Type != unix.S_IFDIR || got.Identity.Ino == 0 {
		t.Errorf("devices and identity: %+v", got)
	}
	// It is what the index sees.
	a := find(t, f.build(), p)
	if a.Identity != got.Identity || a.Dev != got.Dev || a.OwnerUID != got.OwnerUID || a.ParentWritable != got.ParentWritable {
		t.Errorf("index %+v, inspect %+v", a, got)
	}
	// A bundle in ~/Applications, and one a folder deeper.
	u := f.app(f.user, "Sub/Deep.app", "com.example.Deep")
	if g, err := InspectBundle(u); err != nil || g.ID != "com.example.Deep" {
		t.Errorf("%+v %v", g, err)
	}
}

func TestInspectBundleFlags(t *testing.T) {
	f := newFake(t)
	ext := f.app(f.apps, "Ext.app", "com.example.Ext")
	write(t, filepath.Join(ext, "Contents", "Library", "SystemExtensions", "x.systemextension", "Contents", "Info.plist"), plist("com.example.Ext.sext", "", ""))
	daemon := f.app(f.apps, "Daemon.app", "com.example.Daemon")
	write(t, filepath.Join(daemon, "Contents", "Library", "LaunchDaemons", "a.plist"), "x")
	helper := f.app(f.apps, "Helper.app", "com.example.Helper")
	write(t, filepath.Join(helper, "Contents", "Library", "LaunchServices", "a.helper"), "x")
	empty := f.app(f.apps, "Empty.app", "com.example.Empty")
	mkdir(t, filepath.Join(empty, "Contents", "Library", "LaunchDaemons"))
	mkdir(t, filepath.Join(empty, "Contents", "Library", "SystemExtensions"))
	for p, want := range map[string][2]bool{ext: {true, false}, daemon: {false, true}, helper: {false, true}, empty: {false, false}} {
		g, err := InspectBundle(p)
		if err != nil || g.SystemExtension != want[0] || g.HasDaemon != want[1] {
			t.Errorf("%s: %+v %v, want ext %v daemon %v", p, g, err, want[0], want[1])
		}
	}
	// A link in the daemon folder's place cannot be judged: an error.
	l := f.app(f.apps, "Link.app", "com.example.Link")
	symlink(t, f.home, filepath.Join(l, "Contents", "Library"))
	if g, err := InspectBundle(l); err == nil {
		t.Errorf("a link in Contents/Library gave %+v", g)
	}
}

// The uid and write seams are the ones the index uses.
func TestInspectBundleUsesTheUIDAndWriteSeams(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Foo.app", "com.example.Foo")
	defer SetUIDForTest(uint32(os.Getuid()) + 1)()
	g, err := InspectBundle(p)
	if err != nil || g.OwnedByUser {
		t.Errorf("owned by another user: %+v %v", g, err)
	}
	restore := SetWritableForTest(func(string) bool { return false })
	g, err = InspectBundle(p)
	restore()
	if err != nil || g.ParentWritable {
		t.Errorf("parent not writable: %+v %v", g, err)
	}
}

func TestInspectBundleWrapperAndNoID(t *testing.T) {
	f := newFake(t)
	w := filepath.Join(f.apps, "Phone.app")
	write(t, filepath.Join(w, "Wrapper", "Phone.app", "Info.plist"), plist("com.example.Phone", "", ""))
	if g, err := InspectBundle(w); err != nil || g.ID != "com.example.Phone" {
		t.Errorf("wrapper: %+v %v", g, err)
	}
	none := filepath.Join(f.apps, "Empty.app")
	mkdir(t, none)
	if g, err := InspectBundle(none); err != nil || g.ID != "" {
		t.Errorf("no plist: %+v %v", g, err)
	}
	noKey := filepath.Join(f.apps, "NoKey.app")
	write(t, filepath.Join(noKey, "Contents", "Info.plist"), plist("", "NoKey", ""))
	if g, err := InspectBundle(noKey); err != nil || g.ID != "" {
		t.Errorf("no id key: %+v %v", g, err)
	}
	bad := filepath.Join(f.apps, "Bad.app")
	write(t, filepath.Join(bad, "Contents", "Info.plist"), "not a plist")
	if _, err := InspectBundle(bad); err == nil {
		t.Error("an unreadable plist is an error")
	}
}

func TestInspectBundleRefusesWhatItCannotSeeForCertain(t *testing.T) {
	f := newFake(t)
	real := f.app(f.apps, "Real.app", "com.example.Real")
	link := filepath.Join(f.apps, "Link.app")
	symlink(t, real, link)
	file := filepath.Join(f.apps, "File.app")
	write(t, file, "x")
	mkdir(t, filepath.Join(f.apps, "Folder"))
	for name, p := range map[string]string{
		"link as the bundle": link,
		"a file":             file,
		"missing":            filepath.Join(f.apps, "Missing.app"),
		"relative":           "Real.app",
		"not clean":          f.apps + "/x/../Real.app",
		"not a bundle name":  filepath.Join(f.apps, "Folder"),
		"NUL":                f.apps + "/Real\x00.app",
		"root":               "/",
	} {
		if g, err := InspectBundle(p); err == nil {
			t.Errorf("%s: %+v", name, g)
		}
	}
}

// Links above the app folder are resolved, as the fake roots need; the bundle
// is still opened through a no-link handle of its parent.
func TestInspectBundleThroughALinkAboveTheParent(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Real.app", "com.example.Real")
	via := filepath.Join(t.TempDir(), "via")
	symlink(t, f.apps, via)
	g, err := InspectBundle(filepath.Join(via, "Real.app"))
	if err != nil || g.ID != "com.example.Real" {
		t.Fatalf("%+v %v", g, err)
	}
	if want, _ := InspectBundle(p); want.Identity != g.Identity {
		t.Error("different identity through the link")
	}
}

func TestInspectBundleAskedTwiceSeesAChange(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Foo.app", "com.example.Foo")
	a, err := InspectBundle(p)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(p, "Contents", "Info.plist"), plist("com.example.Other", "Foo", ""))
	write(t, filepath.Join(p, "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
	b, err := InspectBundle(p)
	if err != nil || b.ID != "com.example.Other" || !b.HasDaemon || b.Identity != a.Identity {
		t.Errorf("%+v %v", b, err)
	}
	// Replaced by another folder: a new identity.
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	f.app(f.apps, "Foo.app", "com.example.Foo")
	c, err := InspectBundle(p)
	if err != nil || c.Identity == a.Identity {
		t.Errorf("replaced bundle has the old identity: %+v %v", c, err)
	}
}

// InspectBundleAs says what the person could do, never what the process's own
// user id could: the same bundle is "owned by the user" for the person that owns
// it and not for another, and the process's own user id and write access are not
// read. The subject must be valid.
func TestInspectBundleAsReadsThePersonNotTheProcess(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Notes Pro.app", "com.example.NotesPro")
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(f.home)
	if err != nil {
		t.Fatal(err)
	}
	// The process's own id is made to be someone else: it must not matter.
	defer SetUIDForTest(st.Uid + 7)()
	defer SetWritableForTest(func(string) bool { return false })()
	own := Subject{Home: home, UID: st.Uid, GIDs: []uint32{st.Gid}}
	got, err := InspectBundleAs(p, own)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "com.example.NotesPro" || !got.OwnedByUser || got.OwnerUID != st.Uid || !got.ParentWritable {
		t.Errorf("for the owner: %+v", got)
	}
	other := Subject{Home: home, UID: st.Uid + 1, GIDs: []uint32{st.Gid + 1000}}
	got, err = InspectBundleAs(p, other)
	if err != nil {
		t.Fatal(err)
	}
	if got.OwnedByUser || got.ID != "com.example.NotesPro" {
		t.Errorf("for another person: %+v", got)
	}
	// A subject that is not a person is refused, and nothing is read.
	for _, bad := range []Subject{{Home: home, UID: 0, GIDs: []uint32{20}}, {Home: home, UID: 501}, {Home: "home", UID: 501, GIDs: []uint32{20}}} {
		if _, err := InspectBundleAs(p, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
