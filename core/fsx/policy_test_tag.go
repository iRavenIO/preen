//go:build preentest

package fsx

import "sync"

// PolicyCall is one call of the I/O policy system call, as recorded by a test.
type PolicyCall struct {
	Set    bool // false for a read-back
	Type   int
	Policy int
}

// RecordPolicyCallsForTest replaces the I/O policy call with a recorder that
// makes no system call, and lets ApplyProcessPolicies run again. The recorded
// calls are returned by calls. restore puts the real call back. It exists only
// in test builds.
func RecordPolicyCallsForTest() (calls func() []PolicyCall, restore func()) {
	var mu sync.Mutex
	var rec []PolicyCall
	cur := map[int]int{}
	prev := policyCall
	policyCall = func(cmd, scope, iotype, policy int) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		if cmd == iopolCmdSet {
			rec = append(rec, PolicyCall{Set: true, Type: iotype, Policy: policy})
			cur[iotype] = policy
			return policy, nil
		}
		rec = append(rec, PolicyCall{Type: iotype})
		return cur[iotype], nil
	}
	policyOnce, policyErr = sync.Once{}, nil
	return func() []PolicyCall {
			mu.Lock()
			defer mu.Unlock()
			return append([]PolicyCall(nil), rec...)
		}, func() {
			policyCall = prev
			policyOnce, policyErr = sync.Once{}, nil
		}
}

// FailPolicyCallsForTest makes every I/O policy call fail with err, without a
// system call, and lets ApplyProcessPolicies run again. restore puts the real
// call back. It exists only in test builds.
func FailPolicyCallsForTest(err error) (restore func()) {
	prev := policyCall
	policyCall = func(cmd, scope, iotype, policy int) (int, error) { return 0, err }
	policyOnce, policyErr = sync.Once{}, nil
	return func() {
		policyCall = prev
		policyOnce, policyErr = sync.Once{}, nil
	}
}
