// Package access answers two questions about the machine: whether the app has
// Full Disk Access, and whether each folder the system keeps behind it can be
// read. `preen doctor` and `preen serve` give the same answers because both
// ask here. A Prober holds every call that touches the machine, so tests
// replace it and never look at the real one.
package access

import (
	"errors"
	"io"
	"os"
	"strings"
	"syscall"

	"gitlab.com/koushamad/preen/core/paths"
)

// Full Disk Access answers.
const (
	FDAGranted = "granted"
	FDADenied  = "denied"
	FDAUnknown = "unknown"
)

// Location answers.
const (
	LocReadable    = "readable"
	LocNotReadable = "not readable"
	LocNotPresent  = "not present"
)

// Location is a folder the system keeps behind Full Disk Access that a rule
// reads. ID is the id of the catalogue group that reads it.
type Location struct {
	ID   string
	Path string
}

// Key is the ID with underscores, as `preen doctor --json` names it.
func (l Location) Key() string { return strings.ReplaceAll(l.ID, "-", "_") }

// Locations are the folders checked, in the order they are reported.
var Locations = []Location{
	{"trash", "~/.Trash"},
	{"mail-downloads", "~/Library/Containers/com.apple.mail/Data/Library/Mail Downloads"},
	{"ios-backups", "~/Library/Application Support/MobileSync/Backup"},
}

// LocationState is the answer for one location.
type LocationState struct {
	Location Location
	State    string
}

// Status is the answer of one check.
type Status struct {
	FullDiskAccess string
	Locations      []LocationState
}

// Prober holds the calls that touch the machine.
type Prober struct {
	// FDA reports FDAGranted, FDADenied or FDAUnknown.
	FDA func() string
	// Location reports LocReadable, LocNotReadable or LocNotPresent for a
	// folder, by opening it for listing.
	Location func(path string) string
	// Expand turns a "~/..." path into an absolute one.
	Expand func(string) (string, error)
}

// Real is the Prober that looks at this machine.
func Real() Prober {
	return Prober{FDA: ProbeFDA, Location: ProbeLocation, Expand: paths.Expand}
}

// Check asks about Full Disk Access and every location. A location whose path
// cannot be expanded is reported as not readable.
func (p Prober) Check() Status {
	st := Status{FullDiskAccess: p.FDA()}
	for _, l := range Locations {
		state := LocNotReadable
		if path, err := p.Expand(l.Path); err == nil {
			state = p.Location(path)
		}
		st.Locations = append(st.Locations, LocationState{l, state})
	}
	return st
}

// fdaProbes are places in the home that macOS opens only with Full Disk
// Access. The first that is there decides. One place is not enough: on macOS
// 27 the person's own TCC database is not at this path any more (found on the
// reference Mac, where the probe answered "unknown" although access was given),
// and a Mac need not have Safari or Mail data. None of them is Desktop,
// Documents or Downloads, which raise their own prompts, and nothing in them
// is read: a file is opened and closed, a folder is asked for one name.
var fdaProbes = []struct {
	path string
	dir  bool
}{
	{"~/Library/Application Support/com.apple.TCC/TCC.db", false},
	{"~/Library/Safari", true},
	{"~/Library/Mail", true},
	{"~/Library/Messages", true},
	{"~/Library/Cookies", true},
}

// ProbeFDA says whether the system lets this process into the places that
// need Full Disk Access: granted when one of them opens, denied when the
// system refuses one and none opens, unknown when none of them is there.
func ProbeFDA() string {
	refused := false
	for _, c := range fdaProbes {
		p, err := paths.Expand(c.path)
		if err != nil {
			continue
		}
		switch err := tryOpen(p, c.dir); {
		case err == nil:
			return FDAGranted
		case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EPERM):
			refused = true
		}
	}
	if refused {
		return FDADenied
	}
	return FDAUnknown
}

// tryOpen opens a file, or asks a folder for one name, and closes it at once.
func tryOpen(path string, dir bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if dir {
		if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
	}
	return nil
}

// ProbeLocation opens a folder for listing and closes it at once. It never
// reads a file.
func ProbeLocation(path string) string {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return LocNotPresent
		}
		return LocNotReadable
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return LocNotReadable
	}
	return LocReadable
}
