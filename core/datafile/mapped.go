package datafile

import (
	"crypto/ed25519"
	"errors"
	"github.com/iRavenIO/preen/core/geo"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// mapped is a file read through a read-only memory map, or, when the file
// could change under the map, a copy of it in memory.
type mapped struct {
	b    []byte
	copy bool
}

func (m *mapped) close() error {
	if m == nil || m.b == nil {
		return nil
	}
	if m.copy {
		m.b = nil
		return nil
	}
	err := syscall.Munmap(m.b)
	m.b = nil
	return err
}

// geteuid is a seam for the tests.
var geteuid = os.Geteuid

// mayMap says whether nobody with less right than this process can change the
// file while it is mapped: root owns it, or this process is not root and owns
// it itself, and neither the group nor others may write it. A shared map
// follows the file: a file cut short under it stops the process, and bytes
// rewritten after the signature check would be used unchecked. Any other file
// is read into memory, so what was checked is what is used.
func mayMap(uid uint32, mode uint32, euid int) bool {
	if mode&0o022 != 0 {
		return false
	}
	return uid == 0 || (euid != 0 && uid == uint32(euid))
}

// mapFd maps an open file read only and closes the descriptor. It checks what
// readFd checks: a regular file of a sane size and, for a file in a slot, the
// owner and the mode. An empty file cannot be mapped and is refused.
func mapFd(fd int, slot bool) (*mapped, error) {
	defer unix.Close(fd)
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
	if st.Size < int64(minFileLen) {
		return nil, fail(KindBadFormat, "not a Preen data file")
	}
	if st.Size > maxFile {
		return nil, fail(KindTooLarge, "file is too large")
	}
	if slot {
		if st.Uid != uint32(os.Geteuid()) && st.Uid != 0 {
			return nil, unsafePlace("file belongs to someone else")
		}
		if st.Mode&0o022 != 0 {
			return nil, unsafePlace("file is writable by others")
		}
	}
	if !mayMap(st.Uid, uint32(st.Mode), geteuid()) {
		b := make([]byte, st.Size)
		n, err := unix.Pread(fd, b, 0)
		for err == nil && n < len(b) {
			var k int
			if k, err = unix.Pread(fd, b[n:], int64(n)); k == 0 && err == nil {
				return nil, fail(KindBadFormat, "file changed while reading")
			}
			n += k
		}
		if err != nil {
			return nil, err
		}
		return &mapped{b: b, copy: true}, nil
	}
	b, err := syscall.Mmap(fd, 0, int(st.Size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	return &mapped{b: b}, nil
}

func mapBuiltIn(path string) (*mapped, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return mapFd(fd, false)
}

func mapSlot(slot, kind string) (*mapped, error) {
	dirfd, err := walkSlot(slot, false, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dirfd)
	fd, err := unix.Openat(dirfd, kind+".pdat", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return nil, unsafePlace("the update file is a link")
		}
		return nil, err
	}
	return mapFd(fd, true)
}

// decodeMapped checks a mapped file as load checks a read one: signature,
// header, kind, encoding and the kind's content check, all on the mapped
// bytes. On an error the map is closed.
func decodeMapped(m *mapped, err error, kind string, pub ed25519.PublicKey, ver string, spec Spec) (body, *mapped, error) {
	if err != nil {
		return body{}, nil, err
	}
	r, err := decodeEnc(m.b, kind, pub, ver, spec)
	if err != nil {
		m.close()
		return body{}, nil, err
	}
	return r, m, nil
}

// LoadMapped is LoadSpec for a kind whose body is stored plain (geocity): it
// maps the chosen file read only instead of reading it (a file that someone
// with less right could change is read into memory instead, see mayMap), checks the signature,
// the header and the content on the mapped bytes, and gives Raw as a slice of
// the map. The files are opened with no-follow, as the other loads open them.
// The update file wins over the built-in one by the same rules as Load. The
// close function unmaps the file; Raw must not be used after it.
func LoadMapped(p Places, kind, preenVersion string) (Loaded, func() error, error) {
	return loadMapped(p, kind, preenVersion, activeKey())
}

func loadMapped(p Places, kind, ver string, pub ed25519.PublicKey) (Loaded, func() error, error) {
	spec, ok := SpecOf(kind)
	return loadSpecMapped(p, kind, ver, pub, spec, ok)
}

// LoadCities is LoadMapped of the city table that also gives the parsed table:
// the content check is the parse, so it is done once and its result kept.
func LoadCities(p Places, preenVersion string) (*geo.Cities, func() error, error) {
	return loadCities(p, preenVersion, activeKey())
}

func loadCities(p Places, ver string, pub ed25519.PublicKey) (*geo.Cities, func() error, error) {
	parsed := map[*byte]*geo.Cities{}
	spec := GeoCitySpec
	spec.Raw = func(body []byte) error {
		c, err := geo.ParseCity(body)
		if err != nil {
			return fail(KindBadEntry, err.Error())
		}
		parsed[&body[0]] = c
		return nil
	}
	l, closeMap, err := loadSpecMapped(p, GeoCityKind, ver, pub, spec, true)
	if err != nil {
		return nil, closeMap, err
	}
	return parsed[&l.Raw[0]], closeMap, nil
}

func loadSpecMapped(p Places, kind, ver string, pub ed25519.PublicKey, spec Spec, ok bool) (Loaded, func() error, error) {
	var out Loaded
	nop := func() error { return nil }
	if !ok {
		return out, nop, fail(KindWrongKind, "unknown kind "+kind)
	}
	if spec.Encoding != EncodingPlain {
		return out, nop, fail(KindBadFormat, "the kind "+kind+" is not stored plain")
	}
	var bb body
	var bm *mapped
	if p.BuiltIn != "" {
		m, err := mapBuiltIn(p.BuiltIn)
		if r, m, err := decodeMapped(m, err, kind, pub, ver, spec); err == nil {
			bb, bm = r, m
		}
	}
	if p.Slot != "" {
		m, err := mapSlot(p.Slot, kind)
		r, sm, err := decodeMapped(m, err, kind, pub, ver, spec)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// No update file.
		case err != nil:
			out.Ignored = ignoredReason(err)
		case bm != nil && r.h.Version <= bb.h.Version:
			sm.close()
			out.Ignored = "The update file is older than the built-in one."
		default:
			bm.close()
			out.Header, out.Raw, out.Source = r.h, r.b, SourceUpdate
			return out, sm.close, nil
		}
	}
	if bm == nil {
		return out, nop, fail(KindNoData, "no data for "+kind)
	}
	out.Header, out.Raw, out.Source = bb.h, bb.b, SourceBuiltIn
	return out, bm.close, nil
}
