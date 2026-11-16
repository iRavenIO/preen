// Package pkgdir answers one question for the Files module: is this folder a
// package, an app library or a virtual machine bundle, that Finder shows as one
// file and that must be offered whole or not at all? The walk, the plan and the
// check of a picked folder all ask it here, so that they agree.
//
// A folder is one when any of three things say so: its name has an ending of
// the catalogue's file-kinds table (package, app library or virtual machine),
// its Finder info carries the package bit, or the system says it is one (it
// knows the endings that installed apps register, which no table can list).
package pkgdir

import (
	"strings"

	"golang.org/x/sys/unix"
)

// Names is what the catalogue knows about the endings of names.
type Names interface {
	IsPackageName(name string) bool
	IsAppLibraryName(name string) bool
	IsVMName(name string) bool
}

// HasBit says whether the folder at path carries the package bit in its Finder
// info (kHasBundle, 0x2000 in the Finder flags at byte 8). It does not follow a
// link. It is a variable so that a test can stand in for the file system.
var HasBit = func(path string) bool {
	buf := make([]byte, 32)
	n, err := unix.Getxattr(path, "com.apple.FinderInfo", buf)
	if err != nil {
		return false
	}
	return BitOf(buf[:n])
}

// BitOf reads the package bit from the bytes of a Finder info attribute.
func BitOf(finderInfo []byte) bool {
	if len(finderInfo) < 10 {
		return false
	}
	return (uint16(finderInfo[8])<<8|uint16(finderInfo[9]))&0x2000 != 0
}

// SystemSays asks the system whether the folder at path is a package. It is a
// variable so that a test can stand in for the system; a test build answers
// false by default, and never asks it.
var SystemSays = systemIsPackage

// hasEnding says whether the name has an ending: a dot that is not the first
// character. A folder without one cannot be a package, so the system is not
// asked about it (the walk would otherwise ask once for every folder).
func hasEnding(name string) bool {
	i := strings.LastIndexByte(name, '.')
	return i > 0 && i < len(name)-1
}

// ByName says whether the name alone makes a folder a package, an app library
// or a virtual machine.
func ByName(n Names, name string) bool {
	return n.IsPackageName(name) || n.IsAppLibraryName(name) || n.IsVMName(name)
}

// Is says whether the folder called name at path is a package: by its name, by
// its package bit, or by the system. path is the folder's full path. The checks
// are in the order of their cost, and the first that says yes decides.
func Is(n Names, name, path string) bool {
	if ByName(n, name) {
		return true
	}
	if path == "" {
		return false
	}
	if HasBit(path) {
		return true
	}
	return hasEnding(name) && SystemSays(path)
}
