package helper

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// This file keeps the list across a restart, in a file beside
// root's keep list, written the way that one is. Nothing in it decides that a
// file is harmful: each is checked again before it is listed.

// HeldStore keeps the listed findings.
type HeldStore interface {
	Load() ([]SavedFinding, error)
	Save([]SavedFinding) error
}

// SavedFinding is one finding in the file.
type SavedFinding struct {
	ID          string `json:"id"`
	Path        string `json:"path"`
	Dev         int64  `json:"dev"`
	Ino         uint64 `json:"ino"`
	Size        int64  `json:"size"`
	CtimeSec    int64  `json:"ctime_sec"`
	CtimeNsec   int64  `json:"ctime_nsec"`
	SHA256      string `json:"sha256"`
	Family      string `json:"family"`
	Group       string `json:"group"`
	By          string `json:"by,omitempty"`
	Value       string `json:"value,omitempty"`
	Found       int64  `json:"found"`
	LastStopped int64  `json:"last_stopped"`
	Stopped     uint64 `json:"stopped"`
	Started     bool   `json:"started"`
	// tries counts the checks the look asked for, under the list's mutex.
	tries int
}

func (s *SavedFinding) file() scan.FileID {
	return scan.FileID{Dev: uint64(s.Dev), Ino: s.Ino, Size: s.Size, CtimeSec: s.CtimeSec, CtimeNsec: s.CtimeNsec}
}

const (
	heldFileName    = "monitor-held.json"
	heldDirRel      = "Library/Application Support/Preen"
	heldVersion     = 1
	maxHeldFile     = 8 << 20
	saveDelay       = 2 * time.Second
	saveRetry       = time.Minute
	maxSavedFamily  = 512
	findingIDLength = 32
	// maxRetries is the most tries of the look at one saved finding; after them
	// it waits for new rules.
	maxRetries = 30
)

var (
	errStoreUnsafe = errors.New("the file is in an unsafe place (a link, or something others can change)")
	errStoreBig    = errors.New("the file is too large")
	errStoreBad    = errors.New("the file is damaged")
)

type fileStore struct {
	home string
	uid  uint32 // the owner a part may have besides root
}

type savedForm struct {
	Version  int            `json:"version"`
	Findings []SavedFinding `json:"findings"`
}

// OpenHeldStore gives the store of the given home.
func OpenHeldStore(home string) (HeldStore, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" {
		return nil, errors.New("the home folder must be a full path")
	}
	return &fileStore{home: home, uid: uint32(os.Geteuid())}, nil
}

func (s *fileStore) owned(st *unix.Stat_t) bool { return ownedBy(st, s.uid) }

// ownedBy says whether a part belongs to uid or root and nobody else can write
// it.
func ownedBy(st *unix.Stat_t, uid uint32) bool {
	return (st.Uid == uid || st.Uid == 0) && st.Mode&0o022 == 0
}

// walk opens the folder of the store (walkHome).
func (s *fileStore) walk(create bool) (int, error) {
	return walkHome(s.home, heldDirRel, s.uid, create)
}

// walkHome opens each part of the folder rel of a home from "/" with no link
// followed and checks each part. With create, missing parts below the home are
// made, mode 0700.
func walkHome(home, rel string, uid uint32, create bool) (int, error) {
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	parts := strings.Split(strings.TrimPrefix(filepath.Join(home, rel), "/"), "/")
	homeParts := len(strings.Split(strings.TrimPrefix(home, "/"), "/"))
	open := func(dir int, name string) (int, error) {
		n, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			err = errStoreUnsafe
		}
		return n, err
	}
	for i, name := range parts {
		next, err := open(fd, name)
		if create && i >= homeParts && errors.Is(err, unix.ENOENT) {
			if err = unix.Mkdirat(fd, name, 0o700); err == nil || errors.Is(err, unix.EEXIST) {
				next, err = open(fd, name)
			}
		}
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil || !ownedBy(&st, uid) {
			unix.Close(fd)
			return -1, errStoreUnsafe
		}
	}
	return fd, nil
}

// Load reads the file. A missing one is an empty list.
func (s *fileStore) Load() ([]SavedFinding, error) {
	b, err := s.read(heldFileName, maxHeldFile)
	if err != nil || b == nil {
		return nil, err
	}
	return parseSaved(b)
}

// read gives the bytes of a file of the helper's folder, nil when there is
// none.
func (s *fileStore) read(name string, limit int) ([]byte, error) {
	dfd, err := s.walk(false)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer unix.Close(dfd)
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, nil
	case errors.Is(err, unix.ELOOP):
		return nil, errStoreUnsafe
	case err != nil:
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink > 1 || !s.owned(&st) {
		return nil, errStoreUnsafe
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, errStoreBig
	}
	return b, nil
}

func parseSaved(b []byte) ([]SavedFinding, error) {
	var form savedForm
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&form); err != nil || form.Version != heldVersion || len(form.Findings) > maxSaved {
		return nil, errStoreBad
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errStoreBad
	}
	ids := map[string]bool{}
	for _, f := range form.Findings {
		p := f.Path
		signer := f.By == "" && f.Value == "" || f.By == byTeam && teamText(f.Value) || f.By == byCDHash && cdhashText(f.Value)
		if len(f.ID) != findingIDLength || !lowerHex(f.ID) || ids[f.ID] ||
			len(p) > maxMonitorPath || !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.IndexByte(p, 0) >= 0 ||
			f.SHA256 != "" && (len(f.SHA256) != 64 || !lowerHex(f.SHA256)) ||
			f.Group != groupMalware && f.Group != groupUnwanted || !signer || len(f.Family) > maxSavedFamily ||
			f.Size < 0 || f.CtimeNsec < 0 || f.CtimeNsec > 999999999 {
			return nil, errStoreBad
		}
		ids[f.ID] = true
	}
	return form.Findings, nil
}

// Save writes the whole list in one step.
func (s *fileStore) Save(list []SavedFinding) error {
	b, err := json.Marshal(savedForm{Version: heldVersion, Findings: append([]SavedFinding{}, list...)})
	if err != nil {
		return err
	}
	if len(b) > maxHeldFile {
		return errStoreBig
	}
	return s.write(heldFileName, b)
}

// write puts a new file in the place of the old one.
func (s *fileStore) write(name string, b []byte) error {
	dfd, err := s.walk(true)
	if err != nil {
		return err
	}
	defer unix.Close(dfd)
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := "." + name + ".tmp-" + hex.EncodeToString(rnd[:])
	fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	done := false
	defer func() {
		f.Close()
		if !done {
			_ = unix.Unlinkat(dfd, tmp, 0)
		}
	}()
	if _, err := f.Write(b); err != nil {
		return err
	}
	if err := unix.Fchmod(fd, 0o600); err != nil {
		return err
	}
	if err := unix.Fsync(fd); err != nil {
		return err
	}
	if err := unix.Renameat(dfd, tmp, dfd, name); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	done = true
	return unix.Fsync(dfd)
}

// pending are the saved findings that no check has decided yet.
func (h *held) pending() []*SavedFinding {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*SavedFinding(nil), h.restoring...)
}

// retries are the saved findings the look is to try again.
func (h *held) retries() (list []*SavedFinding) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.restoring {
		if s.tries < maxRetries {
			s.tries++
			list = append(list, s)
		}
	}
	return list
}

// resolveLocked takes the saved finding of this file at this path off what is
// pending. Another file at the path is not it.
func (h *held) resolveLocked(path string, id scan.FileID) {
	for i, s := range h.restoring {
		if s.Path == path && sameNode(s.file(), id) {
			h.restoring = append(h.restoring[:i:i], h.restoring[i+1:]...)
			h.changedLocked()
			return
		}
	}
}

// waits says whether a saved finding is still to be judged.
func (h *held) waits(s *SavedFinding) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.restoring, s)
}

// vanished moves a saved finding whose file is not at its path to what was
// dropped lately: it may have been moved while the helper was away.
func (h *held) vanished(s *SavedFinding) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	if !h.waits(s) {
		return
	}
	e := h.entryOf(s)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resolveLocked(s.Path, s.file())
	h.rememberGoneLocked(e)
}

// restore checks a saved finding again. Clean leaves the list, gone is
// remembered for a while; what cannot be decided waits, to be tried again.
func (m *MonitorHub) restore(s *SavedFinding) {
	h := m.held
	if !h.waits(s) {
		return
	}
	defer h.flush()
	now, state := pathState(m.checks.identity, s.Path, s.file())
	if state == fileGone {
		if movedElsewhere(s.file()) {
			h.restoreMoved(s)
		}
		// Another file may be there now: it is looked at, the old one is gone.
		var err error
		if now, err = m.checks.identity(s.Path); err != nil {
			h.vanished(s)
			return
		}
	} else if state == fileSame {
		if _, err := m.checks.identity(s.Path); err != nil {
			return
		}
	}
	same := sameNode(now, s.file())
	if s.By != "" && sameVersion(now, s.file()) {
		if family, ok := m.ruled(s.By, s.Value); ok {
			h.add(m.signed(s.Path, now, s.By, s.Value, family), m.checks.identity)
			return
		}
	}
	res, decided := m.checks.again(s.Path, now)
	if !decided {
		return
	}
	if res.Verdict != scan.CheckClean {
		h.add(finding{CheckResult: res}, m.checks.identity)
	}
	switch {
	case !same:
		h.vanished(s)
	case res.Verdict == scan.CheckClean:
		h.mu.Lock()
		defer h.mu.Unlock()
		h.resolveLocked(s.Path, s.file())
	}
}

// snapshot is what the file is to hold, kept files too, so that a Keep can be
// taken back after a restart. The file does not say which are kept: root's keep
// list does, when the file is checked again.
func (h *held) snapshot() []SavedFinding {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expireLocked()
	h.dirtyFile = false
	var out []SavedFinding
	for _, e := range h.entries {
		out = append(out, savedOf(e))
	}
	for _, s := range h.restoring {
		out = append(out, *s)
	}
	// What was dropped lately is kept, so that a restart does not lose a file
	// that was moved.
	for _, g := range h.gone {
		out = append(out, savedOf(g.e))
	}
	return out[:min(len(out), maxSaved)]
}

func savedOf(e *heldEntry) SavedFinding {
	family := e.family
	if len(family) > maxSavedFamily {
		// A letter cut in half would be written longer than it was read.
		family = strings.ToValidUTF8(family[:maxSavedFamily], "")
	}
	d := identityOfMsg(e.file)
	return SavedFinding{ID: e.id, Path: e.path, Dev: d.Dev, Ino: d.Ino, Size: d.Size,
		CtimeSec: d.CtimeSec, CtimeNsec: d.CtimeNsec, SHA256: e.sha256, Family: family, Group: e.group,
		By: e.by, Value: e.value, Found: unixOrZero(e.found), LastStopped: unixOrZero(e.lastStopped),
		Stopped: e.stopped, Started: e.started}
}

// save writes the list after a change, off the message path, and once more at
// the end when a change is left.
func (m *MonitorHub) save() {
	defer m.saver.Done()
	after := m.cfg.SaveAfter
	if after == nil {
		after = time.After
	}
	failed := false
	// retry fires once a minute after a save failed, until one works.
	var retry <-chan time.Time
	write := func() {
		m.held.mu.Lock()
		dirty := m.held.dirtyFile
		m.held.mu.Unlock()
		if !dirty {
			return
		}
		err := m.cfg.Saved.Save(m.held.snapshot())
		if err != nil && !failed {
			m.log("monitor: the findings could not be saved: " + err.Error())
		}
		failed = err != nil
		retry = nil
		if failed {
			retry = after(saveRetry)
			m.held.mu.Lock()
			m.held.dirtyFile = true
			m.held.mu.Unlock()
		}
	}
	for {
		select {
		case <-m.quit:
			write()
			return
		case <-retry:
			write()
			continue
		case <-m.held.wake:
		}
		select {
		case <-m.quit:
		case <-after(saveDelay):
		}
		write()
	}
}
