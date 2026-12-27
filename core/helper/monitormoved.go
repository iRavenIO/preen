package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
)

// A held file that leaves its path is moved or deleted, and the path alone does
// not say which. macOS finds a file by its volume and number ("/.vol"): when the
// same file is still there under another name it was moved, and a held one
// stays on the list, marked, with the path it had. Where it is now is
// looked up when the list is asked for. APFS gives a number to one
// file only, so another file is never taken for it.

// ownerHome is the home of the account uid, when it is one the helper acts for.
// A test puts its own in.
var ownerHome = func(uid uint32) (string, error) {
	p, err := root.FromPeer(uid)
	return p.Home(), err
}

// inQuarantine says whether path lies in one of Preen's quarantines, the
// helper's or that of a person: a file there was taken care of. A folder of
// that name anywhere else is not one, so what stands above it must be the home
// of the account that owns it.
func inQuarantine(path string) bool {
	// Only ASCII letters: other letters can change their length, and then a
	// place found in the one is not that place in the other.
	lower := asciiLower(path)
	if strings.HasPrefix(lower, strings.ToLower(scan.RootQuarantineDir)+"/") {
		return true
	}
	at := strings.Index(lower, strings.ToLower(scan.QuarantineDir("/"))+"/")
	if at <= 0 {
		return false
	}
	above, err := os.Stat(path[:at])
	if err != nil {
		return false
	}
	st, ok := above.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	home, err := ownerHome(st.Uid)
	if err != nil {
		return false
	}
	real, err := os.Stat(home)
	return err == nil && os.SameFile(above, real)
}

// movedElsewhere says whether the file of id is still a plain file with a name,
// outside Preen's quarantines. Whatever cannot be read says no.
func movedElsewhere(id scan.FileID) bool { return pathNow(id) != "" }

// pathNow is where the file of id is, when movedElsewhere says so, else "".
func pathNow(id scan.FileID) string {
	fd, err := unix.Open(fmt.Sprintf("/.vol/%d/%d", uint32(id.Dev), id.Ino),
		unix.O_EVTONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ""
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ino != id.Ino || st.Nlink == 0 {
		return ""
	}
	var buf [1024]byte
	if _, _, e := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), unix.F_GETPATH, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return ""
	}
	path := unix.ByteSliceToString(buf[:])
	if path == "" || inQuarantine(path) {
		return ""
	}
	return path
}

// leftLocked takes an entry whose file is not at its path. A held file that was
// moved stays, marked; anything else is dropped. elsewhere is what
// movedElsewhere said.
func (h *held) leftLocked(e *heldEntry, elsewhere bool) {
	if h.byIDLocked(e.id) != e {
		return
	}
	if !elsewhere || !e.moved && !e.held() {
		h.dropLocked(e)
		return
	}
	if !e.moved {
		e.moved, e.dirty = true, false
		h.changedLocked()
	}
}

// backLocked takes the mark off an entry whose file is at its path again.
func (h *held) backLocked(e *heldEntry) {
	if e.moved {
		e.moved = false
		h.changedLocked()
	}
}

// restoreMoved lists a saved finding, as moved, whose file was moved while the
// helper was away. Device and file numbers are given anew after a restart, so
// only a file with the finding's size and hash is taken. A kept one is left to
// the ordinary way.
func (h *held) restoreMoved(s *SavedFinding) {
	p := pathNow(s.file())
	if p == "" || s.SHA256 == "" || !stillSame(p, s.file(), s.SHA256, nil, map[sameKey]keptAnswer{}) {
		return
	}
	h.opMu.Lock()
	defer h.opMu.Unlock()
	if !h.waits(s) {
		return
	}
	e := h.entryOf(s)
	if !e.held() {
		return
	}
	e.moved, e.dirty = true, false
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.roomLocked() {
		return
	}
	h.resolveLocked(s.Path, s.file())
	h.insertLocked(e)
	h.changedLocked()
	h.tellLocked(e)
}

// forget takes a moved file off the list, which is the person's choice. Nothing
// is released: a file that is still held stays held until the next table.
func (h *held) forget(id string) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.byIDLocked(id)
	if e == nil {
		return errUnknownFinding
	}
	if !e.moved {
		return errChanged
	}
	h.removeLocked(e)
	return nil
}

// sameKey is one state of a file at a path, and the hash asked about. A write
// changes the change time, but not at once through a memory map, and root can
// set the clock back. So an answer is kept only on a volume with a fine change
// time, and only for keepAnswer.
type sameKey struct {
	path                string
	dev, ino            uint64
	size                int64
	ctimeSec, ctimeNsec int64
	sha                 string
}

// keptAnswer is what one read of a file said, and when.
type keptAnswer struct {
	same bool
	at   time.Time
}

const keepAnswer = time.Minute

var (
	answerClock = time.Now
	// volumeType is the file system a file is on, "" when not known. A test
	// replaces it.
	volumeType = func(f *os.File) string {
		var fs unix.Statfs_t
		if unix.Fstatfs(int(f.Fd()), &fs) != nil {
			return ""
		}
		return unix.ByteSliceToString(fs.Fstypename[:])
	}
)

// hashOf is the SHA-256 of size bytes of r, or "" when it holds another number.
// A test counts the reads.
var hashOf = func(r io.Reader, size int64) string {
	sum := sha256.New()
	if n, err := io.Copy(sum, io.LimitReader(r, size+1)); err != nil || n != size {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// stillSame says whether the file at path has the size of the finding and,
// where one is known, its hash. A volume may use a file number again. An answer
// of before is taken from known while the file has not changed; every answer
// given is put into now.
func stillSame(path string, want scan.FileID, sha string, known, now map[sameKey]keptAnswer) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ino != want.Ino || st.Size != want.Size {
		return false
	}
	if sha == "" {
		return true
	}
	key := sameKey{path, uint64(st.Dev), st.Ino, st.Size, int64(st.Ctim.Sec), int64(st.Ctim.Nsec), sha}
	a, ok := known[key]
	if !ok || answerClock().Sub(a.at) >= keepAnswer {
		got := hashOf(f, want.Size)
		// A file that could not be read is read again the next time.
		if got == "" {
			return false
		}
		a = keptAnswer{same: got == sha, at: answerClock()}
	}
	if t := volumeType(f); t == "apfs" || t == "hfs" {
		now[key] = a
	}
	return a.same
}

// maxMovedRead is the largest file read to name where it was moved.
const maxMovedRead = 256 << 20

// readSame is stillSame under readMu, and false once the client has gone.
func (h *held) readSame(ctx context.Context, path string, want scan.FileID, sha string, known, now map[sameKey]keptAnswer) bool {
	h.readMu.Lock()
	defer h.readMu.Unlock()
	return ctx.Err() == nil && stillSame(path, want, sha, known, now)
}

// movedTo is where each moved file of the list is now, by its id. A place that
// is not known, or cannot be sent as text, is not in it. The files are looked up
// without the list's lock, one at a time, until the client goes. A file above
// maxMovedRead is not read and not named.
func (h *held) movedTo(ctx context.Context) map[string]string {
	h.mu.Lock()
	type wanted struct {
		file scan.FileID
		sha  string
	}
	files := map[string]wanted{}
	for _, e := range h.entries {
		if e.moved {
			files[e.id] = wanted{e.file, e.sha256}
		}
	}
	h.mu.Unlock()
	to := map[string]string{}
	// The kept answers are replaced, never changed, so no lock is held while
	// files are read. Only what is still listed is kept.
	h.sameMu.Lock()
	known := h.same
	h.sameMu.Unlock()
	now := map[sameKey]keptAnswer{}
	for id, w := range files {
		if w.file.Size > maxMovedRead {
			continue
		}
		if p := pathNow(w.file); p != "" && utf8.ValidString(p) && h.readSame(ctx, p, w.file, w.sha, known, now) {
			to[id] = p
		}
	}
	h.sameMu.Lock()
	h.same = now
	h.sameMu.Unlock()
	return to
}

// isMoved says whether a listed finding is marked as moved.
func (h *held) isMoved(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.byIDLocked(id)
	return e != nil && e.moved
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
