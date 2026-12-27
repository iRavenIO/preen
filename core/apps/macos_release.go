//go:build !preentest

package apps

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// statFlags reads the file flags of path without following a link.
func statFlags(path string) (uint32, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return 0, err
	}
	return st.Flags, nil
}

// volumeInfo names the volume that holds path, from statfs.
func volumeInfo(path string) (VolumeInfo, error) {
	var fs unix.Statfs_t
	if err := unix.Statfs(path, &fs); err != nil {
		return VolumeInfo{}, err
	}
	return VolumeInfo{ID: fmt.Sprintf("%d:%d", fs.Fsid.Val[0], fs.Fsid.Val[1]), Mount: unix.ByteSliceToString(fs.Mntonname[:])}, nil
}

// fdFacts reads the file flags and the volume of an open folder, from the
// handle. The path is for the test seam only.
func fdFacts(fd int, _ string) (uint32, VolumeInfo, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return 0, VolumeInfo{}, err
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return 0, VolumeInfo{}, err
	}
	return st.Flags, VolumeInfo{ID: fmt.Sprintf("%d:%d", fs.Fsid.Val[0], fs.Fsid.Val[1]), Mount: unix.ByteSliceToString(fs.Mntonname[:])}, nil
}

// linkFlags gives the flags read from a link's own status.
func linkFlags(_ string, flags uint32) uint32 { return flags }
