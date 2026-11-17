//go:build preentest

package apps

import (
	"sync"

	"gitlab.com/koushamad/preen/core/paths"
)

var (
	macosMu   sync.Mutex
	flagsStub func(path string) (uint32, error)
	volStub   func(path string) (VolumeInfo, error)
)

// statFlags is the test stand-in for the file flags. By default no path
// carries a flag; a test build never asks the real disk.
func statFlags(path string) (uint32, error) {
	macosMu.Lock()
	f := flagsStub
	macosMu.Unlock()
	if f == nil {
		return 0, nil
	}
	return f(path)
}

// volumeInfo is the test stand-in for the volume of a path. By default every
// path is on the Data volume, and the system root on the system volume.
func volumeInfo(path string) (VolumeInfo, error) {
	macosMu.Lock()
	f := volStub
	macosMu.Unlock()
	if f == nil {
		if r, err := paths.SystemRoot(); err == nil && (path == r || path == resolved(r)) {
			return VolumeInfo{ID: "system", Mount: "/"}, nil
		}
		return VolumeInfo{ID: "data", Mount: dataVolumePath}, nil
	}
	return f(path)
}

// SetFileFlagsForTest replaces the read of a path's file flags. It exists only
// in test builds. The returned function puts the previous one back.
func SetFileFlagsForTest(f func(path string) (uint32, error)) (restore func()) {
	macosMu.Lock()
	prev := flagsStub
	flagsStub = f
	macosMu.Unlock()
	return func() {
		macosMu.Lock()
		flagsStub = prev
		macosMu.Unlock()
	}
}

// SetVolumeForTest replaces the read of the volume of a path. The system root
// itself is asked for too, so a stub must answer for it. It exists
// only in test builds. The returned function puts the previous one back.
func SetVolumeForTest(f func(path string) (VolumeInfo, error)) (restore func()) {
	macosMu.Lock()
	prev := volStub
	volStub = f
	macosMu.Unlock()
	return func() {
		macosMu.Lock()
		volStub = prev
		macosMu.Unlock()
	}
}

// RestrictedFlagForTest is the flag value a test returns from the file flags
// seam to mark a path as restricted.
const RestrictedFlagForTest = sfRestricted

// fdFacts is the test stand-in for the flags and the volume of an open folder:
// the same seams as the path reads answer, keyed by the folder's path below
// the fake system root.
func fdFacts(_ int, path string) (uint32, VolumeInfo, error) {
	flags, err := statFlags(path)
	if err != nil {
		return 0, VolumeInfo{}, err
	}
	vol, err := volumeInfo(path)
	return flags, vol, err
}

// linkFlags gives the flags a test says the link at path has.
func linkFlags(path string, _ uint32) uint32 {
	flags, _ := statFlags(path)
	return flags
}
