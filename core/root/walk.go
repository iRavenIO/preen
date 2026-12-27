package root

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
)

// This file, with handle.go, opens the files of an item, changes the owner or
// the mode of one, or renames one. Every step of it works through handles: the
// folders of a path are opened one by one from the system root with no link
// followed, and everything inside an item is opened from the handle of its
// folder. What is read about an object (its kind, link count, device, flags,
// owner, size and times) is read from the descriptor that was opened, never
// from its name again. The one thing that cannot be opened is a link, a fifo or
// a socket: those are described by the handle of their folder, without
// following them.
//
// Nothing here removes or creates anything. Restore's copy is in build.go.

// The words of an entry's kind in the entry record.
const (
	wordFile  = "f"
	wordDir   = "d"
	wordLink  = "l"
	wordOther = "o"
)

func kindWord(kind uint32) string {
	switch kind {
	case unix.S_IFREG:
		return wordFile
	case unix.S_IFDIR:
		return wordDir
	case unix.S_IFLNK:
		return wordLink
	}
	return wordOther
}

// The file flags of <sys/stat.h> the mover looks at. sfRestricted is the flag
// of System Integrity Protection. The others stop a change of owner or mode
// halfway, or make a read fetch the file from somewhere else: an item that
// carries one is not moved.
const (
	sfRestricted = 0x00080000
	ufImmutable  = 0x00000002
	ufAppend     = 0x00000004
	sfImmutable  = 0x00020000
	sfAppend     = 0x00040000
	sfNoUnlink   = 0x00100000
	sfDataless   = 0x40000000
	stuckFlags   = ufImmutable | ufAppend | sfImmutable | sfAppend | sfNoUnlink | sfDataless
)

// firstPersonUID is the first user id of a person's account. An entry of any
// other account at or above it is another person's.
const firstPersonUID = 500

// The bounds of the walks. Variables so that a test can lower them.
var (
	// maxRecordEntries is the most entries of an item that are recorded, and the
	// most that Restore puts back. An item with more is moved all
	// the same, its record says so, and it cannot be restored.
	maxRecordEntries = 100000
	// maxHashBytes is the most file data of an item that is hashed before the
	// move, and so the most that Restore copies back. An item with more is moved
	// all the same and cannot be restored.
	maxHashBytes int64 = 256 << 20
	// maxSurveyEntries is the most entries of an item that are looked at before
	// it moves. An item with more is refused: what is not looked at is not known
	// to hold no hard link.
	maxSurveyEntries = 1000000
	// maxSurveyDepth is the deepest folder of an item that is walked.
	maxSurveyDepth = 64
)

// The calls that change an owner, a mode or an access list, and the reads that
// a test must be able to stand in for, because a test does not run as root.
// They are variables of the package, not setters: no code outside the package
// and its tests can reach them.
var (
	chownFd    = func(fd int, uid, gid uint32) error { return unix.Fchown(fd, int(uid), int(gid)) }
	chmodFd    = func(fd int, mode uint32) error { return unix.Fchmod(fd, mode) }
	clearACLFd = clearACL
	entryUID   = func(st *unix.Stat_t) uint32 { return st.Uid }
	entryFlags = func(st *unix.Stat_t) uint32 { return st.Flags }
	// crashAt is called at the points after the rename where a failure leaves a
	// state that Restore must cope with. A release build never fails there.
	crashAt = func(stage string) error { return nil }
	// entryVolume is the device figure of an entry of an item, named by its path
	// below the item.
	entryVolume = func(rel string, st *unix.Stat_t) uint64 { return volumeID("item", st) }
)

// The stages crashAt is called with.
const (
	stageAfterRename    = "after-rename"
	stageAfterMovedLine = "after-moved-line"
	stageAfterHandover  = "after-handover"
	stageRestoreStaged  = "restore-staged"
	stageRestoreBuilt   = "restore-built"
	stageRestoreMoved   = "restore-moved"
)

// entryRec is one entry of an item in an entry record, named by its path
// below the item ("" for the item itself).
type entryRec struct {
	Path string `json:"p"`
	Kind string `json:"k"`
	Size int64  `json:"s,omitempty"`
	UID  uint32 `json:"u"`
	GID  uint32 `json:"g"`
	Mode uint32 `json:"m"`
	// The change, modification and access times.
	CSec  int64 `json:"cs,omitempty"`
	CNsec int64 `json:"cn,omitempty"`
	MSec  int64 `json:"ms,omitempty"`
	MNsec int64 `json:"mn,omitempty"`
	ASec  int64 `json:"as,omitempty"`
	ANsec int64 `json:"an,omitempty"`
	// Which object it was: device, inode and creation time, in the record made
	// before the move.
	Dev   uint64 `json:"dv,omitempty"`
	Ino   uint64 `json:"i,omitempty"`
	BSec  int64  `json:"bs,omitempty"`
	BNsec int64  `json:"bn,omitempty"`
	// Hash is the SHA-256 of a file's bytes, read from its own descriptor
	// before the move; Target is the text of a link. Both only in the record
	// made before the move, and Hash only when the item is restorable.
	Hash   string `json:"h,omitempty"`
	Target string `json:"t,omitempty"`
	// Given says that the hand-over changed the owner of the entry.
	Given bool `json:"given,omitempty"`
}

func recOf(rel string, st *unix.Stat_t) entryRec {
	e := entryRec{Path: rel, Kind: kindWord(kindOf(st)), UID: entryUID(st), GID: st.Gid, Mode: uint32(st.Mode) & modeBits,
		CSec: int64(st.Ctim.Sec), CNsec: int64(st.Ctim.Nsec), MSec: int64(st.Mtim.Sec), MNsec: int64(st.Mtim.Nsec),
		ASec: int64(st.Atim.Sec), ANsec: int64(st.Atim.Nsec)}
	if e.Kind != wordDir {
		e.Size = st.Size
	}
	return e
}

// fileKey and stamp name an object: its device and inode, and its creation
// time, which tells a new object apart from an old one that had the inode.
type fileKey struct{ dev, ino uint64 }

type stamp struct{ sec, nsec int64 }

func keyOf(st *unix.Stat_t) fileKey { return fileKey{uint64(uint32(st.Dev)), st.Ino} }

func stampOf(st *unix.Stat_t) stamp { return stamp{int64(st.Btim.Sec), int64(st.Btim.Nsec)} }

func relJoin(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

// chain is the open folder of an item and what was read from the descriptors
// of every folder on the way to it.
type chain struct {
	fd    int
	steps []unix.Stat_t // the system root first, then one per folder name
	names []string
}

func (c *chain) close() {
	if c.fd >= 0 {
		unix.Close(c.fd)
		c.fd = -1
	}
}

func (c *chain) last() unix.Stat_t { return c.steps[len(c.steps)-1] }

// openChain opens the folder at the logical path dir: the system root first
// (opened with no link in its own path), then each name below it with openat,
// refusing a link at every step, and reading each step's flags from its
// descriptor. A folder carrying the restricted flag, at any step, is refused.
func openChain(dir string) (*chain, *problem) {
	root, err := paths.SystemRoot()
	if err != nil {
		return nil, problemf(ReasonSystemRoot, "%v", err)
	}
	res, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, problemf(ReasonSystemRoot, "the system root cannot be resolved: %v", err)
	}
	cur, err := openFolder(res)
	if err != nil {
		if errors.Is(err, errLink) {
			return nil, problemf(ReasonLink, "a link is in the way of %s", res)
		}
		return nil, problemf(ReasonMoveFailed, "%s cannot be opened: %v", res, err)
	}
	c := &chain{fd: cur}
	push := func(fd int, name string) *problem {
		var st unix.Stat_t
		if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
			return problemf(ReasonMoveFailed, "%s cannot be looked at: %v", name, err)
		}
		if entryFlags(&st)&sfRestricted != 0 {
			return problemf(ReasonRestricted, "%s is protected by the system (the restricted flag)", name)
		}
		c.steps = append(c.steps, st)
		c.names = append(c.names, name)
		return nil
	}
	if p := push(cur, "/"); p != nil {
		c.close()
		return nil, p
	}
	for _, name := range strings.Split(strings.Trim(dir, "/"), "/") {
		if name == "" {
			continue
		}
		if name == "." || name == ".." || strings.ContainsRune(name, 0) {
			c.close()
			return nil, problemf(ReasonBadPath, "%q is not a plain name", name)
		}
		var next int
		err := eintr(func() (err error) {
			next, err = unix.Openat(c.fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			return err
		})
		if err != nil {
			c.close()
			switch err {
			case unix.ELOOP, unix.ENOTDIR:
				return nil, problemf(ReasonLink, "%s in %s is not a folder, or is a link", name, dir)
			case unix.ENOENT:
				return nil, problemf(ReasonGone, "%s is not there", dir)
			}
			return nil, problemf(ReasonMoveFailed, "%s cannot be opened: %v", dir, err)
		}
		unix.Close(c.fd)
		c.fd = next
		if p := push(next, name); p != nil {
			c.close()
			return nil, p
		}
	}
	return c, nil
}

// survey is the walk of an item before it moves.
type survey struct {
	vol    uint64
	person uint32
	count  int
	// bytes is the size of every file of the item, added up.
	bytes   int64
	entries []entryRec
	// capped says that the item held more entries than are recorded.
	capped bool
	// ids names every entry that was looked at, for the hand-over: it gives
	// only an object whose device, inode and creation time are here.
	ids map[fileKey]stamp
	// hash says that each file is hashed (a real move; a dry run does not).
	hash bool
	// why says why Restore will not be available for the item; "" when it
	// will be.
	why string
	// attrs says that at least one file or folder of the item has extended
	// attributes, which Restore does not put back (only their names are read,
	// never their values).
	attrs bool
}

func (s *survey) restorable() bool { return s.why == "" }

func (s *survey) notRestorable(format string, a ...any) {
	if s.why == "" {
		s.why = fmt.Sprintf(format, a...)
	}
}

// surveyItem looks at the item and everything inside it through handles. It
// refuses the whole item for a file or a link with more than one name, an entry
// on another device, an entry with the restricted flag or with a flag that stops
// a change of owner or mode (immutable, append-only, no-unlink) or that makes a
// read fetch it (dataless), an entry of another person's account, a setuid or
// setgid entry that is not the person's, a folder nested deeper than the bound and more entries
// than the bound. It records each entry up to maxRecordEntries, with its owner,
// group, mode, kind, size, times and identity, the target of a link and, with
// hash, the SHA-256 of a file's bytes read from its own descriptor. It says
// whether Restore will be available: not for an item with more entries than are
// recorded, more file data than maxHashBytes, or an entry that is not a file, a
// folder or a link.
func surveyItem(efd int, st *unix.Stat_t, person uint32, hash bool) (*survey, *problem) {
	s := &survey{vol: entryVolume("", st), person: person, ids: map[fileKey]stamp{}, hash: hash}
	if p := s.visit(efd, -1, "", st, "", 0); p != nil {
		return nil, p
	}
	if s.capped {
		s.notRestorable("the item holds more than %d entries", maxRecordEntries)
	}
	if s.bytes > maxHashBytes {
		s.notRestorable("the item holds more than %d MB of files", maxHashBytes>>20)
	}
	return s, nil
}

// visit looks at one entry: open as h, or (a link, a fifo, a socket) named
// name in the folder dir.
func (s *survey) visit(h, dir int, name string, st *unix.Stat_t, rel string, depth int) *problem {
	s.count++
	label := relOrItem(rel)
	kind := kindOf(st)
	uid := entryUID(st)
	switch {
	case s.count > maxSurveyEntries:
		return problemf(ReasonTooLarge, "the item holds more than %d entries", maxSurveyEntries)
	case entryVolume(rel, st) != s.vol:
		return problemf(ReasonOtherDevice, "%s is on another device than the item", label)
	case kind != unix.S_IFDIR && st.Nlink > 1:
		return problemf(ReasonHardLinks, "%s has %d names: a hard link could hand over a file that is somewhere else too", label, st.Nlink)
	case entryFlags(st)&sfRestricted != 0:
		return problemf(ReasonRestricted, "%s is protected by the system (the restricted flag)", label)
	case entryFlags(st)&stuckFlags != 0:
		return problemf(ReasonFlags, "%s carries a file flag (immutable, append-only, no-unlink or dataless) that would stop the hand-over halfway", label)
	case uid >= firstPersonUID && uid != s.person:
		return problemf(ReasonOtherPerson, "%s belongs to another person's account (user %d)", label, uid)
	case uid != s.person && uint32(st.Mode)&(unix.S_ISUID|unix.S_ISGID) != 0:
		return problemf(ReasonSetID, "%s is setuid or setgid and does not belong to you (user %d)", label, uid)
	}
	s.ids[keyOf(st)] = stampOf(st)
	if h >= 0 && !s.attrs {
		s.attrs = hasAttributes(h)
	}
	rec := recOf(rel, st)
	rec.Dev, rec.Ino, rec.BSec, rec.BNsec = uint64(uint32(st.Dev)), st.Ino, int64(st.Btim.Sec), int64(st.Btim.Nsec)
	switch kind {
	case unix.S_IFREG:
		s.bytes = addSize(s.bytes, st.Size)
		if s.hash && s.restorable() && !s.capped && s.bytes <= maxHashBytes {
			sum, err := hashFile(h, st.Size)
			if err != nil {
				s.notRestorable("%s could not be read in full: %v", label, err)
			}
			rec.Hash = sum
		}
	case unix.S_IFLNK:
		target, err := readLink(dir, name)
		if err != nil {
			s.notRestorable("the target of the link %s cannot be read: %v", label, err)
		}
		rec.Target = target
	case unix.S_IFDIR:
	default:
		s.notRestorable("%s is a fifo, a socket or a device, which Restore cannot make again", label)
	}
	if !s.capped {
		if len(s.entries) >= maxRecordEntries {
			s.capped = true
		} else {
			s.entries = append(s.entries, rec)
		}
	}
	if kind != unix.S_IFDIR {
		return nil
	}
	if depth >= maxSurveyDepth {
		return problemf(ReasonTooDeep, "%s is nested more than %d folders deep", label, maxSurveyDepth)
	}
	names, more, err := folderNamesUpTo(h, maxSurveyEntries-s.count+1)
	if err != nil {
		return problemf(ReasonMoveFailed, "%s cannot be listed: %v", label, err)
	}
	if more {
		return problemf(ReasonTooLarge, "the item holds more than %d entries", maxSurveyEntries)
	}
	for _, name := range names {
		hint, err := statEntry(h, name)
		if err != nil {
			return problemf(ReasonChanged, "%s changed while it was looked at", relJoin(rel, name))
		}
		switch k := kindOf(&hint); k {
		case unix.S_IFREG, unix.S_IFDIR:
			cfd, cst, err := openEntry(h, name)
			if err != nil {
				return problemf(ReasonChanged, "%s changed while it was looked at: %v", relJoin(rel, name), err)
			}
			if kindOf(&cst) != k || cst.Ino != hint.Ino {
				unix.Close(cfd)
				return problemf(ReasonChanged, "%s changed while it was looked at", relJoin(rel, name))
			}
			p := s.visit(cfd, h, name, &cst, relJoin(rel, name), depth+1)
			unix.Close(cfd)
			if p != nil {
				return p
			}
		default:
			if p := s.visit(-1, h, name, &hint, relJoin(rel, name), depth+1); p != nil {
				return p
			}
		}
	}
	return nil
}

// hasAttributes says whether the open file or folder has any extended
// attribute. Only the size of the list of names is asked for: no name and no
// value is read. A system that cannot say counts as "has", which is the cautious
// answer for the person (they are told attributes are not put back).
func hasAttributes(fd int) bool {
	var n int
	err := eintr(func() (err error) { n, err = unix.Flistxattr(fd, nil); return err })
	switch {
	case err == nil:
		return n > 0
	case errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENOATTR):
		return false
	}
	return true
}

// handedOver is how the hand-over of a moved item went.
type handedOver struct {
	left    int // entries left as they were that are not the person's
	stopped bool
	post    []entryRec // the entries as they stood right after they were given
}

// handOverRecord gives the object behind efd, and everything inside it, to the
// person. An entry is given only when the survey met that very object (its
// device, inode and creation time are in ids), it is owned by root or by the
// person, has one name, is on the item's device and carries no flag that stops
// the change; anything else (a link, a fifo, a socket, a device, an entry put
// there after the survey, a stranger's entry) stays as it was and is counted.
// Giving clears the setuid and setgid bits and the access list (ACL), then
// changes the owner. When the system refuses one of these on one entry (EPERM,
// for example a flag set after the survey), that entry is counted as left and
// the walk goes on.
//
// With record, it describes every entry as it stands right after it was given:
// its kind, size, mode and times. That is the record Restore's early check
// compares with; it is taken on the same descriptor right after the change, so
// that the change itself (which moves the change time) is part of it.
func handOverRecord(efd int, uid, gid uint32, ids map[fileKey]stamp, record bool) (handedOver, error) {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(efd, &st) }); err != nil {
		return handedOver{}, &os.PathError{Op: "fstat", Path: "<item>", Err: err}
	}
	if k := kindOf(&st); k != unix.S_IFREG && k != unix.S_IFDIR {
		return handedOver{}, errors.New("the item is neither a file nor a folder")
	}
	h := &hander{uid: uid, gid: gid, vol: entryVolume("", &st), ids: ids, record: record}
	err := h.walk(efd, &st, "", 0)
	out := handedOver{left: h.left, stopped: h.stopped, post: h.post}
	if err != nil {
		return out, err
	}
	if h.stopped {
		return out, errGiveStopped
	}
	return out, nil
}

type hander struct {
	uid, gid uint32
	vol      uint64
	ids      map[fileKey]stamp
	record   bool
	post     []entryRec
	seen     int
	left     int
	stopped  bool
}

// known says whether the survey met this very object.
func (g *hander) known(st *unix.Stat_t) bool {
	s, ok := g.ids[keyOf(st)]
	return ok && s == stampOf(st)
}

func (g *hander) note(rel string, st *unix.Stat_t, given bool) {
	if !g.record {
		return
	}
	e := recOf(rel, st)
	e.Given = given
	g.post = append(g.post, e)
}

func (g *hander) leave(rel string, st *unix.Stat_t) {
	if st == nil || st.Uid != g.uid || st.Gid != g.gid {
		g.left++
	}
	if st != nil {
		g.note(rel, st, false)
	}
}

func (g *hander) walk(h int, st *unix.Stat_t, rel string, depth int) error {
	kind := kindOf(st)
	if !g.known(st) || entryVolume(rel, st) != g.vol || (kind != unix.S_IFDIR && st.Nlink > 1) ||
		(st.Uid != 0 && st.Uid != g.uid) || entryFlags(st)&(stuckFlags|sfRestricted) != 0 {
		g.leave(rel, st)
		return nil
	}
	if kind == unix.S_IFDIR {
		if depth >= maxSurveyDepth {
			g.stopped = true
			g.leave(rel, st)
			return nil
		}
		names, more, err := folderNamesUpTo(h, maxSurveyEntries-g.seen)
		if err != nil {
			return err
		}
		for _, name := range names {
			if g.seen >= maxSurveyEntries {
				g.stopped = true
			}
			if g.stopped {
				break
			}
			g.seen++
			if err := g.child(h, name, rel, depth); err != nil {
				return err
			}
		}
		if more {
			g.stopped = true
		}
	}
	steps := []struct {
		op string
		do func() error
	}{
		{"fchmod", func() error { return chmodFd(h, uint32(st.Mode)&modeBits&^(unix.S_ISUID|unix.S_ISGID)) }},
		{"acl", func() error { return clearACLFd(h) }},
		{"fchown", func() error { return chownFd(h, g.uid, g.gid) }},
	}
	for _, s := range steps {
		if err := eintr(s.do); err != nil {
			if errors.Is(err, unix.EPERM) {
				// The system refuses this entry (a flag, for example): it is left
				// as it now stands, and the rest goes on.
				var now unix.Stat_t
				if eintr(func() error { return unix.Fstat(h, &now) }) == nil {
					g.leave(rel, &now)
				} else {
					g.leave(rel, nil)
				}
				return nil
			}
			return &os.PathError{Op: s.op, Path: relOrItem(rel), Err: err}
		}
	}
	var after unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(h, &after) }); err != nil {
		return &os.PathError{Op: "fstat", Path: relOrItem(rel), Err: err}
	}
	g.note(rel, &after, true)
	return nil
}

func relOrItem(rel string) string {
	if rel == "" {
		return "the item"
	}
	return rel
}

func (g *hander) child(h int, name, rel string, depth int) error {
	crel := relJoin(rel, name)
	hint, err := statEntry(h, name)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			g.left++
		}
		return nil
	}
	if k := kindOf(&hint); k != unix.S_IFREG && k != unix.S_IFDIR {
		g.leave(crel, &hint)
		return nil
	}
	afterEntryStat(name)
	cfd, cst, err := openEntry(h, name)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			g.left++
		}
		return nil
	}
	defer unix.Close(cfd)
	if k := kindOf(&cst); k != unix.S_IFREG && k != unix.S_IFDIR {
		g.leave(crel, &cst)
		return nil
	}
	afterEntryOpen(name)
	return g.walk(cfd, &cst, crel, depth+1)
}

// The early check of a moved item against the record of its hand-over. It
// changes nothing and is not what Restore's safety rests on (that is the copy
// with its hashes, build.go): it refuses early, with a clear message, an item
// the person visibly changed.

// differ is the first difference between an item in the person's Trash and its
// record.
type differ struct{ what string }

func (d *differ) Error() string { return d.what }

type earlyWalk struct {
	post   map[string]entryRec
	seen   map[string]bool
	kids   map[string][]string // the recorded entries directly inside each folder
	budget int
	vol    uint64
}

func sameTimes(a entryRec, st *unix.Stat_t) bool {
	return a.CSec == int64(st.Ctim.Sec) && a.CNsec == int64(st.Ctim.Nsec) &&
		a.MSec == int64(st.Mtim.Sec) && a.MNsec == int64(st.Mtim.Nsec)
}

// check compares one entry, as it stands, with the record. A folder's times are
// compared after its entries (checkTimes), so that the difference named is the
// entry that changed, not the folder that holds it.
func (w *earlyWalk) check(rel string, st *unix.Stat_t) error {
	label := relOrItem(rel)
	want, ok := w.post[rel]
	if !ok {
		return &differ{fmt.Sprintf("%s was added", label)}
	}
	got := recOf(rel, st)
	switch {
	case got.Kind != want.Kind:
		return &differ{fmt.Sprintf("%s is not the kind of entry it was (it was %s, it is %s)", label, kindName(want.Kind), kindName(got.Kind))}
	case got.Size != want.Size:
		return &differ{fmt.Sprintf("%s changed in size", label)}
	case got.Mode != want.Mode:
		return &differ{fmt.Sprintf("%s changed in mode", label)}
	case want.Kind != wordDir && !sameTimes(want, st):
		return &differ{fmt.Sprintf("%s was changed after it was handed over", label)}
	case want.Kind != wordDir && st.Nlink > 1:
		return &differ{fmt.Sprintf("%s has more than one name now", label)}
	case entryVolume(rel, st) != w.vol:
		return &differ{fmt.Sprintf("%s is on another device", label)}
	}
	return nil
}

func kindName(w string) string {
	switch w {
	case wordFile:
		return "a file"
	case wordDir:
		return "a folder"
	case wordLink:
		return "a link"
	}
	return "something else"
}

func (w *earlyWalk) visit(h int, st *unix.Stat_t, rel string, depth int) error {
	w.budget--
	if w.budget < 0 {
		return &differ{"the item holds more entries than it did"}
	}
	if err := w.check(rel, st); err != nil {
		return err
	}
	w.seen[rel] = true
	if kindOf(st) != unix.S_IFDIR {
		return nil
	}
	if depth >= maxSurveyDepth {
		return &differ{"the item is nested deeper than it was"}
	}
	names, more, err := folderNamesUpTo(h, w.budget+1)
	if err != nil {
		return err
	}
	if more {
		return &differ{"the item holds more entries than it did"}
	}
	for _, name := range names {
		if err := w.child(h, name, rel, depth); err != nil {
			return err
		}
	}
	for _, k := range w.kids[rel] {
		if !w.seen[k] {
			return &differ{fmt.Sprintf("%s was removed", k)}
		}
	}
	// The folder itself, once its entries are known to be as they were: a
	// change of its times with no entry to name is a difference too.
	var fresh unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(h, &fresh) }); err != nil {
		return &os.PathError{Op: "fstat", Path: relOrItem(rel), Err: err}
	}
	if want, ok := w.post[rel]; ok && !sameTimes(want, &fresh) {
		return &differ{fmt.Sprintf("%s was changed after it was handed over", relOrItem(rel))}
	}
	return nil
}

func (w *earlyWalk) child(h int, name, rel string, depth int) error {
	crel := relJoin(rel, name)
	hint, err := statEntry(h, name)
	if err != nil {
		return &differ{fmt.Sprintf("%s changed while it was looked at", crel)}
	}
	switch k := kindOf(&hint); k {
	case unix.S_IFREG, unix.S_IFDIR:
		cfd, cst, err := openEntry(h, name)
		if err != nil {
			return &differ{fmt.Sprintf("%s changed while it was looked at", crel)}
		}
		defer unix.Close(cfd)
		if kindOf(&cst) != k || cst.Ino != hint.Ino {
			return &differ{fmt.Sprintf("%s changed while it was looked at", crel)}
		}
		return w.visit(cfd, &cst, crel, depth+1)
	default:
		return w.visit(-1, &hint, crel, depth+1)
	}
}

// earlyCheck compares the item open as efd with the record of its hand-over,
// entry by entry: an entry added, removed, replaced by another kind, changed in
// size, mode or time, given a second name or put on another device is a
// *differ. It changes nothing.
func earlyCheck(efd int, post []entryRec) error {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(efd, &st) }); err != nil {
		return &os.PathError{Op: "fstat", Path: "<item>", Err: err}
	}
	w := &earlyWalk{post: map[string]entryRec{}, seen: map[string]bool{}, kids: childrenOf(post),
		budget: len(post) + 1, vol: entryVolume("", &st)}
	for _, e := range post {
		w.post[e.Path] = e
	}
	if err := w.visit(efd, &st, "", 0); err != nil {
		return err
	}
	for p := range w.post {
		if !w.seen[p] {
			return &differ{fmt.Sprintf("%s was removed", relOrItem(p))}
		}
	}
	return nil
}

// childrenOf lists, for each folder of a record, the recorded entries directly
// inside it.
func childrenOf(entries []entryRec) map[string][]string {
	kids := map[string][]string{}
	for _, e := range entries {
		if e.Path == "" {
			continue
		}
		parent := ""
		if i := strings.LastIndexByte(e.Path, '/'); i >= 0 {
			parent = e.Path[:i]
		}
		kids[parent] = append(kids[parent], e.Path)
	}
	return kids
}

// addSize adds two file sizes. The sum stops at the largest number: two sparse
// files can be large enough to turn it negative and pass the bound.
func addSize(sum, n int64) int64 {
	const largest = int64(^uint64(0) >> 1)
	if n > largest-sum {
		return largest
	}
	return sum + n
}
