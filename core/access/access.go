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

// ProbeFDA opens the TCC database for reading and closes it at once. The
// system refuses the open without Full Disk Access. It does not touch Desktop,
// Documents or Downloads, which raise their own prompts.
func ProbeFDA() string {
	p, err := paths.Expand("~/Library/Application Support/com.apple.TCC/TCC.db")
	if err != nil {
		return FDAUnknown
	}
	f, err := os.Open(p)
	switch {
	case err == nil:
		f.Close()
		return FDAGranted
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EPERM):
		return FDADenied
	}
	return FDAUnknown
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
