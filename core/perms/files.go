package perms

import (
	"io"
	"path/filepath"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
)

// readFile reads one regular file below an absolute path whose folders may
// hold the system's own links (/var is one). The folder is resolved once, then
// opened with no link allowed in any component; the file is looked at with no
// follow, must be a plain file of an allowed owner that no other user can
// write, is opened through the folder's handle, and is looked at again after
// the read. reason is empty on success.
func readFile(path, kind string) (data []byte, reason string) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ReasonOpenFailed
	}
	folder, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, mapOSError(err)
	}
	dir, err := fsx.OpenRoot(folder)
	if err != nil {
		return nil, mapOSError(err)
	}
	defer dir.Close()
	name := filepath.Base(path)
	id, st, err := dir.Lstat(name)
	if err != nil {
		return nil, mapOSError(err)
	}
	switch id.Type {
	case unix.S_IFREG:
	case unix.S_IFLNK:
		return nil, ReasonLink
	default:
		return nil, ReasonNotRegular
	}
	if !plistOwnerOK(kind, st.Uid) {
		return nil, ReasonWrongOwner
	}
	if st.Mode&0o022 != 0 {
		return nil, ReasonWritableByOther
	}
	if st.Size > maxPlistBytes {
		return nil, ReasonTooLarge
	}
	f, err := dir.OpenFile(name)
	if err != nil {
		return nil, mapOSError(err)
	}
	defer f.Close()
	var fst unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &fst); err != nil || !sameFile(st, fst) {
		return nil, ReasonChanged
	}
	data, err = io.ReadAll(io.LimitReader(f, maxPlistBytes+1))
	if err != nil {
		return nil, ReasonReadFailed
	}
	if len(data) > maxPlistBytes {
		return nil, ReasonTooLarge
	}
	if _, st2, err := dir.Lstat(name); err != nil || !sameFile(st, st2) {
		return nil, ReasonChanged
	}
	return data, ""
}
