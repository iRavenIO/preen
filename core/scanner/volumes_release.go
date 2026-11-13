//go:build !preentest

package scanner

import (
	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/paths"
)

// defaultVolumes lists the other mounted volumes under /Volumes.
func defaultVolumes() []string {
	home, err := paths.Expand("~")
	if err != nil {
		return nil
	}
	var st unix.Stat_t
	if err := unix.Stat(home, &st); err != nil { // the home folder may be a link
		return nil
	}
	return otherVolumes("/Volumes", uint64(st.Dev), lstatVol)
}
