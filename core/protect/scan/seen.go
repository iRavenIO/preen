package scan

import (
	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// Seen says which object the scan looked at: enough to know it again, not to
// judge it. The zero value names no object.
type Seen struct {
	Dev, Ino            uint64
	Type                uint32 // mode & S_IFMT
	BirthSec, BirthNsec int64
	// The size and the time of change, of a file only: a folder stays the same
	// one when something in it changes.
	Size                int64
	MtimeSec, MtimeNsec int64
}

// SeenOf makes a Seen from what the system says about an object.
func SeenOf(st *unix.Stat_t) Seen {
	v := Seen{Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT,
		BirthSec: int64(st.Btim.Sec), BirthNsec: int64(st.Btim.Nsec)}
	if v.Type != unix.S_IFDIR {
		v.Size, v.MtimeSec, v.MtimeNsec = st.Size, int64(st.Mtim.Sec), int64(st.Mtim.Nsec)
	}
	return v
}

// seenDir describes an open folder. A folder that cannot be described gives
// the zero value, which no object matches.
func seenDir(d *fsx.Dir) Seen {
	id, err := d.Identity()
	if err != nil {
		return Seen{}
	}
	return Seen{Dev: id.Dev, Ino: id.Ino, Type: id.Type, BirthSec: id.Birth.Unix(), BirthNsec: int64(id.Birth.Nanosecond())}
}
