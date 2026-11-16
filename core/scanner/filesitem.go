package scanner

import (
	"context"
	"time"
)

// The Files module (design part 7). Its items come from the file walk of
// files.go and not from catalogue entries. These are its names.
const (
	// FilesModule is the module id; GroupLargeOld and the rule below are the
	// group and the rule of the large and old files.
	FilesModule   = "files"
	GroupLargeOld = "large-old"
	RuleLargeOld  = "files.large-old"
)

// Sources of the last-opened date of a Files item.
const (
	LastOpenedSpotlight = "spotlight"
	LastOpenedModified  = "modified"
)

// Values of FilesFields.SharesBlocks.
const (
	SharesNone = "none"
	SharesSome = "some"
	SharesAll  = "all"
)

// Values of FilesFields.Synced.
const (
	SyncedICloud       = "icloud"
	SyncedFileProvider = "file-provider"
)

// FilesFields are the fields of an item that only the Files module sets.
type FilesFields struct {
	// Kind is the kind shown on a row, from the ending of the name (video,
	// audio, image, archive, disk-image, installer, document, app, library,
	// vm, package or other). Content is never read for it. Package is true for
	// a folder that Finder shows as one file.
	Kind    string
	Package bool
	// LastUsedSource says where Item.LastUsed comes from: spotlight, or
	// modified when Spotlight has no date (and always for a package, which has
	// the newest modification inside it).
	LastUsedSource string
	// Added is the date added to its folder, Modified the modification time (for
	// a package the newest one inside). Newest is the newest of the modification
	// time, the creation time and the date added, for a package also of
	// everything inside it. The recent rule reads it.
	Added, Modified, Newest time.Time
	// SharesBlocks is none, some or all (empty when the system did not say).
	SharesBlocks string
	// HardLinks counts the other names the file has.
	HardLinks int
	// Synced is empty, icloud or file-provider: the item lies in a sync root,
	// so removing it reaches the cloud and every other device.
	Synced string
	// Recent is set when something changed within RecentDays of the scan. The
	// plan and the executor ask again with the clock of their own.
	Recent     bool
	RecentDays int
	// OpenBy names the app that has the item open (a file inside it, for a
	// package). OpenUnknown is set when the open files could not be read in
	// full, so nobody can say.
	OpenBy      string
	OpenUnknown bool
	// Elsewhere is the module that offers this path in the same session; the
	// item is shown and cannot be removed here.
	Elsewhere string
	// Frees is what removing the item alone gives back at once, FreesKnown
	// whether that is known. FreesSolo is the same figure for the file as if
	// it had no other hard links: totals need it when every name is removed.
	Frees, FreesSolo           int64
	FreesKnown, FreesSoloKnown bool
	// CloneID names the clone family of a file that may share blocks, and
	// CloneRefs how many files share it (0 when not known).
	CloneID   uint64
	CloneRefs uint32
}

// IsFiles reports whether the item belongs to the Files module.
func IsFiles(it Item) bool { return it.Module == FilesModule }

// Bounds of the options of a Files scan (design part 7 sections 3 and 5).
//
// Sizes are decimal, as Finder and every size this program prints are: 50 MB is
// 50,000,000 bytes.
const (
	DefaultMinSize    = 50_000_000
	MinMinSize        = 10_000_000
	MaxMinSize        = 100_000_000_000
	DefaultRecentDays = 7
	MinRecentDays     = 1
	MaxRecentDays     = 90
)

// ScanOptions are the options of one scan beyond its modules. The zero value
// asks for the defaults.
type ScanOptions struct {
	Files FilesOptions
}

// FilesOptions are the options of the Files module. A zero field means its
// default: the home folder, 50 MB, 7 days.
type FilesOptions struct {
	// Folder is the folder picked: absolute and clean. The engine vets it with
	// records.CheckFilesFolder, and the scan looks at it again.
	Folder string
	// MinSize is the least size on disk of a large file, in bytes.
	MinSize int64
	// RecentDays is the window of the recent rule, in days.
	RecentDays int
}

// minSizeFloor is the least a scan may ask for. A variable so that a test can
// use small files.
var minSizeFloor int64 = MinMinSize

// withDefaults fills the zero fields and checks the ranges.
func (o FilesOptions) withDefaults() (FilesOptions, error) {
	if o.MinSize == 0 {
		o.MinSize = DefaultMinSize
	}
	if o.RecentDays == 0 {
		o.RecentDays = DefaultRecentDays
	}
	if o.MinSize < minSizeFloor || o.MinSize > MaxMinSize {
		return o, errFilesOption("the least size is from 10 MB to 100 GB")
	}
	if o.RecentDays < MinRecentDays || o.RecentDays > MaxRecentDays {
		return o, errFilesOption("the recent window is from 1 to 90 days")
	}
	return o, nil
}

// OpenTarget is one item whose open state is asked for. Dev and Ino are its
// identity; a Tree (a package) is open when any file inside it is. Paths are
// the item's path in both of its forms, with the home as the scan wrote it and
// with its links resolved, because a process reports the real path.
type OpenTarget struct {
	Paths    []string
	Dev, Ino uint64
	Tree     bool
}

// OpenState is the answer for one target: the app that has it open, or
// Unknown when the open files of the person's processes could not be read in
// full. A target nobody holds has neither.
type OpenState struct {
	By      string
	Unknown bool
}

// OpenLookup answers, from one look at the open files of the person's own
// processes, which targets are open. It returns one state per target, in
// order. A look that fails gives every target Unknown.
type OpenLookup func(ctx context.Context, targets []OpenTarget) []OpenState
