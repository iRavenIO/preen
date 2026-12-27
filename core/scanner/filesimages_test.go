//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// pic writes a file of the given size, dated before the recent window.
func pic(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	old(t, path)
}

func scanPics(t *testing.T) *Session {
	t.Helper()
	return scanFilesWith(t, dupScanner(t), FilesOptions{MinSize: 1_000_000, Images: true})
}

// pics gives the pictures by path below the home.
func pics(home string, s *Session) map[string]Item {
	m := map[string]Item{}
	for _, it := range s.Items() {
		if IsSimilarPhoto(it) {
			r, _ := filepath.Rel(home, it.Path)
			m[r] = it
		}
	}
	return m
}

func TestImagesEveryEndingInBothCases(t *testing.T) {
	home := filesTest(t)
	want := []string{}
	for i, e := range strings.Fields("jpg jpeg heic heif png tif tiff webp gif bmp dng cr2 cr3 nef arw raf orf rw2") {
		for _, n := range []string{"Pictures/l" + string(rune('a'+i)) + "." + e, "Pictures/u" + string(rune('a'+i)) + "." + strings.ToUpper(e)} {
			pic(t, filepath.Join(home, n), minImageSize)
			want = append(want, n)
		}
	}
	pic(t, filepath.Join(home, "Pictures", "no.pdf"), minImageSize)
	pic(t, filepath.Join(home, "Pictures", "film.mov"), minImageSize)
	got := fileKeys(pics(home, scanPics(t)))
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestImagesItemFieldsAndLeastSize(t *testing.T) {
	home := filesTest(t)
	pic(t, filepath.Join(home, "Pictures", "a.jpg"), 50_000)
	pic(t, filepath.Join(home, "Pictures", "b.jpg"), 49_999)
	s := scanPics(t)
	m := pics(home, s)
	if len(m) != 1 {
		t.Fatalf("items %v", fileKeys(m))
	}
	// The plan gives such a scan longer to choose.
	if !s.ListedPictures() {
		t.Error("the session does not say it listed pictures")
	}
	it := m["Pictures/a.jpg"]
	if it.Group != GroupSimilarPhotos || it.RuleID != RuleSimilarPhotos || it.Kind != "image" || it.Risk != "never-auto" ||
		it.Remove != "trash" || it.Preselected || it.NominalSize != 50_000 || it.Modified.IsZero() {
		t.Errorf("item %+v", it)
	}
	var st unix.Stat_t
	if err := unix.Stat(it.Path, &st); err != nil {
		t.Fatal(err)
	}
	want := FileID{Device: uint64(uint32(st.Dev)), Inode: st.Ino, Size: st.Size, CtimeNs: st.Ctim.Nano()}
	if it.FileID == nil || *it.FileID != want {
		t.Errorf("file id %+v, want %+v", it.FileID, want)
	}
	found := false
	for _, g := range s.Groups() {
		found = found || g.ID == GroupSimilarPhotos
	}
	if !found {
		t.Error("the group is not listed")
	}
	// Without the option there is no picture and no group.
	plain := scanFilesWith(t, dupScanner(t), FilesOptions{MinSize: 1_000_000})
	for _, g := range plain.Groups() {
		if g.ID == GroupSimilarPhotos {
			t.Error("group listed without the option")
		}
	}
	if len(pics(home, plain)) != 0 {
		t.Error("pictures listed without the option")
	}
}

func TestImagesPlacesAndFilesLeftOut(t *testing.T) {
	home := filesTest(t)
	in := func(p string) string { return filepath.Join(home, p) }
	for _, p := range []string{
		"Pictures/keep.jpg", "Pictures/.hidden.jpg", ".dir/a.jpg", "Pictures/flag.jpg",
		"Pictures/Thing.app/Contents/a.jpg", "Pictures/Photos Library.photoslibrary/originals/a.jpg",
		"code/node_modules/x/a.jpg", "Pictures/cloud.jpg", "Pictures/mounted/a.jpg", "Pictures/otherdev.jpg",
		"Pictures/synced/s.jpg",
	} {
		pic(t, in(p), minImageSize)
	}
	if err := os.Symlink(in("Pictures/keep.jpg"), in("Pictures/link.jpg")); err != nil {
		t.Fatal(err)
	}
	override(t, map[string]func(*fsx.Detail){
		"flag.jpg":     func(d *fsx.Detail) { d.Flags |= unix.UF_HIDDEN; d.HaveFlags = true },
		"cloud.jpg":    dataless,
		"mounted":      func(d *fsx.Detail) { d.Dev += 7 },
		"otherdev.jpg": func(d *fsx.Detail) { d.Dev += 7 },
		"synced":       syncRoot,
	})
	s := scanPics(t)
	m := pics(home, s)
	if got, want := fileKeys(m), []string{"Pictures/keep.jpg", "Pictures/synced/s.jpg"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if m["Pictures/synced/s.jpg"].Synced == "" {
		t.Error("the picture of a sync root is not marked")
	}
	if _, ok := noteOf(s, ReasonPhotosLibrary); !ok {
		t.Error("no note says that the Photos library was not entered")
	}
	cloud := false
	for _, n := range reasonNotes(s, ReasonCloudFiles) {
		cloud = cloud || n.RuleID == RuleSimilarPhotos && strings.HasPrefix(n.Detail, "1 picture is")
	}
	if !cloud {
		t.Errorf("cloud note: %v", reasonNotes(s, ReasonCloudFiles))
	}
}

func TestImagesHardLinksAndLimit(t *testing.T) {
	home := filesTest(t)
	in := func(p string) string { return filepath.Join(home, "Pictures", p) }
	pic(t, in("big.jpg"), 90_000)
	pic(t, in("mid.jpg"), 70_000)
	pic(t, in("low.jpg"), 50_000)
	if err := os.Link(in("big.jpg"), in("other-name.jpg")); err != nil {
		t.Fatal(err)
	}
	prev := maxImages
	maxImages = 2
	t.Cleanup(func() { maxImages = prev })
	s := scanPics(t)
	m := pics(home, s)
	if len(m) != 2 {
		t.Fatalf("items %v", fileKeys(m))
	}
	if _, ok := m["Pictures/mid.jpg"]; !ok {
		t.Errorf("not the largest: %v", fileKeys(m))
	}
	if n, ok := noteOf(s, ReasonDupHardLinks); !ok || n.RuleID != RuleSimilarPhotos {
		t.Errorf("hard link note %+v", n)
	}
	if n, ok := noteOf(s, ReasonWalkCap); !ok || !strings.HasPrefix(n.Detail, "1 picture was left out") {
		t.Errorf("limit note %+v", n)
	}
}

func TestImagesShotsAndLive(t *testing.T) {
	home := filesTest(t)
	in := func(p string) string { return filepath.Join(home, p) }
	for _, p := range []string{
		"a/IMG_1.DNG", "a/img_1.jpg", "a/IMG_1.heic", "a/IMG_1.png",
		"a/IMG_2.cr2", "b/IMG_2.jpg", "a/IMG_3.jpg", "a/IMG_3.heic", "a/IMG_4.jpg",
	} {
		pic(t, in(p), minImageSize)
	}
	pic(t, in("a/IMG_4.MOV"), 10)
	pic(t, in("b/IMG_1.mov"), 10)
	m := pics(home, scanPics(t))
	id := m["a/IMG_1.DNG"].Shot
	if id == "" || m["a/img_1.jpg"].Shot != id || m["a/IMG_1.heic"].Shot != id {
		t.Errorf("shot of three: %q %q %q", id, m["a/img_1.jpg"].Shot, m["a/IMG_1.heic"].Shot)
	}
	for _, p := range []string{"a/IMG_1.png", "a/IMG_2.cr2", "b/IMG_2.jpg", "a/IMG_3.jpg", "a/IMG_3.heic"} {
		if m[p].Shot != "" {
			t.Errorf("%s has a shot", p)
		}
	}
	for p, it := range m {
		if it.Live != (p == "a/IMG_4.jpg") {
			t.Errorf("%s: live %v", p, it.Live)
		}
	}
	if _, ok := m["a/IMG_4.MOV"]; ok {
		t.Error("the film is an item")
	}
	again := pics(home, scanPics(t))
	if again["a/IMG_1.DNG"].Shot == id {
		t.Error("the shot id is the same in a second scan")
	}
}

// A picture that another list shows stays one item.
func TestImagesMergeWithOtherLists(t *testing.T) {
	home := filesTest(t)
	pic(t, filepath.Join(home, "Downloads", "d.jpg"), 60_000)
	pic(t, filepath.Join(home, "Pictures", "l.jpg"), 1_100_000)
	s := scanPics(t)
	if len(s.Items()) != 2 {
		t.Fatalf("%d items", len(s.Items()))
	}
	m := pics(home, s)
	d, l := m["Downloads/d.jpg"], m["Pictures/l.jpg"]
	if d.Group != GroupDownloads || !reflect.DeepEqual(d.AlsoIn, []string{GroupSimilarPhotos}) || d.Risk != "never-auto" {
		t.Errorf("downloads item %q %v %q", d.Group, d.AlsoIn, d.Risk)
	}
	if l.Group != GroupSimilarPhotos || !reflect.DeepEqual(l.AlsoIn, []string{GroupLargeOld}) {
		t.Errorf("large item %q %v", l.Group, l.AlsoIn)
	}
}

func TestImagesRefusedWithDuplicates(t *testing.T) {
	filesTest(t)
	_, err := dupScanner(t).ScanWith(context.Background(), []string{"files"},
		ScanOptions{Files: FilesOptions{Images: true, Duplicates: true}}, nil, nil)
	if !errors.Is(err, ErrFilesOption) {
		t.Errorf("err = %v", err)
	}
}
