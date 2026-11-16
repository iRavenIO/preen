//go:build !preentest

package perms

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/access"
)

// In a release build every one of these asks the system. Nothing here can be
// set.

func listProcesses() ([]procInfo, error) { return realProcesses() }

func listOpenFiles(pid int) ([]string, error) { return realOpenFiles(pid) }

// realUID is the user the engine really is.
func realUID() uint32 { return uint32(os.Getuid()) }

// macOSMajor is the major version of macOS, 0 when it cannot be read.
func macOSMajor() int {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return 0
	}
	if i := strings.IndexByte(v, '.'); i >= 0 {
		v = v[:i]
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// containerRoot is the folder below which each person's container lies.
func containerRoot() string { return containerRootPath }

// containerRootOwner is the user the container folder belongs to.
func containerRootOwner() uint32 { return 0 }

// dataDevice is the device of the data volume.
func dataDevice() (uint64, error) {
	var st unix.Stat_t
	if err := unix.Stat(dataVolumePath, &st); err != nil {
		return 0, err
	}
	return uint64(uint32(st.Dev)), nil
}

// fdaGranted says whether macOS lets this process into the places that need
// Full Disk Access.
func fdaGranted() bool { return access.ProbeFDA() == access.FDAGranted }
