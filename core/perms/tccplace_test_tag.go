//go:build preentest

package perms

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// The seams of the locator. A test build never lists a real process, never
// reads a real process's open files and never asks the Mac for its version.
// With nothing set the process list is empty, the version is macOS 26 (the old
// place), and no container exists.

var (
	procStub           func() ([]ProcForTest, error)
	filesStub          func(pid int) ([]string, error)
	majorStub          *int
	containerStub      *string
	containerOwnerStub *uint32
	dataDevStub        func() (uint64, error)
	fdaStub            *bool
)

// ProcForTest is one process of a fake process list.
type ProcForTest struct {
	PID  int
	UID  uint32
	PPID int
	Path string
}

func listProcesses() ([]procInfo, error) {
	seamMu.Lock()
	f := procStub
	seamMu.Unlock()
	if f == nil {
		return nil, errors.New("perms: no process list in a test build")
	}
	ps, err := f()
	if err != nil {
		return nil, err
	}
	out := make([]procInfo, 0, len(ps))
	for _, p := range ps {
		out = append(out, procInfo{PID: p.PID, UID: p.UID, PPID: p.PPID, Path: p.Path})
	}
	return out, nil
}

func listOpenFiles(pid int) ([]string, error) {
	seamMu.Lock()
	f := filesStub
	seamMu.Unlock()
	if f == nil {
		return nil, errors.New("perms: no open files in a test build")
	}
	return f(pid)
}

func realUID() uint32 { return uint32(os.Getuid()) }

func macOSMajor() int {
	seamMu.Lock()
	defer seamMu.Unlock()
	if majorStub != nil {
		return *majorStub
	}
	return 26
}

func containerRoot() string {
	seamMu.Lock()
	defer seamMu.Unlock()
	if containerStub != nil {
		return *containerStub
	}
	return ""
}

func containerRootOwner() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	if containerOwnerStub != nil {
		return *containerOwnerStub
	}
	return uint32(os.Getuid())
}

// dataDevice is, without a stub, the device of the fake container folder.
func dataDevice() (uint64, error) {
	seamMu.Lock()
	f, base := dataDevStub, containerStub
	seamMu.Unlock()
	if f != nil {
		return f()
	}
	if base == nil {
		return 0, errors.New("perms: no container in a test build")
	}
	var st unix.Stat_t
	if err := unix.Stat(*base, &st); err != nil {
		return 0, err
	}
	return uint64(uint32(st.Dev)), nil
}

func fdaGranted() bool {
	seamMu.Lock()
	defer seamMu.Unlock()
	return fdaStub != nil && *fdaStub
}

// SetProcessesForTest sets the fake process list.
func SetProcessesForTest(f func() ([]ProcForTest, error)) (restore func()) {
	seamMu.Lock()
	prev := procStub
	procStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); procStub = prev; seamMu.Unlock() }
}

// SetOpenFilesForTest sets the fake list of open files of a process.
func SetOpenFilesForTest(f func(pid int) ([]string, error)) (restore func()) {
	seamMu.Lock()
	prev := filesStub
	filesStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); filesStub = prev; seamMu.Unlock() }
}

// SetMacOSMajorForTest sets the macOS version the package believes it runs on.
func SetMacOSMajorForTest(major int) (restore func()) {
	seamMu.Lock()
	prev := majorStub
	majorStub = &major
	seamMu.Unlock()
	return func() { seamMu.Lock(); majorStub = prev; seamMu.Unlock() }
}

// SetContainerRootForTest sets the folder that stands for
// /private/var/containers/Data/ProtectedSystem. It must be a resolved path.
func SetContainerRootForTest(dir string) (restore func()) {
	seamMu.Lock()
	prev := containerStub
	containerStub = &dir
	seamMu.Unlock()
	return func() { seamMu.Lock(); containerStub = prev; seamMu.Unlock() }
}

// SetContainerRootOwnerForTest sets the user the container folder must belong
// to; without it that is the user who runs the test.
func SetContainerRootOwnerForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := containerOwnerStub
	containerOwnerStub = &uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); containerOwnerStub = prev; seamMu.Unlock() }
}

// SetDataDeviceForTest sets the answer for the device of the data volume.
func SetDataDeviceForTest(f func() (uint64, error)) (restore func()) {
	seamMu.Lock()
	prev := dataDevStub
	dataDevStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); dataDevStub = prev; seamMu.Unlock() }
}

// SetFullDiskAccessForTest sets whether Full Disk Access counts as granted.
func SetFullDiskAccessForTest(granted bool) (restore func()) {
	seamMu.Lock()
	prev := fdaStub
	fdaStub = &granted
	seamMu.Unlock()
	return func() { seamMu.Lock(); fdaStub = prev; seamMu.Unlock() }
}
