// A read-only look at an item before it is deleted, made through handles with
// the same rules as RemoveItem: nothing is followed, nothing is changed.
package fsx

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ErrNotRemovable means the person could not remove every entry of the item.
// Nothing was touched; the message names the first entry that stands in the
// way.
var ErrNotRemovable = errors.New("fsx: some entries cannot be removed by the person")

// maxRemovableEntries is the most entries an item may hold, itself included,
// for the walk to pass. A bigger item is not checked to its end, so it is not
// removable. maxRemovableDepth is the deepest folder it may hold. Tests lower
// both.
var (
	maxRemovableEntries int64 = 1_000_000
	maxRemovableDepth         = maxDepth
)

// Flags that stand in the way of a removal: user and system immutable,
// user and system append only, the system's restricted flag and the system's
// no-unlink flag.
const blockingFlags = unix.UF_IMMUTABLE | unix.UF_APPEND | unix.SF_IMMUTABLE | unix.SF_APPEND | unix.SF_RESTRICTED | sfNoUnlink

// sfNoUnlink is SF_NOUNLINK, which the unix package does not name.
const sfNoUnlink = 0x100000

// entryOwner and entryFlags say who owns an entry and which file flags it
// carries. Tests replace them to stand in for an entry owned by root or
// marked immutable, which a test running as a person cannot make.
var (
	entryOwner = func(st *unix.Stat_t) uint32 { return st.Uid }
	entryFlags = func(st *unix.Stat_t) uint32 { return st.Flags }
)

// entryACL says whether the entry called name below the folder open as dirfd
// carries an access control list. The entry is looked at as it is, a link is
// not followed; "." names the folder itself. An error means "unknown", which
// counts as not removable. Tests replace it to stand in for an entry with an
// ACL that cannot be made by hand, or for a failed read.
var entryACL = hasACL

// parentAccess says whether the effective user can write to and search the
// folder open as dirfd. Tests replace it to stand in for a folder the person
// has no access to.
var parentAccess = func(dirfd int) error {
	return eintr(func() error { return unix.Faccessat(dirfd, ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS) })
}

// hasACL reads ATTR_CMN_EXTENDED_SECURITY through getattrlistat without
// following a link. The attribute comes back only for an entry that has an
// ACL, and the set of attributes returned says whether it did.
func hasACL(dirfd int, name string) (bool, error) {
	const (
		fsoptNoFollow = 0x1
		cmnReturned   = 0x80000000 // ATTR_CMN_RETURNED_ATTRS
		cmnExtended   = 0x400000   // ATTR_CMN_EXTENDED_SECURITY
	)
	p, err := unix.BytePtrFromString(name)
	if err != nil {
		return false, err
	}
	al := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: cmnReturned | cmnExtended}
	// Length, the returned attribute set, then the reference and the data.
	var buf [8192]byte
	err = eintr(func() error {
		_, _, e := unix.Syscall6(unix.SYS_GETATTRLISTAT, uintptr(dirfd), uintptr(unsafe.Pointer(p)),
			uintptr(unsafe.Pointer(&al)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), fsoptNoFollow)
		if e != 0 {
			return e
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	// buf[0:4] is the length; buf[4:24] is the returned set, commonattr first.
	got := *(*uint32)(unsafe.Pointer(&buf[4]))
	return got&cmnExtended != 0, nil
}

// CheckRemovable walks the item called name inside d, read only, and says
// whether the person with user id uid can remove every entry of it:
//
//   - every folder is owned by the person and has the owner's write and
//     search bits;
//   - no entry carries an immutable, append only, restricted or no-unlink flag;
//   - in a folder with the sticky bit, every entry is owned by the person;
//   - no entry is on another device, and none is refused by refuse;
//   - no entry carries an access control list, and none can be asked: an ACL
//     that cannot be read counts as one;
//   - the item has at most 1,000,000 entries, itself included, and
//     no folder lies deeper than the depth limit.
//
// The folder d that holds the item is looked at too, through its handle: the
// effective user must be able to write to and search it, it carries none of
// the flags above and no ACL, and when it is sticky the item is owned by the
// person. Such a failure names "the folder that holds it".
//
// want is the identity recorded when the item was scanned. As in RemoveItem,
// an item that is not that object ends as ErrChanged, a missing one as
// ErrGone and one on another device than d as ErrOtherDevice. A link is looked
// at as a link and never followed. A bad name ends as ErrName, a cancelled
// context as its own error, and a failed first look at d or the item as the
// system's error. Any other failure of the checks is ErrNotRemovable. Nothing
// is removed or changed whatever the answer.
//
// Every error that is not nil means "not removable": callers must fail
// closed, whatever the error is. Messages name an entry by its path relative
// to the item.
//
// A folder is read whole before the entry cap is counted, so a folder with a
// huge number of names is listed before it is refused. ctx is looked at for
// every folder and every 256 entries.
//
// The result is the number of entries seen, the item included, when the item
// passed.
func (d *Dir) CheckRemovable(ctx context.Context, name string, want Identity, uid uint32, refuse func(name string) bool) (int64, error) {
	if err := checkName(name); err != nil {
		return 0, err
	}
	self, err := d.Identity()
	if err != nil {
		return 0, err
	}
	id, st, err := d.Lstat(name)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return 0, ErrGone
		}
		return 0, err
	}
	if !sameIdentity(id, want) {
		return 0, ErrChanged
	}
	if id.Dev != self.Dev {
		return 0, ErrOtherDevice
	}
	c := &remCheck{ctx: ctx, uid: uid, refuse: refuse, dev: self.Dev, entries: 1}
	if err := c.parent(d.fd, &st); err != nil {
		return 0, err
	}
	if refuse != nil && refuse(name) {
		return 0, c.no(name, "is refused")
	}
	if err := c.entry(d.fd, name, &st); err != nil {
		return 0, err
	}
	if id.Type != unix.S_IFDIR {
		return c.entries, nil
	}

	fd, err := openDirAt(d.fd, name)
	if err != nil {
		switch {
		case errors.Is(err, ErrLink), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP):
			return 0, ErrChanged
		case errors.Is(err, unix.ENOENT):
			return 0, ErrGone
		}
		return 0, c.no(name, "cannot be opened: "+errText(err))
	}
	defer unix.Close(fd)
	var got unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &got) }); err != nil || !sameIdentity(identityOf(&got), want) {
		return 0, ErrChanged
	}
	if err := c.folder(fd, name, &got, 1); err != nil {
		return 0, err
	}
	return c.entries, nil
}

type remCheck struct {
	ctx     context.Context
	uid     uint32
	refuse  func(string) bool
	dev     uint64
	entries int64
}

func errText(err error) string {
	var e unix.Errno
	if errors.As(err, &e) {
		return e.Error()
	}
	return err.Error()
}

// no builds the error that says why an entry stands in the way.
func (c *remCheck) no(name, why string) error {
	return fmt.Errorf("%w: %s %s", ErrNotRemovable, name, why)
}

// entry checks what holds for every entry, a folder or not: its flags and
// that it has no ACL. fd and the last part of name say where it is; name is
// for messages only.
func (c *remCheck) entry(fd int, name string, st *unix.Stat_t) error {
	if f := entryFlags(st); f&blockingFlags != 0 {
		return c.no(name, "carries a flag that stops its removal")
	}
	return c.acl(fd, lastPart(name), name)
}

func lastPart(rel string) string {
	for i := len(rel) - 1; i >= 0; i-- {
		if rel[i] == '/' {
			return rel[i+1:]
		}
	}
	return rel
}

func (c *remCheck) acl(fd int, name, shown string) error {
	has, err := entryACL(fd, name)
	if err != nil {
		return c.no(shown, "cannot be asked about its access control list: "+errText(err))
	}
	if has {
		return c.no(shown, "carries an access control list")
	}
	return nil
}

// parent checks the folder that holds the item, open as fd. item describes the
// item in it.
func (c *remCheck) parent(fd int, item *unix.Stat_t) error {
	const who = "the folder that holds it"
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return c.no(who, "cannot be looked at: "+errText(err))
	}
	if err := parentAccess(fd); err != nil {
		return c.no(who, "cannot be written to and searched by the person")
	}
	if entryFlags(&st)&blockingFlags != 0 {
		return c.no(who, "carries a flag that stops a removal in it")
	}
	if uint32(st.Mode)&unix.S_ISVTX != 0 && entryOwner(item) != c.uid {
		return c.no(who, "is sticky and the item is owned by someone else")
	}
	has, err := entryACL(fd, ".")
	if err != nil {
		return c.no(who, "cannot be asked about its access control list: "+errText(err))
	}
	if has {
		return c.no(who, "carries an access control list")
	}
	return nil
}

// folder checks the folder open as fd, which st describes, and everything
// below it. The folder's own name is for messages.
func (c *remCheck) folder(fd int, name string, st *unix.Stat_t, depth int) error {
	if depth > maxRemovableDepth {
		return c.no(name, "is nested too deep")
	}
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if entryOwner(st) != c.uid {
		return c.no(name, "is a folder the person does not own")
	}
	if uint32(st.Mode)&unix.S_IWUSR == 0 || uint32(st.Mode)&unix.S_IXUSR == 0 {
		return c.no(name, "is a folder the owner cannot write to and search")
	}
	sticky := uint32(st.Mode)&unix.S_ISVTX != 0

	// A second handle has its own read position.
	rfd, err := openDirAt(fd, ".")
	if err != nil {
		return c.no(name, "cannot be listed: "+errText(err))
	}
	names, err := readNames(rfd)
	if err != nil {
		return c.no(name, "cannot be listed: "+errText(err))
	}
	for _, n := range names {
		if n == "." || n == ".." {
			continue
		}
		rel := name + "/" + n
		if err := checkName(n); err != nil {
			return c.no(rel, "has a name that cannot be removed")
		}
		if c.entries++; c.entries > maxRemovableEntries {
			return c.no(name, "holds too many entries to check")
		}
		if c.entries%256 == 0 {
			if err := c.ctx.Err(); err != nil {
				return err
			}
		}
		if c.refuse != nil && c.refuse(n) {
			return c.no(rel, "is refused")
		}
		var es unix.Stat_t
		if err := eintr(func() error { return unix.Fstatat(fd, n, &es, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
			if err == unix.ENOENT {
				c.entries-- // gone since the listing: nothing to remove
				continue
			}
			return c.no(rel, "cannot be looked at: "+errText(err))
		}
		if entryDevice(&es) != c.dev {
			return c.no(rel, "is on another device")
		}
		if sticky && entryOwner(&es) != c.uid {
			return c.no(rel, "is owned by someone else in a sticky folder")
		}
		if err := c.entry(fd, rel, &es); err != nil {
			return err
		}
		if uint32(es.Mode)&unix.S_IFMT != unix.S_IFDIR {
			continue
		}
		hook("listed", fd, n)
		sub, err := openDirAt(fd, n)
		if err != nil {
			return c.no(rel, "cannot be opened: "+errText(err))
		}
		var got unix.Stat_t
		if err := eintr(func() error { return unix.Fstat(sub, &got) }); err != nil ||
			got.Ino != es.Ino || uint64(uint32(got.Dev)) != uint64(uint32(es.Dev)) {
			unix.Close(sub)
			return c.no(rel, "changed during the walk")
		}
		err = c.folder(sub, rel, &got, depth+1)
		unix.Close(sub)
		if err != nil {
			return err
		}
	}
	return nil
}
