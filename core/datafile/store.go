package datafile

import (
	"crypto/ed25519"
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
)

// Source of a loaded file.
const (
	SourceBuiltIn = "built-in"
	SourceUpdate  = "update"
)

// maxFile is the biggest file a data file read takes: the largest body plus the rest.
const maxFile = 257 << 20

// Validator checks the entries of a jsonl file for its kind. Nil means no check.
type Validator func(entries []json.RawMessage) error

// RawValidator checks the body of a binary file for its kind. Nil means no check.
type RawValidator func(body []byte) error

// Spec says how a kind's files are read: the body encoding the kind has and
// the check of its content. The caller gives it; a file never chooses it.
type Spec struct {
	Encoding string
	Entries  Validator
	Raw      RawValidator
}

// MalwareValidator is the content check of the malware kind.
func MalwareValidator(entries []json.RawMessage) error {
	_, err := DecodeMalware(entries)
	return err
}

// MalwareSpec is the spec of the malware kind.
var MalwareSpec = Spec{Encoding: EncodingJSONL, Entries: MalwareValidator}

func (s Spec) check(b body) error {
	if s.Encoding == EncodingBinary || s.Encoding == EncodingPlain {
		if s.Raw != nil {
			return s.Raw(b.b)
		}
		return nil
	}
	if s.Entries != nil {
		return s.Entries(b.e)
	}
	return nil
}

// Loaded is the data a kind uses.
type Loaded struct {
	Header  Header
	Entries []json.RawMessage
	// Raw is the body of a binary file (LoadRaw).
	Raw    []byte
	Source string
	// Ignored says, in a plain line, why an update file that exists was not used.
	Ignored string
}

func unsafePlace(detail string) error { return fail(KindUnsafePlace, detail) }

// ReadSource reads one file the careful way: no symlink, one descriptor for the
// checks and the read, a regular file of a sane size. It does not look at the
// owner or the mode: the bytes are read once and the signature is the check.
// It serves a file given to Install, preen-data verify and the built-in file in
// the app.
func ReadSource(path string) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return readFd(fd, path, false)
}

// readFd takes the descriptor, reads a regular file of a sane size and, for a
// file in a slot, checks the owner and the mode.
func readFd(fd int, name string, slot bool) ([]byte, error) {
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		if slot {
			return nil, unsafePlace("not a regular file")
		}
		return nil, fail(KindBadFormat, "not a regular file")
	}
	if st.Size < 0 || st.Size > maxFile {
		return nil, fail(KindTooLarge, "file is too large")
	}
	if slot {
		if st.Uid != euid() && st.Uid != 0 {
			return nil, unsafePlace("file belongs to someone else")
		}
		if st.Mode&0o022 != 0 {
			return nil, unsafePlace("file is writable by others")
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, st.Size+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != st.Size {
		return nil, fail(KindBadFormat, "file changed while reading")
	}
	return b, nil
}

type body struct {
	h Header
	e []json.RawMessage
	b []byte
}

func decodeEnc(raw []byte, kind string, pub ed25519.PublicKey, ver string, spec Spec) (body, error) {
	var r body
	var err error
	switch spec.Encoding {
	case EncodingBinary:
		r.h, r.b, err = DecodeRaw(raw, kind, pub, ver)
	case EncodingPlain:
		r.h, r.b, err = DecodePlain(raw, kind, pub, ver)
	default:
		r.h, r.e, err = Decode(raw, kind, pub, ver)
	}
	if err != nil {
		return body{}, err
	}
	if err := spec.check(r); err != nil {
		return body{}, err
	}
	return r, nil
}

// loadBuiltIn reads the file inside the app. Its owner and mode are not
// checked: a drag-installed app belongs to the person and the root helper must
// still read it. The signature is the check.
func loadBuiltIn(path, kind string, pub ed25519.PublicKey, ver string, spec Spec) (body, error) {
	raw, err := ReadSource(path)
	if err != nil {
		return body{}, err
	}
	return decodeEnc(raw, kind, pub, ver, spec)
}

func loadSlotFd(dirfd int, kind string, pub ed25519.PublicKey, ver string, spec Spec) (body, error) {
	fd, err := unix.Openat(dirfd, kind+".pdat", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return body{}, unsafePlace("the update file is a link")
		}
		return body{}, err
	}
	raw, err := readFd(fd, kind+".pdat", true)
	if err != nil {
		return body{}, err
	}
	return decodeEnc(raw, kind, pub, ver, spec)
}

func loadSlot(slot, kind string, pub ed25519.PublicKey, ver string, spec Spec) (body, error) {
	dirfd, err := walkSlot(slot, false, 0)
	if err != nil {
		return body{}, err
	}
	defer unix.Close(dirfd)
	return loadSlotFd(dirfd, kind, pub, ver, spec)
}

// Load picks the file a kind uses: the update file when it is valid, signed,
// of the right kind, passes the kind's check and is newer than the built-in
// one, else the built-in file.
func Load(p Places, kind, preenVersion string, validate Validator) (Loaded, error) {
	return load(p, kind, preenVersion, activeKey(), Spec{Encoding: EncodingJSONL, Entries: validate})
}

// LoadRaw is Load for a kind whose files have a binary body.
func LoadRaw(p Places, kind, preenVersion string, validate RawValidator) (Loaded, error) {
	return load(p, kind, preenVersion, activeKey(), Spec{Encoding: EncodingBinary, Raw: validate})
}

func load(p Places, kind, ver string, pub ed25519.PublicKey, spec Spec) (Loaded, error) {
	var out Loaded
	if !kindRE.MatchString(kind) {
		return out, fail(KindBadFormat, "kind is not valid")
	}
	var bb body
	haveBuiltIn := false
	if p.BuiltIn != "" {
		if r, err := loadBuiltIn(p.BuiltIn, kind, pub, ver, spec); err == nil {
			bb, haveBuiltIn = r, true
		}
	}
	if p.Slot != "" {
		r, err := loadSlot(p.Slot, kind, pub, ver, spec)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// No update file.
		case err != nil:
			out.Ignored = ignoredReason(err)
		case haveBuiltIn && r.h.Version <= bb.h.Version:
			out.Ignored = "The update file is older than the built-in one."
		default:
			out.Header, out.Entries, out.Raw, out.Source = r.h, r.e, r.b, SourceUpdate
			return out, nil
		}
	}
	if !haveBuiltIn {
		return out, fail(KindNoData, "no data for "+kind)
	}
	out.Header, out.Entries, out.Raw, out.Source = bb.h, bb.e, bb.b, SourceBuiltIn
	return out, nil
}

func ignoredReason(err error) string {
	switch {
	case errors.Is(err, ErrBadSignature):
		return "The update file is not signed by Preen."
	case errors.Is(err, ErrTooNew):
		return "The update file needs a newer Preen."
	case errors.Is(err, ErrUnsafePlace):
		return "The update file is in a place that is not safe."
	default:
		return "The update file is damaged."
	}
}

// Install checks a file and writes it to the slot. The kind's spec says the
// encoding and the content check. It refuses a version that is not higher than
// the built-in file and the file now in the slot. This is the only function of
// the package that writes.
func Install(p Places, kind, preenVersion, file string, spec Spec) (Header, error) {
	return install(p, kind, preenVersion, file, spec, activeKey())
}

func install(p Places, kind, ver, file string, spec Spec, pub ed25519.PublicKey) (Header, error) {
	if p.Slot == "" || !filepath.IsAbs(p.Slot) {
		return Header{}, errors.New("datafile: no update folder")
	}
	if !kindRE.MatchString(kind) {
		return Header{}, fail(KindBadFormat, "kind is not valid")
	}
	raw, err := ReadSource(file)
	if err != nil {
		return Header{}, err
	}
	r, err := decodeEnc(raw, kind, pub, ver, spec)
	if err != nil {
		return Header{}, err
	}
	h := r.h
	if p.BuiltIn != "" {
		if bb, err := loadBuiltIn(p.BuiltIn, kind, pub, ver, spec); err == nil && h.Version <= bb.h.Version {
			return Header{}, fail(KindNotNewer, "the built-in data is as new or newer")
		}
	}
	mode := uint32(0o700)
	if os.Geteuid() == 0 {
		mode = 0o755
	}
	dirfd, err := walkSlot(p.Slot, true, mode)
	if err != nil {
		return Header{}, err
	}
	defer unix.Close(dirfd)
	// One install at a time: the version check and the write are one step.
	if err := unix.Flock(dirfd, unix.LOCK_EX); err != nil {
		return Header{}, err
	}
	defer unix.Flock(dirfd, unix.LOCK_UN)
	sweepStale(dirfd)
	if sb, err := loadSlotFd(dirfd, kind, pub, ver, spec); err == nil && h.Version <= sb.h.Version {
		return Header{}, fail(KindNotNewer, "the installed update is as new or newer")
	}
	if err := writeAtomic(dirfd, kind+".pdat", raw); err != nil {
		return Header{}, err
	}
	return h, nil
}

// SlotSafe runs the folder checks a load of the slot runs: every folder from
// "/" down to the slot is opened without following links and must be ours or
// root's, with no write for group or others. It reads no file, opens nothing
// else and closes what it opened. It returns nil when the slot is in a safe
// place, and else the error a load would meet. A load uses the same walk.
func SlotSafe(slot string) error {
	fd, err := walkSlot(slot, false, 0)
	if err != nil {
		return err
	}
	return unix.Close(fd)
}

// safeDir checks an open folder: ours or root's, and nobody else can write it.
func safeDir(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if (st.Uid != euid() && st.Uid != 0) || st.Mode&0o022 != 0 {
		return unsafePlace("the update folder is not safe")
	}
	return nil
}

func openDirAt(dirfd int, name string) (int, error) {
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil && (errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR)) {
		return -1, unsafePlace("the update folder path holds a link or a file")
	}
	return fd, err
}

// walkSlot opens every part of the slot path from "/" with no-follow opens and
// checks each one. With create it makes the missing parts with the given mode.
// A missing part without create gives an error that matches os.ErrNotExist.
func walkSlot(slot string, create bool, mode uint32) (int, error) {
	if !filepath.IsAbs(slot) {
		return -1, errors.New("datafile: the update folder must be a full path")
	}
	slot = filepath.Clean(slot)
	if slot == "/" {
		return -1, errors.New("datafile: bad update folder")
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	if err := safeDir(fd); err != nil {
		unix.Close(fd)
		return -1, err
	}
	for _, name := range strings.Split(strings.TrimPrefix(slot, "/"), "/") {
		if name == "" || name == "." || name == ".." {
			unix.Close(fd)
			return -1, errors.New("datafile: bad folder name")
		}
		nfd, err := openDirAt(fd, name)
		if err != nil && create && errors.Is(err, unix.ENOENT) {
			if err = unix.Mkdirat(fd, name, mode); err != nil && !errors.Is(err, unix.EEXIST) {
				unix.Close(fd)
				return -1, err
			}
			created := err == nil
			nfd, err = openDirAt(fd, name)
			if err == nil && created {
				// The umask must not weaken or widen the mode.
				err = unix.Fchmod(nfd, mode)
				if err != nil {
					unix.Close(nfd)
				}
			}
		}
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = nfd
		if err := safeDir(fd); err != nil {
			unix.Close(fd)
			return -1, err
		}
	}
	return fd, nil
}

// staleAge is how old a leftover temporary file must be before it is removed.
const staleAge = time.Hour

// sweepStale removes temporary files that a crashed install left behind.
func sweepStale(dirfd int) {
	d, err := unix.Openat(dirfd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	f := os.NewFile(uintptr(d), "slot")
	names, _ := f.Readdirnames(-1)
	f.Close()
	for _, n := range names {
		if !strings.HasPrefix(n, ".") || !strings.Contains(n, ".tmp-") {
			continue
		}
		var st unix.Stat_t
		if err := unix.Fstatat(dirfd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || time.Since(time.Unix(st.Mtim.Unix())) < staleAge {
			continue
		}
		_ = unix.Unlinkat(dirfd, n, 0)
	}
}

func writeAtomic(dirfd int, name string, data []byte) (err error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := "." + name + ".tmp-" + hex.EncodeToString(rnd[:])
	fd, err := unix.Openat(dirfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	done := false
	defer func() {
		f.Close()
		if !done {
			_ = unix.Unlinkat(dirfd, tmp, 0)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := unix.Fchmod(fd, 0o644); err != nil {
		return err
	}
	if err := unix.Fsync(fd); err != nil {
		return err
	}
	if err := unix.Renameat(dirfd, tmp, dirfd, name); err != nil {
		return fmt.Errorf("datafile: %w", err)
	}
	done = true
	return unix.Fsync(dirfd)
}
