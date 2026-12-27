package act

import (
	"strings"

	"github.com/iRavenIO/preen/core/procs"
)

// ProcInfo is what the system says about one process right now.
type ProcInfo = procs.Info

// realLookup reads one process. It follows no path and changes nothing. The
// path is read only when wantPath is set, because it lists the person's
// processes.
func realLookup(pid int, wantPath bool) (ProcInfo, error) { return procs.Look(pid, wantPath) }

func hasDirPrefix(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
