package apps

import (
	"context"
	"errors"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Subject is the person an index is read for when the engine runs as root. The
// engine's own home and user id are never the person's: ~/Applications, "owned
// by the user" and "the folder the user can write" all come from the Subject.
// Package apps cannot import package root, which imports it, so it has this
// small type of its own.
type Subject struct {
	// Home is the person's home folder as the file system has it: absolute,
	// clean and with its links resolved.
	Home string
	// UID is the person's user id, never 0.
	UID uint32
	// GIDs are the groups the person is in, the primary one included; at least
	// the primary group is required. They
	// decide whether a folder with write access for its group is writable.
	GIDs []uint32
}

func (s Subject) check() error {
	switch {
	case s.UID == 0:
		return errors.New("apps: the person is not a user")
	case len(s.GIDs) == 0:
		return errors.New("apps: the person's groups are not known (at least the primary group is needed)")
	case !filepath.IsAbs(s.Home) || filepath.Clean(s.Home) != s.Home:
		return errors.New("apps: the person's home folder is not a clean absolute path")
	}
	return nil
}

// BuildAsRoot builds the index for an engine that runs as root, for the person
// named by s. The running programs that count as installed ids are those of
// every user, as for BuildForEveryone. OwnedByUser and ParentWritable say what
// the person could do, not what root could: a bundle owned by root is not the
// person's, and a folder is the person's to write only by its mode bits for
// the person's user id and groups (a folder with an access list is not the person's to write).
func BuildAsRoot(ctx context.Context, s Subject) (*Index, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	roots, err := RootsFor(s.Home)
	if err != nil {
		return nil, err
	}
	s.GIDs = append([]uint32(nil), s.GIDs...)
	return buildFor(ctx, roots, runningIDsAll, &s)
}

// uid is the user id that ownership is measured against.
func (b *builder) uid() uint32 {
	if b.subject != nil {
		return b.subject.UID
	}
	return currentUID()
}

// writable says whether the person can write the folder.
func (b *builder) writable(dir string) bool {
	if b.subject == nil {
		return parentWritable(dir)
	}
	var st unix.Stat_t
	if err := unix.Stat(dir, &st); err != nil {
		return false
	}
	// A folder with an access list counts as not writable for the person, in
	// either direction: root then offers the app, so it cannot fall between
	// the two engines (the person's engine asks access(2), which honours the
	// list; this one reads mode bits). A list that cannot be read counts as one.
	if acl, err := folderHasACL(dir); err != nil || acl {
		return false
	}
	switch {
	case st.Uid == b.subject.UID:
		return st.Mode&0o200 != 0
	case b.inGroup(st.Gid):
		return st.Mode&0o020 != 0
	}
	return st.Mode&0o002 != 0
}

func (b *builder) inGroup(gid uint32) bool {
	for _, g := range b.subject.GIDs {
		if g == gid {
			return true
		}
	}
	return false
}
