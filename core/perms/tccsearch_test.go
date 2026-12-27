//go:build preentest

package perms

import (
	"os"
	"path/filepath"
	"testing"
)

// The walk to a privacy database opens every folder for search only. These
// tests make the folders that macOS makes: closed for reading, open for
// search.

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder modes")
	}
}

// searchOnly gives every folder from the container down to the file's folder
// the mode that allows search and refuses reading.
func searchOnly(t *testing.T, c container) {
	t.Helper()
	chain := []string{filepath.Join(c.root, testUUID)}
	for _, p := range []string{"Data", "Library", "Application Support", "com.apple.TCC"} {
		chain = append(chain, filepath.Join(chain[len(chain)-1], p))
	}
	for _, d := range chain {
		if err := os.Chmod(d, 0o100); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, d := range chain {
			os.Chmod(d, 0o700)
		}
	})
}

func TestContainerFoldersThatRefuseReadingAreWalked(t *testing.T) {
	skipIfRoot(t)
	c := newContainer(t)
	searchOnly(t, c)
	// The folders really cannot be read.
	if _, err := os.ReadDir(c.dir); err == nil {
		t.Fatal("the fake folder can be listed")
	}
	r := read(PersonDB)
	if r.State != StateOK || r.Place != PlaceContainer || len(r.Rows) != 8 || r.Step != "" || r.Errno != "" {
		t.Fatalf("%+v", r)
	}
	if r.Container != testUUID || r.Path != c.file {
		t.Errorf("container %q path %q", r.Container, r.Path)
	}
}

func TestLegacyFoldersThatRefuseReadingAreWalked(t *testing.T) {
	skipIfRoot(t)
	f := newFixture(t)
	f.build(t, PersonDB, v37(37)+rowsV37)
	f.build(t, SystemDB, v37(37)+rowsV37)
	for _, w := range []Which{PersonDB, SystemDB} {
		dir := f.folder(w)
		for _, d := range []string{dir, filepath.Dir(dir), filepath.Dir(filepath.Dir(dir))} {
			if err := os.Chmod(d, 0o100); err != nil {
				t.Fatal(err)
			}
			d := d
			t.Cleanup(func() { os.Chmod(d, 0o700) })
		}
		if r := read(w); r.State != StateOK || len(r.Rows) != 8 {
			t.Errorf("%s: %+v", w, r)
		}
	}
}

func TestAFileInAFolderThatRefusesReadingIsNotListed(t *testing.T) {
	skipIfRoot(t)
	c := newContainer(t)
	searchOnly(t, c)
	// A log that is there is looked at by name: the folder is never listed.
	t.Cleanup(func() { os.Chmod(c.dir, 0o700) })
	os.Chmod(c.dir, 0o700)
	if err := os.WriteFile(filepath.Join(c.dir, "TCC.db-wal"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(c.dir, 0o100)
	if r := read(PersonDB); r.State != StateOK || !r.MayBeBehind {
		t.Fatalf("%+v", r)
	}
}

func TestLinkAnywhereOnTheWalkIsRefused(t *testing.T) {
	for _, step := range []string{testUUID, "Data", "Library", "Application Support", "com.apple.TCC"} {
		c := newContainer(t)
		// Replace the folder by a link to a real folder that holds the rest.
		parent := c.root
		for _, p := range []string{testUUID, "Data", "Library", "Application Support", "com.apple.TCC"} {
			if p == step {
				break
			}
			parent = filepath.Join(parent, p)
		}
		target := filepath.Join(parent, step)
		moved := target + ".real"
		if err := os.Rename(target, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, target); err != nil {
			t.Fatal(err)
		}
		r := read(PersonDB)
		wantUnknown(t, r, ReasonLink)
		if r.Step != step || r.Errno != "" && r.Errno != "link" {
			t.Errorf("%s: step %q errno %q", step, r.Step, r.Errno)
		}
	}
}

func TestWrongOwnerOnTheWalkIsRefusedAndNamed(t *testing.T) {
	c := newContainer(t)
	t.Cleanup(SetExpectedOwnerForTest(PersonDB, myUID()+1))
	_ = c
	r := read(PersonDB)
	wantUnknown(t, r, ReasonWrongOwner)
	if r.Step != testUUID {
		t.Errorf("step %q", r.Step)
	}
}

func TestRefusalNamesTheFolderAndTheError(t *testing.T) {
	skipIfRoot(t)
	c := newContainer(t)
	t.Cleanup(SetFullDiskAccessForTest(true))
	// No search on the Library folder: the walk stops when it opens that folder.
	lib := filepath.Join(c.root, testUUID, "Data", "Library")
	if err := os.Chmod(lib, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(lib, 0o700) })
	r := read(PersonDB)
	wantUnknown(t, r, ReasonMacOSRefuses)
	if r.Step != "Library" || r.Errno != "EACCES" || r.Container != testUUID {
		t.Errorf("step %q errno %q container %q", r.Step, r.Errno, r.Container)
	}
	// Without Full Disk Access the reason is the one that names the grant.
	t.Cleanup(SetFullDiskAccessForTest(false))
	wantUnknown(t, read(PersonDB), ReasonNoAccess)
}

func TestFileRefusalIsNamed(t *testing.T) {
	skipIfRoot(t)
	c := newContainer(t)
	if err := os.Chmod(c.file, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(c.file, 0o644) })
	r := read(PersonDB)
	wantUnknown(t, r, ReasonNoAccess)
	if r.Step != "TCC.db" || r.Errno != "EACCES" {
		t.Errorf("step %q errno %q", r.Step, r.Errno)
	}
}

func TestReasonChoice(t *testing.T) {
	c := newContainer(t)
	_ = c
	// A refusal with Full Disk Access is macos-refuses; every other reason is
	// left as it is, with or without the grant.
	for _, fda := range []bool{true, false} {
		t.Cleanup(SetFullDiskAccessForTest(fda))
		t.Cleanup(SetExpectedOwnerForTest(PersonDB, myUID()+1))
		wantUnknown(t, read(PersonDB), ReasonWrongOwner)
	}
}
