//go:build preentest

package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/procs"
)

// An old library of Photos is listed with its size and words, and is no part of
// any figure. Only a real folder directly in Pictures is one.
func TestOldPhotoLibrariesAreListedAndNeverOffered(t *testing.T) {
	home := fakeHome(t)
	t.Cleanup(SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState { return make([]procs.OpenState, len(ts)) }))
	pics := filepath.Join(home, "Pictures")
	iphoto := filepath.Join(pics, "iPhoto Library.migratedphotolibrary")
	aperture := filepath.Join(pics, "Old.MigratedAPLibrary")
	fileOf(t, filepath.Join(iphoto, "Masters/a.jpg"), 5000)
	fileOf(t, filepath.Join(iphoto, "resources/caches/c"), 10)
	fileOf(t, filepath.Join(aperture, "Masters/b.jpg"), 5000)
	// Not shown: a file, a link, one that is deeper, a name without the dot.
	fileOf(t, filepath.Join(pics, "file.migratedphotolibrary"), 10)
	fileOf(t, filepath.Join(pics, "Deeper/x.migratedphotolibrary/m"), 10)
	fileOf(t, filepath.Join(pics, "migratedphotolibrary/m"), 10)
	elsewhere := t.TempDir()
	fileOf(t, filepath.Join(elsewhere, "m"), 10)
	if err := os.Symlink(elsewhere, filepath.Join(pics, "link.migratedaplibrary")); err != nil {
		t.Fatal(err)
	}

	s := scanCleanup(t, nil)
	items := sourceItems(t, s, "cleanup.photos-caches")
	if len(items) != 2 {
		t.Fatalf("items: %v", items)
	}
	for path, words := range map[string]string{
		iphoto:   "Left from iPhoto. Check that Photos has everything, then remove it in the Finder.",
		aperture: "Left from Aperture. Check that Photos has everything, then remove it in the Finder.",
	} {
		it := items[path]
		if it.Blocked != BlockedOldLibrary || it.BlockedBy != words || it.Note != NoteOldLibraryShared {
			t.Errorf("%s: %q %q %q", path, it.Blocked, it.BlockedBy, it.Note)
		}
		if it.Preselected || it.Partial || it.SizeOnDisk < 5000 || it.Label != filepath.Base(path) || it.Group != "photos-caches" {
			t.Errorf("%s: %+v", path, it)
		}
	}
	for _, g := range s.Groups() {
		if g.ID == "photos-caches" && (g.State != GroupOK || g.Items != 2 || g.Size != 0 || g.Selected != 0 || g.SelectedSize != 0) {
			t.Errorf("group: %+v", g)
		}
	}
	// The bytes of a step rise by what counts, so not by the libraries.
	stepped, err := (&Scanner{Catalogue: builtin(t)}).ScanSteps(context.Background(), []Step{{Module: "cleanup"}}, nil, StepHooks{})
	if err != nil {
		t.Fatal(err)
	}
	var counted int64
	for _, it := range stepped.Items() {
		counted += it.CountedSize()
	}
	if got := stepped.Steps()[0].Bytes; got != counted || got >= 5000 {
		t.Errorf("step bytes %d, the items that count have %d", got, counted)
	}
	for _, p := range []string{iphoto, filepath.Join(iphoto, "Masters/a.jpg"), filepath.Join(aperture, "Masters")} {
		if v := SourceVerdict("photos-caches", p); v.Allowed {
			t.Errorf("%s allowed", p)
		}
		if c, err := paths.NewChecker(); err != nil || c.Check(p).Allowed {
			t.Errorf("%s not protected (%v)", p, err)
		}
	}
}

// A part that cannot be read makes the size a lower bound; a Pictures folder
// that cannot be read is a note, as for the caches of a library.
func TestOldPhotoLibraryCutWalkAndNoAccess(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	home := fakeHome(t)
	lib := filepath.Join(home, "Pictures/x.migratedphotolibrary")
	fileOf(t, filepath.Join(lib, "shut/a"), 10)
	fileOf(t, filepath.Join(lib, "open"), 10)
	shut := filepath.Join(lib, "shut")
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	it := sourceItems(t, scanCleanup(t, nil), "cleanup.photos-caches")[lib]
	if !it.Partial || it.Blocked != BlockedOldLibrary {
		t.Fatalf("cut walk: %+v", it)
	}

	pics := filepath.Join(home, "Pictures")
	if err := os.Chmod(pics, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pics, 0o755) })
	s := scanCleanup(t, nil)
	if n := len(sourceItems(t, s, "cleanup.photos-caches")); n != 0 {
		t.Fatalf("items without access: %d", n)
	}
	found := false
	for _, n := range s.Notes() {
		found = found || n.RuleID == "cleanup.photos-caches" && (n.Reason == ReasonUnreadable || n.Reason == ReasonNoAccess)
	}
	if !found {
		t.Errorf("no note: %+v", s.Notes())
	}
}
