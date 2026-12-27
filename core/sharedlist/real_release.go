//go:build !preentest

package sharedlist

import (
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/root"
)

// Real is this Mac. As root it names nobody, so that End signals nothing.
func Real() System {
	uid := uint32(os.Getuid())
	if os.Geteuid() == 0 {
		uid = 0
	}
	return System{
		UID: uid,
		List: func() ([]int, error) {
			snap, err := procs.Snapshot()
			if err != nil && len(snap.Procs) == 0 {
				return nil, err
			}
			var pids []int
			for _, p := range snap.Procs {
				if p.Exe == Program {
					pids = append(pids, p.PID)
				}
			}
			return pids, nil
		},
		Look:   procs.Look,
		Vet:    root.VetSealedBinary,
		Signal: unix.Kill,
		Wait:   2 * time.Second,
		Pause:  50 * time.Millisecond,
	}
}
