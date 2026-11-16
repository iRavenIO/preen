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
