package fsx

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Process I/O policies (sys/resource.h). The first value is the policy type.
const (
	iopolCmdGet = 1
	iopolCmdSet = 2

	iopolScopeProcess = 0

	iopolTypeATimeUpdates        = 2 // IOPOL_TYPE_VFS_ATIME_UPDATES
	iopolTypeMaterializeDataless = 3 // IOPOL_TYPE_VFS_MATERIALIZE_DATALESS_FILES

	iopolMask = 3 // the policy value; the ORIG bit (4) is not part of it

	iopolATimeUpdatesOff        = 1 // IOPOL_ATIME_UPDATES_OFF
	iopolMaterializeDatalessOff = 1 // IOPOL_MATERIALIZE_DATALESS_FILES_OFF
)

// iopolParam is struct _iopol_param_t.
type iopolParam struct {
	scope  int32
	iotype int32
	policy int32
}

// policyCall makes one call of the I/O policy system call: cmd is get or set.
// For a get it returns the policy. It is a variable so that tests can record
// the calls instead of making them.
var policyCall = realPolicyCall

func realPolicyCall(cmd, scope, iotype, policy int) (int, error) {
	p := iopolParam{scope: int32(scope), iotype: int32(iotype), policy: int32(policy)}
	_, _, e := unix.Syscall(unix.SYS_IOPOLICYSYS, uintptr(cmd), uintptr(unsafe.Pointer(&p)), 0)
	if e != 0 {
		return 0, e
	}
	return int(p.policy), nil
}

var (
	policyOnce sync.Once
	policyErr  error
)

// ApplyProcessPolicies sets, for the whole process, the two I/O policies that
// the Files module relies on (design part 7 section 3.3):
//
//   - dataless files are not materialized: reading a file that is kept only in
//     the cloud fails instead of downloading it;
//   - reads do not update access times.
//
// A process started in the person's session starts with materialization on, so
// the engine must turn it off itself. Both are set for the process, never for a
// thread (a goroutine moves between threads), need no special rights and pass
// to every child process. The calls are made once; later calls return the
// first answer. Each policy is read back after it is set, and a policy that
// did not take is an error.
func ApplyProcessPolicies() error {
	policyOnce.Do(func() {
		for _, p := range []struct {
			name           string
			iotype, policy int
		}{
			{"materialize dataless files", iopolTypeMaterializeDataless, iopolMaterializeDatalessOff},
			{"access-time updates", iopolTypeATimeUpdates, iopolATimeUpdatesOff},
		} {
			if _, err := policyCall(iopolCmdSet, iopolScopeProcess, p.iotype, p.policy); err != nil {
				policyErr = fmt.Errorf("fsx: set process policy (%s): %w", p.name, err)
				return
			}
			got, err := policyCall(iopolCmdGet, iopolScopeProcess, p.iotype, 0)
			if err != nil {
				policyErr = fmt.Errorf("fsx: read process policy (%s): %w", p.name, err)
				return
			}
			// The low two bits hold the policy; bit 2 (ORIG) may also be set.
			if got&iopolMask != p.policy {
				policyErr = fmt.Errorf("fsx: process policy (%s) is %d after it was set to %d", p.name, got, p.policy)
				return
			}
		}
	})
	return policyErr
}
