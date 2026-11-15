package catalogue

import (
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

// The flag is for review entries that go to the Trash, and for nothing else.
// Mutation caught: the load check is dropped, or one of its three tests is.
func TestCanDeletePermanentlyRefusedCombinations(t *testing.T) {
	tools := readFile(t, "good-tools.yaml")
	files, err := filepath.Glob("testdata/bad-permanent/*.yaml")
	if err != nil || len(files) != 5 {
		t.Fatalf("%d files, want 5 (%v)", len(files), err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			// The trash group only exists in this module description for the
			// one file that names it.
			desc := devDesc
			if name == "review-delete-in-trash" {
				desc = strings.Replace(devDesc, "  - id: g\n", "  - id: trash\n    title: Trash\n    module: dev\n  - id: g\n", 1)
			}
			m := fstest.MapFS{
				"e.yaml":  &fstest.MapFile{Data: []byte(readFile(t, "bad-permanent/"+name+".yaml"))},
				descFile:  &fstest.MapFile{Data: []byte(desc)},
				toolsFile: &fstest.MapFile{Data: []byte(tools)},
			}
			c, err := Load(m, allowAll())
			if c != nil || !errors.Is(err, ErrRemovePolicy) {
				t.Fatalf("got %v, %v; want ErrRemovePolicy and no catalogue", c, err)
			}
			if !strings.Contains(err.Error(), "x.perm") || !strings.Contains(err.Error(), "can_delete_permanently") {
				t.Errorf("error %q does not name the entry and the field", err)
			}
		})
	}
}

func TestCanDeletePermanentlyRefusedInFilesAndApplications(t *testing.T) {
	flagged := func(e string) string { return e + "  can_delete_permanently: true\n" }
	// The same entry loads without the flag, so the flag is the only cause.
	plain := filesEntry("review", "trash")
	if _, err := loadFiles(fileDesc, goodFileKinds, plain); err != nil {
		t.Fatalf("files entry without the flag: %v", err)
	}
	c, err := loadFiles(fileDesc, goodFileKinds, flagged(plain))
	if c != nil || !errors.Is(err, ErrRemovePolicy) || !strings.Contains(err.Error(), "files module") {
		t.Errorf("files: got %v, %v", c, err)
	}

	appEntry := "- id: applications.one\n  module: applications\n  group: leftovers\n  title: T\n  paths: [\"~/a/b\"]\n  risk: review\n  remove: trash\n"
	load := func(entries string) (*Catalogue, error) {
		m := fstest.MapFS{
			descFile:         &fstest.MapFile{Data: []byte(appDesc)},
			appLocationsFile: &fstest.MapFile{Data: []byte(goodLocations)},
			"e.yaml":         &fstest.MapFile{Data: []byte(entries)},
		}
		return Load(m, refuseMail())
	}
	if _, err := load(appEntry); err != nil {
		t.Fatalf("applications entry without the flag: %v", err)
	}
	c, err = load(flagged(appEntry))
	if c != nil || !errors.Is(err, ErrRemovePolicy) || !strings.Contains(err.Error(), "applications module") {
		t.Errorf("applications: got %v, %v", c, err)
	}
}

// A false flag is the same as none, and a review trash entry may carry it.
func TestCanDeletePermanentlyAllowedAndOffByDefault(t *testing.T) {
	base := "- id: r.one\n  module: cleanup\n  group: g\n  title: T\n  paths: [\"~/a/b\"]\n  risk: review\n  remove: trash\n"
	c := mustLoad(t, base+"  can_delete_permanently: true\n")
	if e, _ := c.Entry("r.one"); !e.CanDeletePermanently {
		t.Error("flag not read")
	}
	for _, text := range []string{base, base + "  can_delete_permanently: false\n"} {
		c := mustLoad(t, text)
		if e, _ := c.Entry("r.one"); e.CanDeletePermanently {
			t.Error("flag set without being asked")
		}
	}
	// The flag survives the copy that Entry hands out.
	c = mustLoad(t, base+"  can_delete_permanently: true\n")
	if got := c.Module("cleanup"); len(got) != 1 || !got[0].CanDeletePermanently {
		t.Errorf("Module copy lost the flag: %+v", got)
	}
}

// Exactly seven built-in entries carry the flag. A new entry is Trash only
// until someone sets the flag on purpose, in this list too.
func TestBuiltinCanDeletePermanentlyIsExactlyTheSevenEntries(t *testing.T) {
	want := []string{
		"cleanup.installers",
		"developer.editors.playwright",
		"developer.packages.cocoapods",
		"developer.packages.maven",
		"developer.packages.pnpm",
		"developer.xcode.documentation-cache",
		"developer.xcode.module-cache",
	}
	var got []string
	for _, e := range builtin(t).Entries() {
		if e.CanDeletePermanently {
			got = append(got, e.ID)
			if e.Risk != RiskReview || e.Remove != RemoveTrash || e.Module == "files" || e.Module == "applications" {
				t.Errorf("%s carries the flag but is %s/%s in %s", e.ID, e.Risk, e.Remove, e.Module)
			}
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("flagged entries\n got %v\nwant %v", got, want)
	}
	// The kinds the design keeps for the Trash do not carry it.
	for _, id := range []string{"developer.xcode.archives", "cleanup.mail-downloads", "cleanup.trash"} {
		if e, ok := builtin(t).Entry(id); !ok || e.CanDeletePermanently {
			t.Errorf("%s: found %v, flag %v", id, ok, e.CanDeletePermanently)
		}
	}
}
