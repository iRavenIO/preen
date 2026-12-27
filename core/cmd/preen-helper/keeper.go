package main

import (
	"fmt"
	"os"
	"time"

	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/root"
)

// newKeeper makes the keeper of the kept addresses. Its Scutil hook is the
// runner of "/usr/sbin/scutil --dns" in package root (the helper's sources
// start no program, see source_test.go). The runner has no argument: the limit
// the keeper passes is ignored, because the runner holds its own fixed one.
func newKeeper() *netmon.Keeper {
	return &netmon.Keeper{
		Scutil: func(time.Duration) ([]byte, error) { return root.ScutilDNS() },
		Log:    func(s string) { fmt.Fprintln(os.Stderr, "preen-helper:", s) },
	}
}
