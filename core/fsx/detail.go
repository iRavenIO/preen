package fsx

import (
	"fmt"
	"os"
	"sort"
	"time"

	"golang.org/x/sys/unix"
)

// Extended common attributes, returned in the fork field of the call when
// FSOPT_ATTR_CMN_EXTENDED is set (sys/attr.h). They are not in x/sys.
const (
	attrCmnextPrivateSize = 0x00000008
	attrCmnextCloneID     = 0x00000100
	attrCmnextExtFlags    = 0x00000200
)

// Extended flags (ATTR_CMNEXT_EXT_FLAGS, sys/stat.h).
const (
	efMayShareBlocks  = 0x00000001
	efIsSyncRoot      = 0x00000004
	efIsSparse        = 0x00000010
	efSharesAllBlocks = 0x00000040
)

// detailSpec is the base request plus the flags, the date added and the
// extended attributes. Research part 7 section 5.2: on APFS the system
// returns every one of them for every entry, folders and links included.
var detailSpec = spec{
	common:   reqCommon | unix.ATTR_CMN_FLAGS | unix.ATTR_CMN_ADDEDTIME,
	file:     reqFile,
	fork:     attrCmnextPrivateSize | attrCmnextCloneID | attrCmnextExtFlags,
	extended: true,
}

// extra holds the optional attributes of one record. A have flag is false when
// the system did not return the attribute for that entry.
type extra struct {
	flags       uint32
	haveFlags   bool
	added       time.Time // zero when not returned
	private     int64
	havePrivate bool
	cloneID     uint64
	haveClone   bool
	extFlags    uint64
	haveExt     bool
}

// Sharing says whether a file may share disk blocks with another file.
type Sharing int

const (
	// SharesUnknown: the system did not return the extended flags.
	SharesUnknown Sharing = iota
	// SharesNone: the flags were returned and the file may share no blocks.
	SharesNone
	// SharesSome: the file may share blocks with another file (a clone that
	// was changed, or the origin of one).
	SharesSome
	// SharesAll: the file shares all its blocks with another file: a full
	// clone, or the file a full clone was made from.
	SharesAll
)

// Detail is one entry of a folder with the optional attributes. Name, Type, Dev,
// Ino and Mtime are always set for a readable entry.
type Detail struct {
	Name  string
	Type  uint32 // S_IFDIR, S_IFREG, S_IFLNK, or S_IFMT for any other kind
	Dev   uint64
	Ino   uint64
	Mtime time.Time
	// Nlink, Alloc and Size are set for a file or link when HaveFile is true.
	// Alloc is the allocated size, Size the data length.
	Nlink    uint32
	Alloc    int64
	Size     int64
	HaveFile bool

	Flags       uint32 // BSD flags, including SF_DATALESS; valid when HaveFlags
	HaveFlags   bool
	Added       time.Time // date added to its folder; zero when not returned
	Private     int64     // ATTR_CMNEXT_PRIVATESIZE; valid when HavePrivate
	HavePrivate bool
	CloneID     uint64 // valid when HaveClone
	HaveClone   bool
	ExtFlags    uint64 // ATTR_CMNEXT_EXT_FLAGS; valid when HaveExt
	HaveExt     bool

	// Unreadable is true when the system could not read the entry's attributes
	// (only Name is set), or its record could not be trusted.
	Unreadable bool
}

// Dataless reports that the file is kept in the cloud only (SF_DATALESS). The
// walk sees it at no cost. An entry whose flags were not returned is not
// called dataless: callers that must be sure check HaveFlags.
func (d Detail) Dataless() bool { return d.HaveFlags && d.Flags&unix.SF_DATALESS != 0 }

// SyncRoot reports that the folder is the root of an iCloud or File Provider
// sync folder (EF_IS_SYNC_ROOT).
func (d Detail) SyncRoot() bool { return d.HaveExt && d.ExtFlags&efIsSyncRoot != 0 }

// Sparse reports that the file has at least one sparse region.
func (d Detail) Sparse() bool { return d.HaveExt && d.ExtFlags&efIsSparse != 0 }

// SharesBlocks says whether the file may share blocks with another file. It
// is SharesUnknown when the extended flags were not returned.
func (d Detail) SharesBlocks() Sharing {
	if !d.HaveExt {
		return SharesUnknown
	}
	if d.ExtFlags&efMayShareBlocks == 0 {
		return SharesNone
	}
	if d.ExtFlags&efSharesAllBlocks != 0 {
		return SharesAll
	}
	return SharesSome
}

// Frees is what removing this file alone gives back at once (design part 7
// section 4), and whether that is known. In this order:
//
//   - not a regular file, a file with other hard links, or a dataless file:
//     0, known (the private size ignores hard links, and a dataless file holds
//     no space here);
//   - the private size, when the system returned it, known (it also covers a
//     file held by a local snapshot);
//   - the allocated size, when the extended flags were returned and the file
//     may share no blocks, known;
//   - otherwise unknown: the caller must not show a figure.
func (d Detail) Frees() (n int64, known bool) {
	if d.Type != unix.S_IFREG {
		return 0, true
	}
	if d.Dataless() {
		return 0, true
	}
	if !d.HaveFile {
		return 0, false
	}
	if d.Nlink > 1 {
		return 0, true
	}
	if d.HavePrivate {
		return d.Private, true
	}
	if d.SharesBlocks() == SharesNone {
		return d.Alloc, true
	}
	return 0, false
}

func detailOf(r rec) Detail {
	return Detail{
		Name: r.name, Type: r.mode, Dev: r.dev, Ino: r.ino, Mtime: r.mtime,
		Nlink: r.nlink, Alloc: r.alloc, Size: r.size, HaveFile: r.haveFile,
		Flags: r.flags, HaveFlags: r.haveFlags, Added: r.added,
		Private: r.private, HavePrivate: r.havePrivate,
		CloneID: r.cloneID, HaveClone: r.haveClone,
		ExtFlags: r.extFlags, HaveExt: r.haveExt,
	}
}

// ListDetail lists the folder with the type, identity, dates, sizes and the
// optional attributes of every entry, sorted by name, without "." and "..".
// It reads through the handle with one getattrlistbulk call per batch and
// never follows a link. An entry whose attributes could not be read is returned
// with Unreadable set so that the caller can mark its folder partial; a batch
// that cannot be followed at all is an error.
func (d *Dir) ListDetail() ([]Detail, error) {
	fd, err := d.reopen()
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	buf := make([]byte, 128<<10)
	var out []Detail
	for {
		n, err := bulkCallSpec(fd, buf, detailSpec)
		if err != nil {
			return nil, &os.PathError{Op: "getattrlistbulk", Path: "<dir>", Err: err}
		}
		if n == 0 {
			break
		}
		b := buf
		for i := 0; i < n; i++ {
			r, length, ok := parseRecordSpec(b, detailSpec)
			if length == 0 || (!ok && r.name == "") {
				return nil, fmt.Errorf("fsx: a directory record cannot be read")
			}
			b = b[length:]
			if r.name == "." || r.name == ".." {
				continue
			}
			if !ok || r.errno != 0 {
				out = append(out, Detail{Name: r.name, Unreadable: true})
				continue
			}
			out = append(out, detailOf(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
