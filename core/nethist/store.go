package nethist

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// DefaultMaxBytes is the size of the day files at which the oldest day is
	// dropped.
	DefaultMaxBytes = 512 << 20
	// maxLine is the longest line, its newline included.
	maxLine = 4096
	// maxApps is how many apps the totals keep, Other included.
	maxApps = 2000
	// OtherKey and OtherName are the app the oldest apps are folded into.
	OtherKey  = "other"
	OtherName = "Other"

	totalsName    = "totals.json"
	maxTotalsFile = 16 << 20
	maxDirNames   = 100000
	totalsVersion = 1
)

var (
	// ErrUnsafeDir means the folder is a link, not a folder, or owned by
	// someone else.
	ErrUnsafeDir = errors.New("nethist: the history folder is not safe")
	// ErrTooLong means a record would be longer than one line may be.
	ErrTooLong = errors.New("nethist: the record is too long")
	// ErrBadLimit means a page size outside 1 to 200.
	ErrBadLimit = errors.New("nethist: the page size must be 1 to 200")
	// ErrBadCursor means a cursor History did not make, or one that no longer
	// fits the files.
	ErrBadCursor = errors.New("nethist: the cursor is not valid")
	// ErrBadApp means an app key that is empty or not a valid text.
	ErrBadApp   = errors.New("nethist: the app key is not valid")
	errTooLarge = errors.New("nethist: the file is too large")
	// ErrClosed means the store was closed.
	ErrClosed = errors.New("nethist: the store is closed")
)

// euid is the owner the folder and its files must have. A variable so that a
// test can stand for another owner; nothing else changes it.
var euid = os.Geteuid

// Options tunes a Store.
type Options struct {
	// MaxBytes is the size of the day files at which the oldest day is
	// dropped; DefaultMaxBytes when 0.
	MaxBytes int64
	// Now gives the time; time.Now when nil.
	Now func() time.Time
}

// AppTotal is what one app did since recording began.
type AppTotal struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	BundleID string `json:"bundle_id,omitempty"`
	Path     string `json:"path,omitempty"`
	First    int64  `json:"first"`
	Last     int64  `json:"last"`
	Requests uint64 `json:"requests"`
	BytesIn  uint64 `json:"bytes_in"`
	BytesOut uint64 `json:"bytes_out"`
	// Blocked counts the requests the firewall dropped; never above Requests.
	Blocked uint64 `json:"blocked,omitempty"`
}

// Totals is what every app did since recording began. Apps is sorted by key.
type Totals struct {
	Since    int64      `json:"since"`
	BytesIn  uint64     `json:"bytes_in"`
	BytesOut uint64     `json:"bytes_out"`
	Requests uint64     `json:"requests"`
	Apps     []AppTotal `json:"apps"`
}

// totalsFile is the content of totals.json.
type totalsFile struct {
	Version       int        `json:"version"`
	Since         int64      `json:"since"`
	BytesIn       uint64     `json:"bytes_in"`
	BytesOut      uint64     `json:"bytes_out"`
	Requests      uint64     `json:"requests"`
	DroppedBefore int64      `json:"dropped_before,omitempty"`
	LastSeq       uint64     `json:"last_seq"`
	Apps          []AppTotal `json:"apps"`
}

type counts struct{ in, out uint64 }

// Store is the history in one folder. Its methods are safe for use from
// several goroutines.
type Store struct {
	mu    sync.Mutex
	dirfd int // -1 once closed
	max   int64
	now   func() time.Time

	since         int64
	bytesIn       uint64
	bytesOut      uint64
	requests      uint64
	apps          map[string]*AppTotal
	droppedBefore int64
	lastSeq       uint64

	// ahead holds, per app, the bytes AddOpen counted that a later Append of
	// that app has not taken back yet.
	ahead map[string]counts

	days       map[string]int64 // day file name to its size
	totalsSize int64

	// readBudget is how many bytes of day files one History call reads
	// before it returns the page so far. Tests lower it.
	readBudget int64
}

// Open opens or makes the history folder dir (0700). dir must be a real
// folder owned by the caller; a link or another owner is ErrUnsafeDir.
func Open(dir string, o Options) (*Store, error) {
	if o.MaxBytes < 0 {
		return nil, errors.New("nethist: MaxBytes is negative")
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = DefaultMaxBytes
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("nethist: the folder %q is not an absolute path", dir)
	}
	dir = filepath.Clean(dir)
	fd, err := openDir(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dirfd: fd, max: o.MaxBytes, now: o.Now, readBudget: HistoryReadBudget}
	s.reset()
	if err := s.scanDays(); err != nil {
		unix.Close(fd)
		return nil, err
	}
	ok, err := s.loadTotals()
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	if !ok {
		s.rebuild()
	}
	return s, nil
}

// openDir makes and opens the history folder, private and of this user.
func openDir(dir string) (int, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return -1, fmt.Errorf("nethist: cannot make the folder: %w", err)
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return -1, fmt.Errorf("%w: %s is a link or not a folder", ErrUnsafeDir, dir)
		}
		return -1, fmt.Errorf("nethist: cannot open the folder: %w", err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("nethist: cannot open the folder: %w", err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || int(st.Uid) != euid() {
		unix.Close(fd)
		return -1, fmt.Errorf("%w: %s is not a folder of this user", ErrUnsafeDir, dir)
	}
	if st.Mode&0o7777 != 0o700 {
		if err := unix.Fchmod(fd, 0o700); err != nil {
			unix.Close(fd)
			return -1, fmt.Errorf("nethist: cannot make the folder private: %w", err)
		}
	}
	return fd, nil
}

func (s *Store) reset() {
	s.since, s.bytesIn, s.bytesOut, s.requests = 0, 0, 0, 0
	s.apps = map[string]*AppTotal{}
	s.droppedBefore = 0
	s.ahead = map[string]counts{}
	s.days = map[string]int64{}
	s.totalsSize = 0
}

// Close releases the folder. Later calls return ErrClosed.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return nil
	}
	err := unix.Close(s.dirfd)
	s.dirfd = -1
	return err
}

// dayName is the file of the UTC day of the Unix time at.
func dayName(at int64) string {
	return time.Unix(at, 0).UTC().Format("2006-01-02") + ".jsonl"
}

// isDayName reports whether name is exactly YYYY-MM-DD.jsonl of a real date.
func isDayName(name string) bool {
	day, ok := strings.CutSuffix(name, ".jsonl")
	return ok && isDay(day)
}

func isDay(day string) bool {
	if len(day) != 10 {
		return false
	}
	t, err := time.Parse("2006-01-02", day)
	return err == nil && t.Format("2006-01-02") == day
}

// isTempName reports whether name is a temporary totals file of this store.
func isTempName(name string) bool {
	rest, ok := strings.CutPrefix(name, "."+totalsName+".")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, ".tmp")
	if !ok || len(id) != 16 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func (s *Store) names() ([]string, error) {
	fd, err := unix.Openat(s.dirfd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("nethist: cannot list the folder: %w", err)
	}
	f := os.NewFile(uintptr(fd), "nethist")
	defer f.Close()
	var out []string
	for len(out) < maxDirNames {
		n, err := f.Readdirnames(1024)
		out = append(out, n...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("nethist: cannot list the folder: %w", err)
		}
	}
	return out, nil
}

// scanDays finds the day files: regular files with a day name. A link with
// such a name is not a day file and is never read.
func (s *Store) scanDays() error {
	names, err := s.names()
	if err != nil {
		return err
	}
	for _, n := range names {
		if !isDayName(n) {
			continue
		}
		var st unix.Stat_t
		if unix.Fstatat(s.dirfd, n, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
			continue
		}
		s.days[n] = st.Size
	}
	return nil
}

// openFile opens name inside the folder without following a link. The file
// must be a regular file of this user with one link.
func (s *Store) openFile(name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(s.dirfd, name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, fmt.Errorf("nethist: cannot open %s: %w", name, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("nethist: cannot open %s: %w", name, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != euid() || st.Nlink != 1 {
		unix.Close(fd)
		return nil, fmt.Errorf("%w: %s is not a plain file of this user", ErrUnsafeDir, name)
	}
	return os.NewFile(uintptr(fd), name), nil
}

// Append stores one request and counts it into the totals. Bytes that
// AddOpen already counted for the same app are taken back first, so they are
// not counted twice (see AddOpen).
func (s *Store) Append(r Request) error {
	if err := r.Valid(); err != nil {
		return err
	}
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("nethist: %w", err)
	}
	if len(line)+1 > maxLine {
		return ErrTooLong
	}
	line = append(line, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return ErrClosed
	}
	name := dayName(r.At)
	// A valid request is counted even when its write fails, so the totals
	// never drop when it ends. The error is still returned.
	if err := s.writeLine(name, line); err != nil {
		s.count(r, true)
		return err
	}
	s.count(r, true)
	if s.dropOld() {
		return s.flushLocked()
	}
	return nil
}

// writeLine appends line to the day file name. The caller holds s.mu.
func (s *Store) writeLine(name string, line []byte) error {
	f, err := s.openFile(name, unix.O_RDWR|unix.O_APPEND|unix.O_CREAT)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return fmt.Errorf("nethist: %w", err)
	}
	if st.Size() > 0 {
		// A line cut by a crash is closed first, so it spoils only itself.
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, st.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	n, werr := f.Write(line)
	cerr := f.Close()
	s.days[name] = st.Size() + int64(n)
	if werr != nil {
		return fmt.Errorf("nethist: cannot write %s: %w", name, werr)
	}
	if cerr != nil {
		return fmt.Errorf("nethist: cannot write %s: %w", name, cerr)
	}
	return nil
}

// AddOpen counts bytes of a request that is still open into the totals now,
// so that a crash loses at most what came after. The contract: the caller
// passes only the bytes it has not passed before for that request (the
// difference since its last call). When the request ends, the caller appends
// it with its full counts; Append then takes the bytes AddOpen counted for
// that app back before it adds the request's own, so they are counted once.
// Until every request whose bytes went through AddOpen has been appended, an
// app's totals can be lower than its requests, never higher. Bytes counted
// ahead are not remembered across a new Open: a request still open at a crash
// is never appended, so its counted bytes stay in the totals once.
func (s *Store) AddOpen(appKey string, in, out uint64) {
	if checkText("app", appKey, maxText, true) != nil || (in == 0 && out == 0) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return
	}
	a := s.apps[appKey]
	if a == nil {
		now := s.now().Unix()
		a = &AppTotal{Key: appKey, Name: appKey, First: now, Last: now}
		if appKey == OtherKey {
			a.Name = OtherName
		}
		s.apps[appKey] = a
	}
	a.BytesIn += in
	a.BytesOut += out
	s.bytesIn += in
	s.bytesOut += out
	c := s.ahead[appKey]
	c.in += in
	c.out += out
	s.ahead[appKey] = c
	s.fold()
}

// count adds r to the totals. takeAhead takes back what AddOpen counted.
func (s *Store) count(r Request, takeAhead bool) {
	in, out := r.BytesIn, r.BytesOut
	if takeAhead {
		if c, ok := s.ahead[r.AppKey]; ok {
			di, do := min(c.in, in), min(c.out, out)
			c.in -= di
			c.out -= do
			in -= di
			out -= do
			if c.in == 0 && c.out == 0 {
				delete(s.ahead, r.AppKey)
			} else {
				s.ahead[r.AppKey] = c
			}
		}
	}
	a := s.apps[r.AppKey]
	if a == nil {
		a = &AppTotal{Key: r.AppKey, First: r.At, Last: r.At}
		s.apps[r.AppKey] = a
	}
	if r.AppKey == OtherKey {
		a.Name, a.BundleID, a.Path = OtherName, "", ""
	} else {
		a.Name = r.App
		if r.BundleID != "" {
			a.BundleID = r.BundleID
		}
		if r.Path != "" {
			a.Path = r.Path
		}
	}
	a.First = min(a.First, r.At)
	a.Last = max(a.Last, r.At)
	a.Requests++
	if r.Blocked {
		a.Blocked++
	}
	a.BytesIn += in
	a.BytesOut += out
	s.requests++
	s.bytesIn += in
	s.bytesOut += out
	if s.since == 0 || r.At < s.since {
		s.since = r.At
	}
	s.lastSeq = max(s.lastSeq, r.Seq)
	s.fold()
}

// fold keeps at most maxApps apps: the app with the oldest Last (ties by
// key) is folded into Other until they fit.
func (s *Store) fold() {
	for len(s.apps) > maxApps {
		var old *AppTotal
		for k, a := range s.apps {
			if k == OtherKey {
				continue
			}
			if old == nil || a.Last < old.Last || (a.Last == old.Last && a.Key < old.Key) {
				old = a
			}
		}
		if old == nil {
			return
		}
		delete(s.apps, old.Key)
		o := s.apps[OtherKey]
		if o == nil {
			o = &AppTotal{Key: OtherKey, Name: OtherName, First: old.First, Last: old.Last}
			s.apps[OtherKey] = o
		}
		o.First = min(o.First, old.First)
		o.Last = max(o.Last, old.Last)
		o.Requests += old.Requests
		o.Blocked += old.Blocked
		o.BytesIn += old.BytesIn
		o.BytesOut += old.BytesOut
	}
}

func (s *Store) daySize() int64 {
	var n int64
	for _, v := range s.days {
		n += v
	}
	return n
}

// dropOld removes the oldest day files, never today's, while the day files
// pass the limit. It reports whether one was removed.
func (s *Store) dropOld() bool {
	today := dayName(s.now().Unix())
	dropped := false
	for s.daySize() > s.max {
		var oldest string
		for n := range s.days {
			if n != today && (oldest == "" || n < oldest) {
				oldest = n
			}
		}
		if oldest == "" {
			break
		}
		if err := unix.Unlinkat(s.dirfd, oldest, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			break
		}
		delete(s.days, oldest)
		t, _ := time.Parse("2006-01-02", strings.TrimSuffix(oldest, ".jsonl"))
		s.droppedBefore = max(s.droppedBefore, t.Add(24*time.Hour).Unix())
		dropped = true
	}
	return dropped
}

// Flush writes totals.json: a new temporary file in the folder, flushed to
// disk, then renamed over the old one.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return ErrClosed
	}
	return s.flushLocked()
}

func (s *Store) file() totalsFile {
	t := s.totalsLocked()
	return totalsFile{
		Version: totalsVersion, Since: t.Since, BytesIn: t.BytesIn, BytesOut: t.BytesOut,
		Requests: t.Requests, DroppedBefore: s.droppedBefore, LastSeq: s.lastSeq, Apps: t.Apps,
	}
}

func (s *Store) flushLocked() error {
	b, err := json.Marshal(s.file())
	if err != nil {
		return fmt.Errorf("nethist: %w", err)
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return fmt.Errorf("nethist: %w", err)
	}
	tmp := "." + totalsName + "." + hex.EncodeToString(id) + ".tmp"
	f, err := s.openFile(tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		f.Close()
		unix.Unlinkat(s.dirfd, tmp, 0)
		return fmt.Errorf("nethist: cannot write the totals: %w", err)
	}
	if _, err := f.Write(b); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		unix.Unlinkat(s.dirfd, tmp, 0)
		return fmt.Errorf("nethist: cannot write the totals: %w", err)
	}
	if err := unix.Renameat(s.dirfd, tmp, s.dirfd, totalsName); err != nil {
		unix.Unlinkat(s.dirfd, tmp, 0)
		return fmt.Errorf("nethist: cannot write the totals: %w", err)
	}
	unix.Fsync(s.dirfd)
	s.totalsSize = int64(len(b))
	return nil
}

// Totals gives a copy of the totals.
func (s *Store) Totals() Totals {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.totalsLocked()
}

func (s *Store) totalsLocked() Totals {
	t := Totals{Since: s.since, BytesIn: s.bytesIn, BytesOut: s.bytesOut, Requests: s.requests,
		Apps: make([]AppTotal, 0, len(s.apps))}
	for _, a := range s.apps {
		t.Apps = append(t.Apps, *a)
	}
	sort.Slice(t.Apps, func(i, j int) bool { return t.Apps[i].Key < t.Apps[j].Key })
	return t
}

// LastSeq is the highest Seq the store has seen.
func (s *Store) LastSeq() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastSeq
}

// DroppedBefore is the time before which details may have been dropped to
// keep the size limit, or 0.
func (s *Store) DroppedBefore() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.droppedBefore
}

// Size is the size of the day files and totals.json.
func (s *Store) Size() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.daySize() + s.totalsSize
}

// Clear removes the day files, totals.json and this store's temporary
// files, each by its exact name and without following a link. Any other
// file in the folder is left alone. The store stays usable and empty.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return ErrClosed
	}
	names, err := s.names()
	if err != nil {
		return err
	}
	var first error
	for _, n := range names {
		if !isDayName(n) && n != totalsName && !isTempName(n) {
			continue
		}
		var st unix.Stat_t
		if err := unix.Fstatat(s.dirfd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil ||
			(st.Mode&unix.S_IFMT != unix.S_IFREG && st.Mode&unix.S_IFMT != unix.S_IFLNK) {
			continue // a folder or another kind of file with our name is not ours
		}
		// unlinkat removes a link itself, never what it points at.
		if err := unix.Unlinkat(s.dirfd, n, 0); err != nil && !errors.Is(err, unix.ENOENT) && first == nil {
			first = fmt.Errorf("nethist: cannot remove %s: %w", n, err)
		}
	}
	s.reset()
	if first != nil {
		s.scanDays()
	}
	return first
}

// readSmall reads a whole small file of the folder, at most limit bytes.
func (s *Store) readSmall(name string, limit int64) ([]byte, error) {
	f, err := s.openFile(name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errTooLarge
	}
	return b, nil
}

// loadTotals reads totals.json and checks it. It reports false when the
// totals must be rebuilt from the day files: the file is missing while day
// files exist, or its content is not valid (a link, not a plain file of this
// user, too large, or a body that does not check). Any other error, such as a
// file that cannot be read, is returned, so that Open fails and the totals
// are never lowered by a rebuild that could not see them.
func (s *Store) loadTotals() (bool, error) {
	b, err := s.readSmall(totalsName, maxTotalsFile)
	switch {
	case err == nil:
	case errors.Is(err, unix.ENOENT):
		return len(s.days) == 0, nil
	case errors.Is(err, unix.ELOOP), errors.Is(err, ErrUnsafeDir), errors.Is(err, errTooLarge):
		return false, nil
	default:
		return false, fmt.Errorf("nethist: cannot read the totals: %w", err)
	}
	var t totalsFile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&t) != nil {
		return false, nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return false, nil
	}
	if checkTotals(t) != nil {
		return false, nil
	}
	s.since, s.bytesIn, s.bytesOut, s.requests = t.Since, t.BytesIn, t.BytesOut, t.Requests
	s.droppedBefore, s.lastSeq = t.DroppedBefore, t.LastSeq
	for i := range t.Apps {
		a := t.Apps[i]
		s.apps[a.Key] = &a
	}
	s.totalsSize = int64(len(b))
	return true, nil
}

// checkTotals refuses totals that do not add up or hold a bad field.
func checkTotals(t totalsFile) error {
	bad := errors.New("nethist: the totals are not valid")
	if t.Version != totalsVersion || t.Since < 0 || t.DroppedBefore < 0 || len(t.Apps) > maxApps {
		return bad
	}
	if t.Requests > 0 && t.Since == 0 {
		return bad
	}
	seen := map[string]bool{}
	var req, in, out uint64
	for _, a := range t.Apps {
		if seen[a.Key] || checkText("key", a.Key, maxText, true) != nil || checkText("name", a.Name, maxText, true) != nil ||
			checkText("bundle_id", a.BundleID, maxText, false) != nil || checkText("path", a.Path, maxPath, false) != nil ||
			a.First <= 0 || a.Last < a.First || a.Blocked > a.Requests {
			return bad
		}
		seen[a.Key] = true
		if req+a.Requests < req || in+a.BytesIn < in || out+a.BytesOut < out {
			return bad
		}
		req += a.Requests
		in += a.BytesIn
		out += a.BytesOut
	}
	if req != t.Requests || in != t.BytesIn || out != t.BytesOut {
		return bad
	}
	return nil
}

// rebuild counts the totals again from the day files, oldest first, reading
// at most the size limit, and writes them.
func (s *Store) rebuild() {
	days := s.days
	s.reset()
	s.days = days
	var budget = s.max
	for _, n := range s.sortedDays() {
		if budget <= 0 {
			break
		}
		f, err := s.openFile(n, unix.O_RDONLY)
		if err != nil {
			continue
		}
		budget -= forEachLine(io.LimitReader(f, budget), func(line []byte) {
			if r, ok := parseLine(line); ok {
				s.count(r, false)
			}
		})
		f.Close()
	}
	s.flushLocked()
}

func (s *Store) sortedDays() []string {
	out := make([]string, 0, len(s.days))
	for n := range s.days {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// forEachLine calls fn for each line of r without its newline. A line over
// maxLine is skipped without being held whole. It returns the bytes read.
func forEachLine(r io.Reader, fn func([]byte)) int64 {
	br := bufio.NewReaderSize(r, maxLine)
	var n int64
	skipping := false
	for {
		line, err := br.ReadSlice('\n')
		n += int64(len(line))
		if err == bufio.ErrBufferFull {
			skipping = true
			continue
		}
		if len(line) > 0 {
			if skipping {
				skipping = false
			} else {
				fn(bytes.TrimSuffix(line, []byte{'\n'}))
			}
		}
		if err != nil {
			return n
		}
	}
}

// parseLine reads one stored line strictly: not too long, JSON with no
// unknown field and nothing after it, and a valid request.
func parseLine(b []byte) (Request, bool) {
	if len(b)+1 > maxLine || len(b) == 0 {
		return Request{}, false
	}
	var r Request
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil {
		return Request{}, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return Request{}, false
	}
	if r.Valid() != nil {
		return Request{}, false
	}
	return r, true
}
