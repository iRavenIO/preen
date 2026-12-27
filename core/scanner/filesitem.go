package scanner

import (
	"context"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/dupes"
)

// The Files module. Its items come from the file walk of
// files.go and not from catalogue entries. These are its names.
const (
	// FilesModule is the module id; GroupLargeOld and the rule below are the
	// group and the rule of the large and old files.
	FilesModule   = "files"
	GroupLargeOld = "large-old"
	RuleLargeOld  = "files.large-old"
	// GroupDownloads and RuleDownloads are the group and the rule of the top-level
	// entries of ~/Downloads.
	GroupDownloads = "downloads"
	RuleDownloads  = "files.downloads"
	// GroupDuplicates and RuleDuplicates are the group and the rule of the copies
	// of files with equal content.
	GroupDuplicates = "duplicates"
	RuleDuplicates  = "files.duplicates"
	// GroupSimilarPhotos and RuleSimilarPhotos are the group and the rule of the
	// pictures that the window compares.
	GroupSimilarPhotos = "similar-photos"
	RuleSimilarPhotos  = "files.similar-photos"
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
	// SyncedUnknown: whether the item is in a sync root could not be read, so it
	// is treated as synced (never-auto).
	SyncedUnknown = "unknown"
)

// Values of FilesFields.Locked.
const (
	// LockedFlag: the file or package has the locked flag (uchg or schg).
	LockedFlag = "locked"
	// LockedOwner: another user owns it.
	LockedOwner = "other-owner"
)

// FilesFields are the fields of an item that only the Files module sets.
type FilesFields struct {
	// Node marks an item of the tree of folder sizes. NodeEntries is the number
	// of files and folders the plan found in it, itself included.
	Node        bool
	NodeEntries int64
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
	// Synced is empty, icloud, file-provider or unknown: the item lies in a sync
	// root, so removing it reaches the cloud and every other device. Unknown
	// means it could not be read, and counts as synced.
	Synced string
	// Locked is empty, locked or other-owner: such an item is listed and cannot
	// be selected, because moving it to the Trash would fail or need rights Preen
	// does not use.
	Locked string
	// Recent is set when something changed within RecentDays of the scan. The
	// plan and the executor ask again with the clock of their own.
	Recent     bool
	RecentDays int
	// OpenBy names the app that has the item open (a file inside it, for a
	// package). OpenUnknown is set when the open files could not be read in
	// full, so nobody can say.
	OpenBy      string
	OpenUnknown bool
	// Elsewhere is the module that offers this path, in the same session or by
	// the catalogue's claim; the item is shown and cannot be removed here.
	// ElsewhereInside says it is not the path itself but an item of that module
	// inside this package that makes it so.
	Elsewhere       string
	ElsewhereInside bool
	// Frees is what removing the item alone gives back at once, FreesKnown
	// whether that is known. FreesSolo is the same figure for the file as if
	// it had no other hard links: totals need it when every name is removed.
	Frees, FreesSolo           int64
	FreesKnown, FreesSoloKnown bool
	// CloneID names the clone family of a file that may share blocks, and
	// CloneRefs how many files share it (0 when not known).
	// It is 0 today: the scan does not ask the system for the number.
	CloneID   uint64
	CloneRefs uint32
	// Source is set for a Downloads item only: the app named in the quarantine
	// attribute of the entry (AirDrop for the system's sharing agent), or Other
	// when it has none. It is text from a file: it is shown and compared, and
	// never used as a path or a command.
	Source string
	// Folder is set for a Downloads item that is a plain folder (an unpacked
	// download). It is measured and removed as one item, as a package is, so
	// Package is true for it as well.
	Folder bool
	// AlsoIn lists the other groups of the module whose list also shows this
	// item, which is one item with one id: a Downloads entry at least as large
	// as the least size of the scan is also in large-old.
	AlsoIn []string
	// DupGroup is the opaque id of the group of equal files this item is a copy
	// of, and DupKeep marks the one copy of each group that is suggested to stay. Both are empty and false for an item that is
	// in no group. The id changes with every scan.
	DupGroup string
	DupKeep  bool
	// FileID, Shot and Live are set for a picture of Similar photos. FileID
	// names the file that was listed. Shot is the id a RAW file shares with its
	// JPEG or HEIC, new with every scan. Live says a .mov of the same name lies
	// beside the picture.
	FileID *FileID
	Shot   string
	Live   bool
}

// LockedWhy says why an item cannot be moved to the Trash by this user from what
// lstat saw: it has the locked flag (uchg, schg), or another user owns it. It
// returns "" when neither holds. uid is the user the program runs for.
func LockedWhy(flags uint32, owner, uid uint32) string {
	if flags&(unix.UF_IMMUTABLE|unix.SF_IMMUTABLE) != 0 {
		return LockedFlag
	}
	if owner != uid {
		return LockedOwner
	}
	return ""
}

// IsFiles reports whether the item belongs to the Files module.
func IsFiles(it Item) bool { return it.Module == FilesModule }

// Bounds of the options of a Files scan.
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
	// Duplicates asks for the duplicate scan, which reads file contents. It is off by default and the Overview never sets it.
	Duplicates bool
	// DupProgress, when set, is called after every block the duplicate scan reads,
	// with the bytes read and an upper bound of the bytes left.
	DupProgress func(dupes.Progress)
	// Images asks for the pictures of the folder, for Similar photos. No picture
	// is read. It is not asked together with Duplicates.
	Images bool
}

// ImagesAlone says why the two scans are not asked together.
const ImagesAlone = "duplicates and images are two scans: ask for one"

// defaultMinSize is the least size when a scan names none. A variable so that a
// test of the step mode, which takes no options, can use small files.
var defaultMinSize int64 = DefaultMinSize

// minSizeFloor is the least a scan may ask for. A variable so that a test can
// use small files.
var minSizeFloor int64 = MinMinSize

// withDefaults fills the zero fields and checks the ranges.
func (o FilesOptions) withDefaults() (FilesOptions, error) {
	if o.MinSize == 0 {
		o.MinSize = defaultMinSize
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
	if o.Images && o.Duplicates {
		return o, errFilesOption("%s", ImagesAlone)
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
	// Why says, with Unknown, what could not be read and which programs refused.
	Why string
}

// OpenLookup answers, from one look at the open files of the person's own
// processes, which targets are open. It returns one state per target, in
// order. A look that fails gives every target Unknown.
type OpenLookup func(ctx context.Context, targets []OpenTarget) []OpenState
