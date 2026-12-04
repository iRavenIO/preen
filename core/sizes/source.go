package sizes

import (
	"path/filepath"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/pkgdir"
)

// NewSource is the real file system, rooted at an absolute, already resolved
// path. A symbolic link in the path is refused when the root is opened. names
// tells packages by their name (the catalogue).
func NewSource(resolvedAbs string, names pkgdir.Names) Source {
	if names == nil {
		names = noNames{}
	}
	return dirSource{path: resolvedAbs, names: names}
}

// noNames knows no ending: only the package bit and the system decide.
type noNames struct{}

func (noNames) IsPackageName(string) bool    { return false }
func (noNames) IsAppLibraryName(string) bool { return false }
func (noNames) IsVMName(string) bool         { return false }

type dirSource struct {
	path  string
	names pkgdir.Names
}

func (s dirSource) Name() string { return filepath.Base(s.path) }

func (s dirSource) Root() (Folder, error) {
	d, err := fsx.OpenRoot(s.path)
	if err != nil {
		return nil, err
	}
	return &dirFolder{d: d, path: s.path, names: s.names}, nil
}

// dirFolder is one open folder. path is used only to ask whether a sub-folder
// is a package; nothing is opened by it.
type dirFolder struct {
	d     *fsx.Dir
	path  string
	names pkgdir.Names
}

func (f *dirFolder) Identity() (uint64, uint64, error) {
	id, err := f.d.Identity()
	if err != nil {
		return 0, 0, err
	}
	return id.Dev, id.Ino, nil
}

// List lists by handle. The bulk call is not trusted for links, and a file
// whose sizes it did not return is asked again, as fsx.Measure does.
func (f *dirFolder) List() ([]fsx.Detail, error) {
	list, err := f.d.ListDetail()
	if err != nil {
		return nil, err
	}
	for i := range list {
		d := &list[i]
		if d.Unreadable || (d.Type != unix.S_IFLNK && (d.Type != unix.S_IFREG || d.HaveFile)) {
			continue
		}
		id, st, err := f.d.Lstat(d.Name)
		if err != nil || id.Type != d.Type || id.Dev != d.Dev || id.Ino != d.Ino {
			// Gone or replaced while we looked.
			*d = fsx.Detail{Name: d.Name, Unreadable: true}
			continue
		}
		d.Nlink = uint32(st.Nlink)
		d.Alloc = st.Blocks * 512
		d.Size = st.Size
		d.HaveFile = true
		d.Flags = st.Flags
		d.HaveFlags = true
	}
	return list, nil
}

func (f *dirFolder) IsPackage(name string) bool {
	return pkgdir.Is(f.names, name, filepath.Join(f.path, name))
}

func (f *dirFolder) OpenDir(name string) (Folder, error) {
	d, err := f.d.OpenDir(name)
	if err != nil {
		return nil, err
	}
	return &dirFolder{d: d, path: filepath.Join(f.path, name), names: f.names}, nil
}

func (f *dirFolder) Close() error { return f.d.Close() }
