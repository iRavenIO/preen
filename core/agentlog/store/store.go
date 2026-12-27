// Package store keeps what core/agentlog reads, in one private folder of the
// person, and fills it. It holds only what the readers gave, which they masked.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/paths"
)

// The limits of the log.
const (
	// Days is how many days are kept, today included.
	Days = 30
	// MaxEverything and MaxActions are the bytes of segments by choice.
	MaxEverything = 1 << 30
	MaxActions    = 200 << 20
	// minFree is the free space below which nothing is written. A disk under
	// 100 GB uses 2% of its size in its place.
	minFree = 2 << 30

	dirMode  = 0o700
	fileMode = 0o600

	settingName = "setting.json"
	stateName   = "state.json"
	clearedName = "cleared.json"
	seenName    = "seen"
	collectLock = "collect.lock"
	writeLock   = "write.lock"
	version     = 1

	maxSmallFile = 4096
	lockWait     = 10 * time.Second
)

var (
	// ErrOff means the log is not turned on. Nothing was read or written.
	ErrOff = errors.New("agent log: it is off")
	// ErrBusy means another collector, or a writer, holds the folder.
	ErrBusy = errors.New("agent log: busy")
	// ErrUnsafe means the folder or a file in it is a link, or not the person's.
	ErrUnsafe = errors.New("agent log: the folder or a file in it is not safe")
	// ErrRoot means the call came from root, which never keeps this log.
	ErrRoot = errors.New("agent log: not kept by root")
	// ErrNoRoom means the disk is nearly full.
	ErrNoRoom = errors.New("agent log: the disk is nearly full, nothing is written")
	// ErrFull means today alone has reached the size limit.
	ErrFull = errors.New("agent log: today has reached the size limit, nothing more is written")
)

// Keep is what is recorded.
type Keep string

// The choices.
const (
	KeepEverything Keep = "everything"
	KeepActions    Keep = "actions"
)

// Setting is the person's choice. The zero value is off.
type Setting struct {
	On   bool
	Keep Keep
	// Since is when it was turned on.
	Since time.Time
	// Damaged says that the file is there and cannot be trusted: it counts as off.
	Damaged bool
}

type settingFile struct {
	Version int       `json:"version"`
	On      bool      `json:"on"`
	Keep    Keep      `json:"keep"`
	Since   time.Time `json:"since,omitzero"`
}

// Options tunes a Store. The zero value of a field gives the real thing.
type Options struct {
	// Home is the home folder of the agents' files.
	Home    string
	Readers []agentlog.Reader
	Now     func() time.Time
	// Progress is told after each batch of a collection.
	Progress func(Progress)
	// Cache keeps the compact form of the sessions asked last. Without one a
	// session is read anew each time.
	Cache *SessionCache
	// Words gives the words of the data file for the rules, asked at the start
	// of each collection. Nil leaves the rules with those of the code.
	Words func() *look.Words

	// Seams of the tests.
	maxBytes    int64
	euid        func() int
	free        func(fd int) (free, total uint64, err error)
	fail        func(step string) error
	saveEvery   time.Duration
	stateEvery  time.Duration
	searchTime  time.Duration
	maxSeen     int
	maxPrograms int
	// opened is told of each day file Activity reads.
	opened func(day string)
	// stateRead is told of each read of state.json.
	stateRead func()
}

// Store is the log in one folder. It holds no open file between calls, so the
// command line and the window's engine can each have one.
type Store struct {
	dir string
	o   Options
	// programs is what PutPrograms remembers between two calls.
	programs *programBook
}

// DefaultDir is the log's folder in Preen's support folder of the person.
func DefaultDir() (string, error) {
	return paths.Expand("~/Library/Application Support/preen/agentlog")
}

// Open returns the store in dir. It makes nothing: the folder comes with the
// first SetSetting.
func Open(dir string, o Options) (*Store, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("agent log: the folder %q is not an absolute path", dir)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.euid == nil {
		o.euid = os.Geteuid
	}
	if o.free == nil {
		o.free = freeSpace
	}
	if o.saveEvery == 0 {
		o.saveEvery = time.Second
	}
	if o.stateEvery == 0 {
		o.stateEvery = stateEvery
	}
	if o.searchTime == 0 {
		o.searchTime = 2 * time.Second
	}
	if o.maxSeen == 0 {
		o.maxSeen = maxSeenCalls
	}
	if o.maxPrograms == 0 {
		o.maxPrograms = MaxPrograms
	}
	if o.Readers == nil {
		o.Readers = agentlog.Readers()
	}
	if o.euid() == 0 {
		return nil, ErrRoot
	}
	return &Store{dir: filepath.Clean(dir), o: o, programs: &programBook{}}, nil
}

func freeSpace(fd int) (uint64, uint64, error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(fd, &st); err != nil {
		return 0, 0, err
	}
	return st.Bavail * uint64(st.Bsize), st.Blocks * uint64(st.Bsize), nil
}

// folder is the open log folder. Every file is reached through it by name.
type folder struct {
	fd   int
	euid int
}

func (d *folder) Close() { unix.Close(d.fd) }

func (d *folder) private(fd int, kind uint16, mode uint16) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != kind || int(st.Uid) != d.euid || (kind == unix.S_IFREG && st.Nlink != 1) {
		return ErrUnsafe
	}
	if st.Mode&0o7777 != mode {
		return unix.Fchmod(fd, uint32(mode))
	}
	return nil
}

func openDirAt(at int, name string) (int, error) {
	fd, err := unix.Openat(at, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		return -1, fmt.Errorf("%w: %s is a link or no folder", ErrUnsafe, name)
	}
	return fd, err
}

// folder opens the log folder, and makes it when asked. Neither it nor the
// support folder above it may be a link. A missing one is fs.ErrNotExist.
func (s *Store) folder(create bool) (*folder, error) {
	euid := s.o.euid()
	if euid == 0 {
		return nil, ErrRoot
	}
	parent := filepath.Dir(s.dir)
	if create {
		if err := os.MkdirAll(parent, dirMode); err != nil {
			return nil, fmt.Errorf("agent log: %w", err)
		}
	}
	p, err := openDirAt(unix.AT_FDCWD, parent)
	if err != nil {
		return nil, fmt.Errorf("agent log: %w", err)
	}
	defer unix.Close(p)
	var st unix.Stat_t
	if err := unix.Fstat(p, &st); err != nil || int(st.Uid) != euid {
		return nil, fmt.Errorf("%w: %s is not of this user", ErrUnsafe, parent)
	}
	name := filepath.Base(s.dir)
	if create {
		if err := unix.Mkdirat(p, name, dirMode); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, fmt.Errorf("agent log: %w", err)
		}
	}
	fd, err := openDirAt(p, name)
	if err != nil {
		return nil, fmt.Errorf("agent log: %w", err)
	}
	d := &folder{fd: fd, euid: euid}
	if err := d.private(fd, unix.S_IFDIR, dirMode); err != nil {
		d.Close()
		return nil, fmt.Errorf("agent log: %s: %w", s.dir, err)
	}
	return d, nil
}

// open opens a plain file of the person in the folder, with no link followed.
func (d *folder) open(name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(d.fd, name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, fileMode)
	if errors.Is(err, unix.ELOOP) {
		return nil, fmt.Errorf("%w: %s is a link", ErrUnsafe, name)
	}
	if err != nil {
		return nil, fmt.Errorf("agent log: %s: %w", name, err)
	}
	if err := d.private(fd, unix.S_IFREG, fileMode); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("agent log: %s: %w", name, err)
	}
	return os.NewFile(uintptr(fd), name), nil
}

// read gives a whole file of at most most bytes.
func (d *folder) read(name string, most int64) ([]byte, error) {
	f, err := d.open(name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(b)) > most {
		err = fmt.Errorf("agent log: %s is too large", name)
	}
	return b, err
}

// replace writes a new file and renames it over name, so a reader sees the old
// one or the new one, and a link in its place is never written through.
func (d *folder) replace(name string, b []byte, beforeRename func() error) error {
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	tmp := "." + name + "." + hex.EncodeToString(id) + ".tmp"
	f, err := d.open(tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = unix.Fsync(int(f.Fd()))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && beforeRename != nil {
		if err = beforeRename(); err != nil {
			return err // as after a crash: the temporary file stays
		}
	}
	if err == nil {
		err = unix.Renameat(d.fd, tmp, d.fd, name)
	}
	if err != nil {
		unix.Unlinkat(d.fd, tmp, 0)
		return fmt.Errorf("agent log: cannot write %s: %w", name, err)
	}
	return unix.Fsync(d.fd)
}

func (d *folder) names() ([]string, error) {
	fd, err := openDirAt(d.fd, ".")
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "agentlog")
	defer f.Close()
	n, err := f.Readdirnames(10_000)
	if err == io.EOF {
		err = nil
	}
	return n, err
}

// lock takes the lock of one name. The kernel lets go when the file closes, so
// a crash leaves none behind.
func (d *folder) lock(ctx context.Context, name string, wait time.Duration) (func(), error) {
	f, err := d.open(name, unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		return nil, err
	}
	end := time.Now().Add(wait)
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) || time.Now().After(end) || ctx.Err() != nil {
			f.Close()
			if errors.Is(err, unix.EWOULDBLOCK) {
				err = ErrBusy
			}
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (d *folder) setting() Setting {
	b, err := d.read(settingName, maxSmallFile)
	if errors.Is(err, unix.ENOENT) {
		return Setting{}
	}
	var v settingFile
	if err != nil || json.Unmarshal(b, &v) != nil || v.Version != version ||
		(v.Keep != KeepEverything && v.Keep != KeepActions) {
		return Setting{Damaged: true}
	}
	return Setting{On: v.On, Keep: v.Keep, Since: v.Since}
}

// Setting reads the choice. With no folder it is off.
func (s *Store) Setting() (Setting, error) {
	d, err := s.folder(false)
	if errors.Is(err, unix.ENOENT) {
		return Setting{}, nil
	}
	if err != nil {
		return Setting{}, err
	}
	defer d.Close()
	return d.setting(), nil
}

// SetSetting turns the log on or off and chooses what it keeps. Turning off
// keeps what is there.
func (s *Store) SetSetting(on bool, keep Keep) error {
	if keep != KeepEverything && keep != KeepActions {
		return fmt.Errorf("agent log: unknown choice %q", keep)
	}
	d, err := s.folder(on)
	if errors.Is(err, unix.ENOENT) && !on {
		return nil
	}
	if err != nil {
		return err
	}
	defer d.Close()
	unlock, err := d.lock(context.Background(), writeLock, lockWait)
	if err != nil {
		return err
	}
	defer unlock()
	old := d.setting()
	v := settingFile{Version: version, On: on, Keep: keep, Since: old.Since}
	if on && !old.On {
		v.Since = s.o.Now().UTC()
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return d.replace(settingName, b, nil)
}

type cleared struct {
	// At is the time of the last Clear: nothing older is stored again.
	At  time.Time `json:"at,omitzero"`
	Gen int64     `json:"gen"`
}

func (d *folder) cleared() (cleared, error) {
	var c cleared
	b, err := d.read(clearedName, maxSmallFile)
	if errors.Is(err, unix.ENOENT) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil {
		return c, fmt.Errorf("agent log: %s cannot be read: %w", clearedName, err)
	}
	return c, nil
}

// Clear removes the log and the memory of duplicates. The cursors stay, and no
// line older than now is stored later, so nothing comes back from the agents'
// files. The setting stays.
func (s *Store) Clear() error {
	d, err := s.folder(false)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer d.Close()
	unlock, err := d.lock(context.Background(), writeLock, lockWait)
	if err != nil {
		return err
	}
	defer unlock()
	c, err := d.cleared()
	if err != nil {
		c = cleared{} // a damaged mark is written anew
	}
	c.At, c.Gen = s.o.Now().UTC(), c.Gen+1
	if s.o.Cache != nil {
		s.o.Cache.drop(s.dir)
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	// The mark comes first: a crash half way still keeps the old lines out.
	if err := d.replace(clearedName, b, nil); err != nil {
		return err
	}
	names, err := d.names()
	if err != nil {
		return err
	}
	for _, n := range names {
		if isDayName(n) || n == seenName || (strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".tmp")) {
			if err := unix.Unlinkat(d.fd, n, 0); err != nil && !errors.Is(err, unix.ENOENT) {
				return fmt.Errorf("agent log: cannot remove %s: %w", n, err)
			}
		}
	}
	// The open calls in the cursors hold text. Take it out now unless a
	// collector runs; that one does it itself.
	release, err := d.lock(context.Background(), collectLock, 0)
	if errors.Is(err, ErrBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	st := d.loadState()
	st.scrub(c)
	return d.saveState(st, nil)
}
