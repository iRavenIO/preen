package catalogue

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
)

// fileKindsFile is the table of the files module: name endings to kinds, the
// endings of packages, of app libraries and of virtual machines. Like
// tools.yaml it sits next to the entry files, is not an entries file, and may
// be absent.
const fileKindsFile = "file-kinds.yaml"

// filesModule is the module whose items come from the file scanner and not
// from entries. When the catalogue has a file-kinds table, its groups need no
// entry. Every entry it does have must remove by trash and may not be safe.
const filesModule = "files"

// ErrFileKinds is the error of a file-kinds table that breaks a check.
var ErrFileKinds = errors.New("invalid file-kinds table")

// Kinds a row of the files module can show.
const (
	KindVideo     = "video"
	KindAudio     = "audio"
	KindImage     = "image"
	KindArchive   = "archive"
	KindDiskImage = "disk-image"
	KindInstaller = "installer"
	KindDocument  = "document"
	KindApp       = "app"
	KindLibrary   = "library"
	KindVM        = "vm"
	KindPackage   = "package"
	KindOther     = "other"
)

// tableKinds are the kinds that the kinds table may name. The kinds library,
// vm and package come from the three lists, and other is what is left.
var tableKinds = map[string]bool{
	KindVideo: true, KindAudio: true, KindImage: true, KindArchive: true,
	KindDiskImage: true, KindInstaller: true, KindDocument: true, KindApp: true,
}

// An ending is a dot and then lower case letters and digits, with more dots
// inside for endings such as .tar.gz.
var endingRE = regexp.MustCompile(`^(\.[a-z0-9]+)+$`)

type fileKindData struct {
	byEnding  map[string]string // ending -> kind of the kinds table
	packages  map[string]bool
	libraries map[string]bool
	vms       map[string]bool
	longest   int // length of the longest ending of any list
}

type rawFileKinds struct {
	Kinds           map[string][]string `yaml:"kinds"`
	Packages        []string            `yaml:"packages"`
	AppLibraries    []string            `yaml:"app_libraries"`
	VirtualMachines []string            `yaml:"virtual_machines"`
}

func loadFileKinds(fsys fs.FS) (fileKindData, error) {
	var d fileKindData
	var raw rawFileKinds
	if ok, err := decodeStrict(fsys, fileKindsFile, &raw); err != nil || !ok {
		return d, err
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: %s", ErrFileKinds, fileKindsFile, fmt.Sprintf(format, args...))
	}
	var err error
	d.byEnding = map[string]string{}
	kinds := make([]string, 0, len(raw.Kinds))
	for k := range raw.Kinds {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	if len(kinds) == 0 {
		return d, bad("kinds is empty")
	}
	for _, kind := range kinds {
		if !tableKinds[kind] {
			return d, bad("kind %q is not one the table may name", kind)
		}
		if len(raw.Kinds[kind]) == 0 {
			return d, bad("kind %q has no endings", kind)
		}
		for _, end := range raw.Kinds[kind] {
			if err := checkEnding(end); err != nil {
				return d, bad("kind %q: %v", kind, err)
			}
			if prev, dup := d.byEnding[end]; dup {
				return d, bad("ending %q is listed for %s and for %s", end, prev, kind)
			}
			d.byEnding[end] = kind
			d.noteLen(end)
		}
	}
	if d.packages, err = endingSet(raw.Packages, "packages", bad, &d); err != nil {
		return d, err
	}
	if d.libraries, err = endingSet(raw.AppLibraries, "app_libraries", bad, &d); err != nil {
		return d, err
	}
	if d.vms, err = endingSet(raw.VirtualMachines, "virtual_machines", bad, &d); err != nil {
		return d, err
	}
	// A name has one kind. The never-auto lists may not collide with each
	// other or with the kinds table.
	for end := range d.vms {
		if d.libraries[end] {
			return d, bad("ending %q is both an app library and a virtual machine", end)
		}
		if k, ok := d.byEnding[end]; ok {
			return d, bad("ending %q is a virtual machine and also kind %s", end, k)
		}
	}
	for end := range d.libraries {
		if k, ok := d.byEnding[end]; ok {
			return d, bad("ending %q is an app library and also kind %s", end, k)
		}
	}
	return d, nil
}

func (d *fileKindData) noteLen(end string) {
	if len(end) > d.longest {
		d.longest = len(end)
	}
}

func checkEnding(end string) error {
	if !endingRE.MatchString(end) {
		return fmt.Errorf("ending %q must be a dot and lower case letters or digits, such as .tar.gz", end)
	}
	return nil
}

// endingSet checks one list of endings: not empty, well formed, no repeats.
func endingSet(list []string, name string, bad func(string, ...any) error, d *fileKindData) (map[string]bool, error) {
	if len(list) == 0 {
		return nil, bad("%s is empty", name)
	}
	set := map[string]bool{}
	for _, end := range list {
		if err := checkEnding(end); err != nil {
			return nil, bad("%s: %v", name, err)
		}
		if set[end] {
			return nil, bad("%s: ending %q is listed twice", name, end)
		}
		set[end] = true
		d.noteLen(end)
	}
	return set, nil
}

// hasEnding reports whether the lower-cased name ends with one of the set. A
// name that is only an ending, such as ".app", has no ending.
func hasEnding(name string, set map[string]bool) bool {
	for i := 1; i < len(name); i++ {
		if name[i] == '.' && set[name[i:]] {
			return true
		}
	}
	return false
}

// FileKind returns the kind of a file or folder from the ending of its name,
// never from its content: vm, library, a kind of the table, package, or
// other. Case is ignored. Only the last part of a path counts.
func (c *Catalogue) FileKind(name string) string {
	name = strings.ToLower(lastPart(name))
	d := c.fileKinds
	switch {
	case hasEnding(name, d.vms):
		return KindVM
	case hasEnding(name, d.libraries):
		return KindLibrary
	}
	// The longest ending of the table wins, so .tar.gz is not .gz.
	for i := 1; i < len(name); i++ {
		if name[i] != '.' {
			continue
		}
		if k, ok := d.byEnding[name[i:]]; ok {
			return k
		}
	}
	if hasEnding(name, d.packages) {
		return KindPackage
	}
	return KindOther
}

// IsPackageName reports whether the name has a package ending, so Finder
// shows a folder of that name as one file. Case is ignored.
func (c *Catalogue) IsPackageName(name string) bool {
	return hasEnding(strings.ToLower(lastPart(name)), c.fileKinds.packages)
}

// IsAppLibraryName reports whether the name has an app library ending. Such
// an item is never-auto.
func (c *Catalogue) IsAppLibraryName(name string) bool {
	return hasEnding(strings.ToLower(lastPart(name)), c.fileKinds.libraries)
}

// IsVMName reports whether the name has a virtual machine ending. Such an
// item is never-auto.
func (c *Catalogue) IsVMName(name string) bool {
	return hasEnding(strings.ToLower(lastPart(name)), c.fileKinds.vms)
}

// FileKindEndings returns the endings of the kinds table for one kind, sorted.
func (c *Catalogue) FileKindEndings(kind string) []string {
	var out []string
	for end, k := range c.fileKinds.byEnding {
		if k == kind {
			out = append(out, end)
		}
	}
	sort.Strings(out)
	return out
}

func lastPart(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}
