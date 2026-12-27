//go:build !preentest

package control

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// send is the one place a signal leaves Preen from. A test binary built without
// the test seam never gets to the system: the agents that run on this Mac are
// real ones.
func send(pid int, _ int64, sig unix.Signal) error {
	if testing.Testing() {
		panic("control: a test without the preentest tag tried to signal a process")
	}
	if pid <= 1 || pid == os.Getpid() {
		return errRefused
	}
	return unix.Kill(pid, sig)
}
