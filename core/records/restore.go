package records

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// The files of the root engine that sit beside its operations log: the entry
// records of the items it moved to the person's Trash (what Restore compares
// against) and the lock of the one root run at a time. They live in root's own
// records folder, which only root can write, never in the person's Trash.

// ErrRunLocked is the error of LockRun when another run holds the lock.
var ErrRunLocked = errors.New("records: another root run is in progress")

// ErrNoRestoreFile is the error of GetRestore for a file that is not there.
var ErrNoRestoreFile = errors.New("records: no such restore file")

const (
	restoreFolder = "restore"
	lockName      = "root.lock"
	maxRestoreLen = 256 << 20
)

var (
	restoreIDRE    = regexp.MustCompile(`^[0-9a-f]{32}$`)
	restoreStageRE = regexp.MustCompile(`^(pre|post)$`)
)

// ValidRestoreID says whether id has the shape of the ids of moves: 32 lower
// case hexadecimal digits.
func ValidRestoreID(id string) bool { return restoreIDRE.MatchString(id) }

// Dir is the folder of the log and of the files beside it.
func (s *Store) Dir() string { return s.dir }

// RootLines returns every root line whose ID or Of is id, oldest first.
func (s *Store) RootLines(id string) ([]RootRecord, error) {
	if !ValidRestoreID(id) {
		return nil, fmt.Errorf("records: %q is not the id of a move", id)
	}
	var out []RootRecord
	err := s.ReadEntries(func(e Entry) error {
		if e.Root != nil && (e.Root.ID == id || e.Root.Of == id) {
			out = append(out, *e.Root)
		}
		return nil
	})
	return out, err
}

func restoreName(id, stage string) (string, error) {
	if !restoreIDRE.MatchString(id) || !restoreStageRE.MatchString(stage) {
		return "", fmt.Errorf("records: %q %q is not a restore file", id, stage)
	}
	return id + "." + stage + ".json", nil
}

// openRestoreFolder opens the restore folder, making it (mode 0700) when asked,
// and refuses a link, a folder of another owner or one that others can reach.
func (s *Store) openRestoreFolder(create bool) (int, error) {
	if create {
		if err := os.Mkdir(filepath.Join(s.dir, restoreFolder), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return -1, fmt.Errorf("records: %w", err)
		}
	}
	fd, err := unix.Open(filepath.Join(s.dir, restoreFolder), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT {
			return -1, ErrNoRestoreFile
		}
		return -1, fmt.Errorf("records: the restore folder cannot be opened: %w", err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Uid != uint32(os.Geteuid()) {
		unix.Close(fd)
		return -1, errors.New("records: the restore folder is not owned by the user that runs the engine")
	}
	// The entry records name the entries and the hashes of root's files: only
	// the owner may enter or read the folder.
	if st.Mode&0o077 != 0 {
		unix.Close(fd)
		return -1, fmt.Errorf("records: the restore folder can be reached by others than its owner (mode %o)", st.Mode&0o777)
	}
	return fd, nil
}

// PutRestore stores one restore file: stage "pre" (written before the move) or
// "post" (written after the hand-over). It never replaces a file, and it never
// follows a link: a file that is already there is an error. The file is written
// in full under a temporary name, synced, and then given its name with an
// exclusive rename, so the name only ever holds a whole record: a crash or a
// failed write leaves no torn record that would block a later try.
func (s *Store) PutRestore(id, stage string, data []byte) error {
	name, err := restoreName(id, stage)
	if err != nil {
		return err
	}
	if len(data) > maxRestoreLen {
		return errors.New("records: restore file too large")
	}
	dfd, err := s.openRestoreFolder(true)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	if _, err := fstatatNoFollow(dfd, name); err == nil {
		return fmt.Errorf("records: %s: %w", name, unix.EEXIST)
	}
	tmp := fmt.Sprintf(".%s.tmp-%d-%d", name, os.Getpid(), time.Now().UnixNano())
	fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("records: %s: %w", name, err)
	}
	f := os.NewFile(uintptr(fd), tmp)
	werr := restoreWriteHook(stage)
	if werr == nil {
		_, werr = f.Write(data)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = unix.RenameatxNp(dfd, tmp, dfd, name, unix.RENAME_EXCL)
	}
	if werr != nil {
		_ = unix.Unlinkat(dfd, tmp, 0)
		return fmt.Errorf("records: %s: %w", name, werr)
	}
	return unix.Fsync(dfd)
}

// restoreWriteHook runs between the creation and the write of a restore file.
// Tests set it to stand for a crash or a full disk; otherwise it does nothing.
var restoreWriteHook = func(string) error { return nil }

func fstatatNoFollow(dfd int, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	return st, err
}

// GetRestore reads one restore file. A file that is not there is
// ErrNoRestoreFile. A link, a file that is not a plain file, one that has more
// than one name or one owned by another user is refused.
func (s *Store) GetRestore(id, stage string) ([]byte, error) {
	name, err := restoreName(id, stage)
	if err != nil {
		return nil, err
	}
	dfd, err := s.openRestoreFolder(false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dfd)
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT {
			return nil, ErrNoRestoreFile
		}
		return nil, fmt.Errorf("records: %s: %w", name, err)
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, fmt.Errorf("records: %s: %w", name, err)
	}
	if uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Size > maxRestoreLen {
		return nil, fmt.Errorf("records: %s is not a plain file of this user", name)
	}
	data := make([]byte, st.Size)
	for n := 0; n < len(data); {
		m, err := f.Read(data[n:])
		n += m
		if err != nil && n < len(data) {
			return nil, fmt.Errorf("records: %s: %w", name, err)
		}
	}
	return data, nil
}

// LockRun takes the lock of the one root run at a time, without waiting. The
// lock is an advisory lock of the system (flock) on a file of the records
// folder, held for as long as the returned release function is not called or
// the process lives: the system gives it up when the process ends, however it
// ends. So a lock left by a dead run is free at once, and no rule can break the
// lock of a live one: nothing here ever removes the file, steals the lock or
// trusts the process id the file names (it is only text for the message). When
// another run holds the lock the error is ErrRunLocked, with its process id when
// that can be read.
func (s *Store) LockRun() (release func(), err error) {
	fd, err := unix.Open(filepath.Join(s.dir, lockName), unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("records: the lock file cannot be opened: %w", err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("records: the lock file cannot be looked at: %w", err)
	}
	if uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
		unix.Close(fd)
		return nil, errors.New("records: the lock file is not a plain file of this user with one name")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if err == unix.EWOULDBLOCK {
			holder := make([]byte, 64)
			n, _ := unix.Pread(fd, holder, 0)
			unix.Close(fd)
			if n > 0 {
				return nil, fmt.Errorf("%w (process %s)", ErrRunLocked, string(trimNL(holder[:n])))
			}
			return nil, ErrRunLocked
		}
		unix.Close(fd)
		return nil, fmt.Errorf("records: the lock cannot be taken: %w", err)
	}
	// The file that was locked must still be the one at the name: a lock on a
	// file that was replaced between the open and the lock would guard nothing.
	var at unix.Stat_t
	if err := unix.Lstat(filepath.Join(s.dir, lockName), &at); err != nil || at.Ino != st.Ino || at.Dev != st.Dev {
		unix.Close(fd)
		return nil, errors.New("records: the lock file was replaced while it was locked")
	}
	// Text for a person reading the file: who holds it, since when. Nothing
	// decides on it.
	text := strconv.Itoa(os.Getpid()) + " " + time.Now().UTC().Format(time.RFC3339) + "\n"
	if err := unix.Ftruncate(fd, 0); err == nil {
		unix.Pwrite(fd, []byte(text), 0)
	}
	var once bool
	return func() {
		if once {
			return
		}
		once = true
		unix.Close(fd) // closing the descriptor gives the lock up
	}, nil
}

func trimNL(b []byte) []byte {
	for i, c := range b {
		if c == ' ' || c == '\n' || c == 0 {
			return b[:i]
		}
	}
	return b
}

// restoreMarkerName is the name of the marker of a Restore of the move id.
func restoreMarkerName(id string) (string, error) {
	if !restoreIDRE.MatchString(id) {
		return "", fmt.Errorf("records: %q is not the id of a move", id)
	}
	return id + ".restoring", nil
}

// PutRestoreMarker writes the marker that a Restore of the move id is about to
// rename the copy into the old place. It is
// written, synced and closed before the rename; an existing marker is an
// error.
func (s *Store) PutRestoreMarker(id string) error {
	name, err := restoreMarkerName(id)
	if err != nil {
		return err
	}
	dfd, err := s.openRestoreFolder(true)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	fd, err := unix.Openat(dfd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("records: %s: %w", name, err)
	}
	f := os.NewFile(uintptr(fd), name)
	err = markerSync(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = unix.Fsync(dfd)
	}
	if err != nil {
		// Nothing was renamed yet. A marker that stayed would refuse this
		// Restore for good.
		if uerr := unix.Unlinkat(dfd, name, 0); uerr == nil {
			_ = unix.Fsync(dfd)
		}
		return fmt.Errorf("records: %s: %w", name, err)
	}
	return nil
}

// markerSync syncs a new marker; a test makes it fail.
var markerSync = func(f *os.File) error { return f.Sync() }

// HasRestoreMarker says whether the marker of a Restore of the move id is
// there. Anything at the name counts, a link included; an error is returned
// when it cannot be told.
func (s *Store) HasRestoreMarker(id string) (bool, error) {
	name, err := restoreMarkerName(id)
	if err != nil {
		return false, err
	}
	dfd, err := s.openRestoreFolder(false)
	if errors.Is(err, ErrNoRestoreFile) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unix.Close(dfd)
	var st unix.Stat_t
	switch err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err {
	case nil:
		return true, nil
	case unix.ENOENT:
		return false, nil
	default:
		return false, fmt.Errorf("records: %s: %w", name, err)
	}
}

// ClearRestoreMarker removes the marker of a Restore of the move id. A marker
// that is not there is no error.
func (s *Store) ClearRestoreMarker(id string) error {
	name, err := restoreMarkerName(id)
	if err != nil {
		return err
	}
	dfd, err := s.openRestoreFolder(false)
	if errors.Is(err, ErrNoRestoreFile) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	if err := unix.Unlinkat(dfd, name, 0); err != nil && err != unix.ENOENT {
		return fmt.Errorf("records: %s: %w", name, err)
	}
	return unix.Fsync(dfd)
}
