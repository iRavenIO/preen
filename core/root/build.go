package root

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// Restore's copy. Root never gives root's ownership
// back to an object the person owned: the person may still hold a descriptor
// on it that can write, and no call takes such a descriptor back. So Restore
// builds the item anew, in a staging folder that only root can enter, on the
// volume of its old place: every folder and every link is made new, and every
// file is a new object that root creates and fills with the bytes it reads
// from the file in the person's Trash. Each file's bytes are hashed while they
// are copied and must match the SHA-256 taken from the file's own descriptor
// before the move; every entry, its kind and a link's target must match the
// record, with no entry missing and none added. Only then is the new tree
// given the recorded owners, modes and times and renamed into the old place.
//
// This is the only file of the package that creates, writes or unlinks
// anything, and it does so only inside the staging folder: it creates the
// staging folders, the new entries of the copy, and writes the copy's bytes.
// One function, clearStaging, unlinks, and it unlinks only objects that the
// same attempt created in its own staging folder, each checked by its device
// and inode against the set of what it made.

// The staging folder: /Library/Application Support/dev.koushamad.preen/restoring,
// which the root protected list keeps from any clean (Preen's own folders). Each
// attempt builds in a folder of its own inside it.
const (
	stagingParent  = "/Library/Application Support"
	stagingOwnName = "dev.koushamad.preen"
	stagingName    = "restoring"
)

// createFlags are the flags of the one open that creates: a new file, never an
// existing one, never through a link, for writing only.
const createFlags = unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_NOFOLLOW | unix.O_CLOEXEC

const (
	copyChunk = 1 << 20
	// spaceMargin is left free on the volume beyond the copy.
	spaceMargin = 32 << 20
	// entryAllowance is counted per entry of the copy, for its own space.
	entryAllowance = 4096
)

// Seams a test needs, because a test does not run as root and cannot fill a
// volume: the free space of a volume, and the change of owner of a new link.
// Variables of the package, not setters.
var (
	freeSpace = func(fd int) (uint64, error) {
		var s unix.Statfs_t
		if err := eintr(func() error { return unix.Fstatfs(fd, &s) }); err != nil {
			return 0, err
		}
		return s.Bavail * uint64(s.Bsize), nil
	}
	chownLinkAt = realChownLinkAt
)

// realChownLinkAt gives a new link its owner, without following it.
func realChownLinkAt(dir int, name string, uid, gid uint32) error {
	return unix.Fchownat(dir, name, int(uid), int(gid), unix.AT_SYMLINK_NOFOLLOW)
}

// hashFile is the SHA-256 of the first size bytes of the open file, read from
// its descriptor at their offsets. A file that ends before size is an error.
func hashFile(fd int, size int64) (string, error) {
	h := sha256.New()
	buf := make([]byte, copyChunk)
	for off := int64(0); off < size; {
		want := int64(len(buf))
		if size-off < want {
			want = size - off
		}
		var n int
		err := eintr(func() (err error) { n, err = unix.Pread(fd, buf[:want], off); return err })
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", errors.New("it is shorter than it was")
		}
		h.Write(buf[:n])
		off += int64(n)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// staging is one attempt's own folder in root's staging folder.
type staging struct {
	restoring int    // the folder restoring, open
	dir       int    // the attempt's folder, open
	name      string // the attempt's folder's name in restoring
	path      string // its logical path, for messages
	vol       uint64
	// made is every object this attempt created, by device and inode.
	made map[fileKey]bool
}

func (s *staging) close() {
	if s.dir >= 0 {
		unix.Close(s.dir)
		s.dir = -1
	}
	if s.restoring >= 0 {
		unix.Close(s.restoring)
		s.restoring = -1
	}
}

// rootOnly checks an open staging folder: a folder, owned by root, that no one
// else can enter (by its mode, and by an access list: it has none), on the volume
// vol, without the restricted flag.
func rootOnly(fd int, label string, vol uint64) (unix.Stat_t, *problem) {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return st, problemf(ReasonStaging, "%s cannot be looked at: %v", label, err)
	}
	switch {
	case kindOf(&st) != unix.S_IFDIR:
		return st, problemf(ReasonStaging, "%s is not a folder", label)
	case st.Uid != stagingOwner():
		return st, problemf(ReasonStaging, "%s is not owned by root", label)
	case uint32(st.Mode)&0o077 != 0:
		return st, problemf(ReasonStaging, "%s can be entered by others than root (mode %o)", label, uint32(st.Mode)&modeBits)
	case volumeID("staging", &st) != vol:
		return st, problemf(ReasonOtherVolume, "%s is not on the volume of the old place", label)
	case entryFlags(&st)&(sfRestricted|stuckFlags) != 0:
		return st, problemf(ReasonStaging, "%s carries a file flag", label)
	}
	// A mode of 0700 says nothing about an access list: an entry of the list can
	// let another account in. Any entry refuses the folder.
	has, err := hasACL(fd)
	switch {
	case err != nil:
		return st, problemf(ReasonStaging, "the access list of %s cannot be read: %v", label, err)
	case has:
		return st, problemf(ReasonStaging, "%s has an access list, which could let others than root enter", label)
	}
	return st, nil
}

// openOwnFolder opens the folder called name of the folder fd, making it (mode
// 0700) when it is not there, with no link followed, and checks it is root's
// alone.
func openOwnFolder(fd int, name, label string, vol uint64) (int, unix.Stat_t, *problem) {
	if err := eintr(func() error { return unix.Mkdirat(fd, name, 0o700) }); err != nil && err != unix.EEXIST {
		return -1, unix.Stat_t{}, problemf(ReasonStaging, "%s cannot be made: %v", label, err)
	}
	var nfd int
	err := eintr(func() (err error) {
		nfd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		if err == unix.ELOOP || err == unix.ENOTDIR {
			return -1, unix.Stat_t{}, problemf(ReasonLink, "%s is a link or not a folder", label)
		}
		return -1, unix.Stat_t{}, problemf(ReasonStaging, "%s cannot be opened: %v", label, err)
	}
	st, pr := rootOnly(nfd, label, vol)
	if pr != nil {
		unix.Close(nfd)
		return -1, st, pr
	}
	return nfd, st, nil
}

// openStaging opens, making them when needed, the staging folders on the way
// from the system root (each by the handle of the one above, with no link) and
// makes a new folder for this attempt. vol is the volume of the old place.
func openStaging(id string, vol uint64) (*staging, *problem) {
	c, pr := openChain(stagingParent)
	if pr != nil {
		return nil, problemf(pr.reason, "the staging folder cannot be reached: %s", pr.detail)
	}
	defer c.close()
	parent := c.last()
	switch {
	case parent.Uid != stagingOwner() || uint32(parent.Mode)&0o022 != 0:
		return nil, problemf(ReasonStaging, "%s is not root's alone", stagingParent)
	case volumeID("staging", &parent) != vol:
		return nil, problemf(ReasonOtherVolume, "%s is not on the volume of the old place, so a copy there cannot be renamed into it", stagingParent)
	}
	own, _, pr := openOwnFolder(c.fd, stagingOwnName, stagingParent+"/"+stagingOwnName, vol)
	if pr != nil {
		return nil, pr
	}
	defer unix.Close(own)
	path := stagingParent + "/" + stagingOwnName + "/" + stagingName
	rfd, _, pr := openOwnFolder(own, stagingName, path, vol)
	if pr != nil {
		return nil, pr
	}
	s := &staging{restoring: rfd, dir: -1, vol: vol, made: map[fileKey]bool{}}
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		s.close()
		return nil, problemf(ReasonStaging, "no name for the staging folder: %v", err)
	}
	s.name = id + "." + hex.EncodeToString(b[:])
	s.path = path + "/" + s.name
	if err := eintr(func() error { return unix.Mkdirat(rfd, s.name, 0o700) }); err != nil {
		s.close()
		return nil, problemf(ReasonStaging, "%s cannot be made: %v", s.path, err)
	}
	var dfd int
	err := eintr(func() (err error) {
		dfd, err = unix.Openat(rfd, s.name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		s.close()
		return nil, problemf(ReasonStaging, "%s cannot be opened: %v", s.path, err)
	}
	s.dir = dfd
	st, pr := rootOnly(dfd, s.path, vol)
	if pr != nil {
		s.close()
		return nil, pr
	}
	s.made[keyOf(&st)] = true
	return s, nil
}

// builder copies an item from the person's Trash, entry by entry, against the
// record made before the move. Without a staging folder it only reads and
// checks: the dry run of a Restore.
type builder struct {
	// setid are the entries whose record has a set-id bit: the new copy has none
	// until the last rename is made (applySetID).
	setid   []setidEntry
	st      *staging
	entries map[string]entryRec
	kids    map[string][]string
	vol     uint64
	budget  int
}

func newBuilder(entries []entryRec, st *staging, vol uint64) *builder {
	b := &builder{st: st, entries: map[string]entryRec{}, kids: childrenOf(entries), vol: vol, budget: len(entries)}
	for _, e := range entries {
		b.entries[e.Path] = e
	}
	return b
}

// build copies the item open as src (described by sst) to the name in the
// attempt's folder, and returns what it made there.
func (b *builder) build(src int, sst *unix.Stat_t, name string) (unix.Stat_t, error) {
	dir := -1
	if b.st != nil {
		dir = b.st.dir
	}
	if err := b.entry(src, sst, "", dir, name, 0); err != nil {
		return unix.Stat_t{}, err
	}
	if b.st == nil {
		return unix.Stat_t{}, nil
	}
	return statEntry(b.st.dir, name)
}

// made notes an object the attempt created.
func (b *builder) made(dir int, name string) error {
	st, err := statEntry(dir, name)
	if err != nil {
		return err
	}
	b.st.made[keyOf(&st)] = true
	return nil
}

// entry copies the entry rel, open as sfd, to dstName in the folder dst.
func (b *builder) entry(sfd int, sst *unix.Stat_t, rel string, dst int, dstName string, depth int) error {
	label := relOrItem(rel)
	want, ok := b.entries[rel]
	switch {
	case !ok:
		return &differ{fmt.Sprintf("%s was added", label)}
	case b.budget <= 0:
		return &differ{"the item holds more entries than it did"}
	case kindWord(kindOf(sst)) != want.Kind:
		return &differ{fmt.Sprintf("%s is not the kind of entry it was (it was %s, it is %s)", label, kindName(want.Kind), kindName(kindWord(kindOf(sst))))}
	case entryVolume(rel, sst) != b.vol:
		return &differ{fmt.Sprintf("%s is on another device", label)}
	case entryFlags(sst)&sfDataless != 0:
		return &differ{fmt.Sprintf("%s is not on this Mac in full (dataless)", label)}
	}
	b.budget--
	switch want.Kind {
	case wordFile:
		return b.file(sfd, sst, want, dst, dstName)
	case wordDir:
		return b.folder(sfd, want, rel, dst, dstName, depth)
	}
	return &differ{fmt.Sprintf("%s cannot be made again", label)}
}

// file copies one file: a new file, filled with the bytes read from the
// source's descriptor, which must hash to the recorded SHA-256 and end where
// the recorded size ends.
func (b *builder) file(sfd int, sst *unix.Stat_t, want entryRec, dst int, name string) error {
	label := relOrItem(want.Path)
	if sst.Size != want.Size {
		return &differ{fmt.Sprintf("%s changed in size", label)}
	}
	if want.Hash == "" {
		return &differ{fmt.Sprintf("%s has no recorded hash", label)}
	}
	dfd := -1
	if b.st != nil {
		err := eintr(func() (err error) { dfd, err = unix.Openat(dst, name, createFlags, 0o600); return err })
		if err != nil {
			return &os.PathError{Op: "create", Path: label, Err: err}
		}
		defer unix.Close(dfd)
		if err := b.made(dst, name); err != nil {
			return err
		}
	}
	h := sha256.New()
	buf := make([]byte, copyChunk)
	for off := int64(0); off < want.Size; {
		n := int64(len(buf))
		if want.Size-off < n {
			n = want.Size - off
		}
		var got int
		err := eintr(func() (err error) { got, err = unix.Pread(sfd, buf[:n], off); return err })
		if err != nil {
			return &os.PathError{Op: "read", Path: label, Err: err}
		}
		if got == 0 {
			return &differ{fmt.Sprintf("%s changed in size while it was copied", label)}
		}
		h.Write(buf[:got])
		restoreStep("chunk:" + label)
		if dfd >= 0 {
			if err := writeAll(dfd, buf[:got]); err != nil {
				return &os.PathError{Op: "write", Path: label, Err: err}
			}
		}
		off += int64(got)
	}
	// Nothing beyond the recorded size.
	var one [1]byte
	var extra int
	if err := eintr(func() (err error) { extra, err = unix.Pread(sfd, one[:], want.Size); return err }); err != nil {
		return &os.PathError{Op: "read", Path: label, Err: err}
	}
	if extra != 0 {
		return &differ{fmt.Sprintf("%s changed in size while it was copied", label)}
	}
	if hex.EncodeToString(h.Sum(nil)) != want.Hash {
		return &differ{fmt.Sprintf("%s was changed: its bytes are not the ones that were moved", label)}
	}
	if dfd < 0 {
		return nil
	}
	if err := eintr(func() error { return unix.Fsync(dfd) }); err != nil {
		return &os.PathError{Op: "fsync", Path: label, Err: err}
	}
	return b.setRecordedFor(dfd, want)
}

func writeAll(fd int, p []byte) error {
	for len(p) > 0 {
		var n int
		err := eintr(func() (err error) { n, err = unix.Write(fd, p); return err })
		if err != nil {
			return err
		}
		p = p[n:]
	}
	return nil
}

// setidEntry is an entry that was recorded with a set-id bit, and the object
// that was built for it.
type setidEntry struct {
	rel  string
	mode uint32
	gid  uint32
	key  fileKey
}

// setRecordedFor is setRecorded for a builder, which keeps the entries that were
// recorded with a set-id bit, so that the bit is put back only after the last
// rename (applySetID).
func (b *builder) setRecordedFor(fd int, want entryRec) error {
	if err := setRecorded(fd, want); err != nil {
		return err
	}
	if want.Mode&(unix.S_ISUID|unix.S_ISGID) == 0 {
		return nil
	}
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return &os.PathError{Op: "fstat", Path: relOrItem(want.Path), Err: err}
	}
	b.setid = append(b.setid, setidEntry{rel: want.Path, mode: want.Mode & modeBits, gid: want.GID, key: keyOf(&st)})
	return nil
}

// applySetID puts the set-id bits back, after the last rename: each entry is
// found again below the restored item through handles with no link followed, must
// be the object that was built, and gets its recorded mode. It returns how many it
// could not put back.
func (b *builder) applySetID(parent int, name string, primary uint32) (undone int, err error) {
	for _, e := range b.setid {
		fd, ferr := openBelow(parent, name, e.rel)
		if ferr != nil {
			undone++
			err = ferr
			continue
		}
		var st unix.Stat_t
		if serr := eintr(func() error { return unix.Fstat(fd, &st) }); serr != nil || keyOf(&st) != e.key {
			unix.Close(fd)
			undone++
			err = fmt.Errorf("%s is not the file that was built", relOrItem(e.rel))
			continue
		}
		mode := e.mode
		// The person can write the file by now. A set-group bit for a group that
		// is not their own would give them that group.
		if mode&unix.S_ISGID != 0 && e.gid != primary {
			mode &^= unix.S_ISGID
			undone++
			err = fmt.Errorf("%s had the set-group bit of a group that is not your own", relOrItem(e.rel))
		}
		if cerr := eintr(func() error { return chmodFd(fd, mode) }); cerr != nil {
			undone++
			err = &os.PathError{Op: "fchmod", Path: relOrItem(e.rel), Err: cerr}
		}
		unix.Close(fd)
	}
	return undone, err
}

// openBelow opens the entry rel of the item called name in the folder parent,
// one name at a time, with no link followed.
func openBelow(parent int, name, rel string) (int, error) {
	cur, _, err := openEntry(parent, name)
	if err != nil {
		return -1, err
	}
	if rel == "" {
		return cur, nil
	}
	for _, n := range strings.Split(rel, "/") {
		next, _, err := openEntry(cur, n)
		unix.Close(cur)
		if err != nil {
			return -1, err
		}
		cur = next
	}
	return cur, nil
}

// setRecorded gives a new file or folder, by its descriptor, the owner, mode
// and times of the record, without a set-id bit: that is put back after the
// last rename.
func setRecorded(fd int, want entryRec) error {
	label := relOrItem(want.Path)
	if err := eintr(func() error { return chownFd(fd, want.UID, want.GID) }); err != nil {
		return &os.PathError{Op: "fchown", Path: label, Err: err}
	}
	if err := eintr(func() error { return chmodFd(fd, want.Mode&modeBits&^(unix.S_ISUID|unix.S_ISGID)) }); err != nil {
		return &os.PathError{Op: "fchmod", Path: label, Err: err}
	}
	tv := []unix.Timeval{
		{Sec: want.ASec, Usec: int32(want.ANsec / 1000)},
		{Sec: want.MSec, Usec: int32(want.MNsec / 1000)},
	}
	if err := eintr(func() error { return unix.Futimes(fd, tv) }); err != nil {
		return &os.PathError{Op: "futimes", Path: label, Err: err}
	}
	return nil
}

// folder copies one folder: a new folder, then each of its entries, which
// must be exactly the recorded ones, then its owner, mode and times.
func (b *builder) folder(sfd int, want entryRec, rel string, dst int, name string, depth int) error {
	label := relOrItem(rel)
	if depth >= maxSurveyDepth {
		return &differ{"the item is nested deeper than it was"}
	}
	dfd := -1
	if b.st != nil {
		if err := eintr(func() error { return unix.Mkdirat(dst, name, 0o700) }); err != nil {
			return &os.PathError{Op: "mkdir", Path: label, Err: err}
		}
		if err := b.made(dst, name); err != nil {
			return err
		}
		err := eintr(func() (err error) {
			dfd, err = unix.Openat(dst, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			return err
		})
		if err != nil {
			return &os.PathError{Op: "open", Path: label, Err: err}
		}
		defer unix.Close(dfd)
	}
	names, more, err := folderNamesUpTo(sfd, b.budget+1)
	if err != nil {
		return &os.PathError{Op: "list", Path: label, Err: err}
	}
	if more {
		return &differ{"the item holds more entries than it did"}
	}
	restoreStep("listed:" + rel)
	seen := map[string]bool{}
	for _, n := range names {
		crel := relJoin(rel, n)
		if _, ok := b.entries[crel]; !ok {
			return &differ{fmt.Sprintf("%s was added", crel)}
		}
		hint, err := statEntry(sfd, n)
		if err != nil {
			return &differ{fmt.Sprintf("%s changed while it was looked at", crel)}
		}
		switch k := kindOf(&hint); k {
		case unix.S_IFREG, unix.S_IFDIR:
			cfd, cst, err := openEntry(sfd, n)
			if err != nil {
				return &differ{fmt.Sprintf("%s changed while it was looked at", crel)}
			}
			err = func() error {
				defer unix.Close(cfd)
				if kindOf(&cst) != k {
					return &differ{fmt.Sprintf("%s changed while it was looked at", crel)}
				}
				return b.entry(cfd, &cst, crel, dfd, n, depth+1)
			}()
			if err != nil {
				return err
			}
		case unix.S_IFLNK:
			if err := b.link(sfd, n, &hint, crel, dfd); err != nil {
				return err
			}
		default:
			return &differ{fmt.Sprintf("%s is not the kind of entry it was", crel)}
		}
		seen[crel] = true
	}
	for _, k := range b.kids[rel] {
		if !seen[k] {
			return &differ{fmt.Sprintf("%s was removed", k)}
		}
	}
	if dfd < 0 {
		return nil
	}
	return b.setRecordedFor(dfd, want)
}

// link makes one link anew, with the recorded target, which the link in the
// Trash must still have.
func (b *builder) link(sdir int, name string, hint *unix.Stat_t, rel string, dst int) error {
	want, ok := b.entries[rel]
	switch {
	case !ok:
		return &differ{fmt.Sprintf("%s was added", rel)}
	case b.budget <= 0:
		return &differ{"the item holds more entries than it did"}
	case want.Kind != wordLink:
		return &differ{fmt.Sprintf("%s is not the kind of entry it was (it was %s, it is a link)", rel, kindName(want.Kind))}
	case entryVolume(rel, hint) != b.vol:
		return &differ{fmt.Sprintf("%s is on another device", rel)}
	}
	b.budget--
	target, err := readLink(sdir, name)
	if err != nil || target != want.Target {
		return &differ{fmt.Sprintf("%s was changed: it points somewhere else now", rel)}
	}
	if b.st == nil {
		return nil
	}
	if err := eintr(func() error { return unix.Symlinkat(want.Target, dst, name) }); err != nil {
		return &os.PathError{Op: "symlink", Path: rel, Err: err}
	}
	if err := b.made(dst, name); err != nil {
		return err
	}
	if err := eintr(func() error { return chownLinkAt(dst, name, want.UID, want.GID) }); err != nil {
		return &os.PathError{Op: "lchown", Path: rel, Err: err}
	}
	return nil
}

// clearStaging unlinks what the attempt made, and then the attempt's own
// folder. It is the one function of the package that unlinks, and it is narrow
// by construction: it works only below the attempt's folder, which it holds
// open and which only root can enter; it opens every folder by the handle of
// the one above with no link followed; and it unlinks a name only when the
// object behind it (its device and inode, read with no link followed) is one
// that this attempt created. Anything else, for whatever reason it is there, is
// left and counted. It never touches an item: an item in the person's Trash or
// in its old place is not below the attempt's folder and was not made by it.
func clearStaging(s *staging) (left int, err error) {
	var walk func(dir int, depth int) error
	walk = func(dir int, depth int) error {
		if depth > maxSurveyDepth+1 {
			left++
			return nil
		}
		names, err := folderNames(dir)
		if err != nil {
			return err
		}
		for _, n := range names {
			st, err := statEntry(dir, n)
			if err != nil || !s.made[keyOf(&st)] {
				left++
				continue
			}
			flag := 0
			if kindOf(&st) == unix.S_IFDIR {
				cfd, err := openChildFolder(dir, n, st)
				if err != nil {
					left++
					continue
				}
				werr := walk(cfd, depth+1)
				unix.Close(cfd)
				if werr != nil {
					return werr
				}
				flag = unix.AT_REMOVEDIR
			}
			if err := eintr(func() error { return unix.Unlinkat(dir, n, flag) }); err != nil {
				left++
			}
		}
		return nil
	}
	if s.dir < 0 {
		return 0, errors.New("the staging folder is not open")
	}
	if err := walk(s.dir, 0); err != nil {
		return left, err
	}
	st, err := statEntry(s.restoring, s.name)
	if err != nil || !s.made[keyOf(&st)] {
		return left + 1, errors.New("the staging folder is not the one this attempt made")
	}
	if left > 0 {
		return left, fmt.Errorf("%d entries in %s were not made by this attempt and were left", left, s.path)
	}
	if err := eintr(func() error { return unix.Unlinkat(s.restoring, s.name, unix.AT_REMOVEDIR) }); err != nil {
		return 1, err
	}
	return 0, nil
}
