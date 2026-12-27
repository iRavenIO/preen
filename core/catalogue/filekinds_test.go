package catalogue

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// fileDesc describes the files module the way the built-in catalogue does:
// groups and no entries.
const fileDesc = `modules:
  - id: files
    title: Files
    summary: Test module.
    ready: false
groups:
  - id: large-old
    title: Large and old
    module: files
  - id: downloads
    title: Downloads
    module: files
  - id: duplicates
    title: Duplicates
    module: files
  - id: folder-sizes
    title: Folder sizes
    module: files
`

const goodFileKinds = `kinds:
  video: [.mp4, .mov]
  archive: [.gz, .tar.gz]
  app: [.app]
packages: [.app, .bundle]
app_libraries: [.lrcat, .photoslibrary]
virtual_machines: [.utm, .vmdk]
`

func loadFiles(desc, kinds, entries string) (*Catalogue, error) {
	m := fstest.MapFS{descFile: &fstest.MapFile{Data: []byte(desc)}}
	if kinds != "" {
		m[fileKindsFile] = &fstest.MapFile{Data: []byte(kinds)}
	}
	if entries != "" {
		m["e.yaml"] = &fstest.MapFile{Data: []byte(entries)}
	}
	return Load(m, allowAll())
}

func filesEntry(risk, remove string) string {
	return "- id: files.one\n  module: files\n  group: large-old\n  title: T\n  paths: [\"~/a/b\"]\n  risk: " + risk + "\n  remove: " + remove + "\n"
}

func TestFileKindsLoadAndMatch(t *testing.T) {
	c, err := loadFiles(fileDesc, goodFileKinds, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"movie.mp4":                    KindVideo,
		"MOVIE.MOV":                    KindVideo,
		"/a/b/Movie.Mp4":               KindVideo,
		"x.tar.gz":                     KindArchive, // the longest ending
		"x.gz":                         KindArchive,
		"Some.app":                     KindApp,
		"thing.bundle":                 KindPackage,
		"Mine.lrcat":                   KindLibrary,
		"Photos Library.PhotosLibrary": KindLibrary,
		"Machine.utm":                  KindVM,
		"disk.vmdk":                    KindVM,
		"notes":                        KindOther,
		"notes.xyz":                    KindOther,
		".mp4":                         KindOther, // a name that is only an ending
		"mp4":                          KindOther,
		"a.mp4/b":                      KindOther, // only the last part counts
		"":                             KindOther,
	} {
		if got := c.FileKind(name); got != want {
			t.Errorf("FileKind(%q) = %q, want %q", name, got, want)
		}
	}
	if !c.IsPackageName("x.BUNDLE") || !c.IsPackageName("Some.app") || c.IsPackageName("x.mp4") || c.IsPackageName(".app") {
		t.Error("IsPackageName")
	}
	if !c.IsAppLibraryName("a.lrcat") || c.IsAppLibraryName("a.utm") {
		t.Error("IsAppLibraryName")
	}
	if !c.IsVMName("a.UTM") || c.IsVMName("a.lrcat") {
		t.Error("IsVMName")
	}
	if got := c.FileKindEndings(KindArchive); !reflect.DeepEqual(got, []string{".gz", ".tar.gz"}) {
		t.Errorf("FileKindEndings = %v", got)
	}
}

func TestNoFileKindsTableMeansEmptyData(t *testing.T) {
	c, err := Load(one(map[string]string{"a.yaml": entry("x.del", "~/a/b")}), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	if c.FileKind("a.mp4") != KindOther || c.IsPackageName("a.app") || c.IsVMName("a.utm") || c.IsAppLibraryName("a.lrcat") {
		t.Error("a catalogue without the table has file kinds")
	}
}

func TestFilesGroupsNeedNoEntriesOnlyWithATable(t *testing.T) {
	if _, err := loadFiles(fileDesc, goodFileKinds, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := loadFiles(fileDesc, "", ""); !errors.Is(err, ErrDescribe) {
		t.Errorf("no table: got %v, want ErrDescribe", err)
	}
	// The exception is for the files module alone.
	other := strings.ReplaceAll(fileDesc, "module: files", "module: other")
	other = strings.Replace(other, "- id: files\n    title: Files", "- id: other\n    title: Other", 1)
	if _, err := loadFiles(other, goodFileKinds, ""); !errors.Is(err, ErrDescribe) {
		t.Errorf("other module: got %v, want ErrDescribe", err)
	}
}

func TestFilesModuleIsNotReady(t *testing.T) {
	c, err := loadFiles(fileDesc, goodFileKinds, "")
	if err != nil {
		t.Fatal(err)
	}
	if c.ModuleReady("files") {
		t.Error("files is ready")
	}
	for _, m := range c.Modules() {
		if m.ID == "files" {
			t.Error("files is offered")
		}
	}
	var groups []string
	for _, m := range c.AllModules() {
		if m.ID == "files" {
			for _, g := range m.Groups {
				groups = append(groups, g.ID)
			}
		}
	}
	if !reflect.DeepEqual(groups, []string{"large-old", "downloads", "duplicates", "folder-sizes"}) {
		t.Errorf("groups %v", groups)
	}
}

func TestFilesEntriesMustTrashAndNotBeSafe(t *testing.T) {
	for _, tc := range []struct {
		name, risk, remove string
		ok                 bool
	}{
		{"review trash", "review", "trash", true},
		{"never-auto trash", "never-auto", "trash", true},
		{"safe trash", "safe", "trash", false},
		{"safe delete", "safe", "delete", false},
		{"review delete", "review", "delete", false},
		{"never-auto delete", "never-auto", "delete", false},
	} {
		c, err := loadFiles(fileDesc, goodFileKinds, filesEntry(tc.risk, tc.remove))
		switch {
		case tc.ok && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case !tc.ok && (c != nil || !errors.Is(err, ErrRemovePolicy)):
			t.Errorf("%s: got %v, %v; want ErrRemovePolicy and no catalogue", tc.name, c, err)
		}
	}
	// A files entry that removes by a command is refused too.
	cmd := "- id: files.cmd\n  module: files\n  group: large-old\n  title: T\n  paths: [\"~/a/b\"]\n  risk: review\n  remove: command\n"
	if c, err := loadFiles(fileDesc, goodFileKinds, cmd); c != nil || err == nil {
		t.Errorf("command: got %v, %v", c, err)
	}
	// The check is for this module: another module may still have a safe entry.
	if _, err := Load(one(map[string]string{"a.yaml": entry("x.del", "~/a/b")}), allowAll()); err != nil {
		t.Errorf("other module: %v", err)
	}
}

func TestBadFileKindsFiles(t *testing.T) {
	for _, f := range badFixtures(t, "bad-file-kinds", 22) {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			want := ErrFileKinds
			if name == "unknown-key" {
				want = ErrDecode
			}
			c, err := loadFiles(fileDesc, readFile(t, "bad-file-kinds/"+name+".yaml"), "")
			if c != nil || !errors.Is(err, want) {
				t.Fatalf("got %v, %v; want %v and no catalogue", c, err, want)
			}
		})
	}
}

func TestFileKindsFileIsNotAnEntryFile(t *testing.T) {
	m := fstest.MapFS{
		descFile:      &fstest.MapFile{Data: []byte(fileDesc)},
		fileKindsFile: &fstest.MapFile{Data: []byte(goodFileKinds)},
	}
	names, err := yamlNames(m)
	if err != nil || len(names) != 0 {
		t.Fatalf("yamlNames = %v, %v", names, err)
	}
}

// The built-in table: the module is described and offered, and the lists hold
// the expected kinds.
func TestBuiltinFiles(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	if !c.ModuleReady("files") {
		t.Error("files is not ready")
	}
	var offered bool
	for _, m := range c.Modules() {
		if m.ID == "files" {
			offered = true
		}
	}
	if !offered {
		t.Error("files is not offered")
	}
	var found bool
	for _, m := range c.AllModules() {
		if m.ID != "files" {
			continue
		}
		found = true
		var got []string
		for _, g := range m.Groups {
			got = append(got, g.ID)
		}
		if !reflect.DeepEqual(got, []string{"large-old", "downloads", "duplicates", "similar-photos", "folder-sizes"}) {
			t.Errorf("groups %v", got)
		}
		if m.Title == "" || m.Summary == "" {
			t.Error("files has no title or summary")
		}
	}
	if !found {
		t.Fatal("files is not described")
	}
	if n := len(c.Module("files")); n != 0 {
		t.Errorf("%d entries in files", n)
	}
	for name, want := range map[string]string{
		"a.mp4": KindVideo, "a.mp3": KindAudio, "a.heic": KindImage, "a.zip": KindArchive,
		"a.tar.gz": KindArchive, "a.dmg": KindDiskImage, "a.pkg": KindInstaller, "a.pdf": KindDocument,
		"X.app": KindApp, "a.photoslibrary": KindLibrary, "a.musiclibrary": KindLibrary,
		"a.tvlibrary": KindLibrary, "a.imovielibrary": KindLibrary, "a.fcpbundle": KindLibrary,
		"a.logicx": KindLibrary, "a.band": KindLibrary, "a.lrcat": KindLibrary,
		"a.utm": KindVM, "a.pvm": KindVM, "a.macvm": KindVM, "a.vmwarevm": KindVM,
		"a.vbox": KindVM, "a.qcow2": KindVM, "a.vmdk": KindVM, "a.vdi": KindVM,
		"a.framework": KindPackage, "a.xcodeproj": KindPackage, "a.txtx": KindOther,
	} {
		if got := c.FileKind(name); got != want {
			t.Errorf("FileKind(%q) = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"a.utm", "a.pvm", "a.macvm", "a.vmwarevm", "a.vbox", "a.qcow2", "a.vmdk", "a.vdi"} {
		if !c.IsVMName(name) {
			t.Errorf("%s is not a virtual machine", name)
		}
	}
	for _, name := range []string{"a.photoslibrary", "a.musiclibrary", "a.tvlibrary", "a.imovielibrary", "a.fcpbundle", "a.logicx", "a.band", "a.lrcat"} {
		if !c.IsAppLibraryName(name) {
			t.Errorf("%s is not an app library", name)
		}
	}
	if !c.IsPackageName("X.app") || c.IsPackageName("a.mp4") {
		t.Error("package endings")
	}
}
