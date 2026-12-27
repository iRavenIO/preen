//go:build !preentest

package scanner

import (
	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
)

// defaultVolumes lists the other mounted volumes under /Volumes.
func defaultVolumes() ([]string, error) {
	home, err := paths.Expand("~")
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Stat(home, &st); err != nil { // the home folder may be a link
		return nil, err
	}
	return otherVolumes("/Volumes", uint64(st.Dev), lstatVol)
}
