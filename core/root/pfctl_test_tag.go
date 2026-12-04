//go:build preentest

package root

import (
	"context"
	"errors"
)

var pfctlStub func(ctx context.Context, args []string) (stdout, stderr string, exit int, err error)

// pfctlStart in a test build never runs pfctl: it answers with the stand-in
// that SetPfctlForTest set, or refuses.
func pfctlStart(ctx context.Context, args []string) (string, string, int, error) {
	if err := vetPfctlArgs(args); err != nil {
		return "", "", -1, err
	}
	seamMu.Lock()
	f := pfctlStub
	seamMu.Unlock()
	if f == nil {
		return "", "", -1, errors.New("root: pfctl is not run in a test build")
	}
	return f(ctx, append([]string(nil), args...))
}

// SetPfctlForTest sets the answer of every run of pfctl. It sees the argument
// list that passed the check. No test build runs the real program.
func SetPfctlForTest(f func(ctx context.Context, args []string) (stdout, stderr string, exit int, err error)) (restore func()) {
	seamMu.Lock()
	prev := pfctlStub
	pfctlStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); pfctlStub = prev; seamMu.Unlock() }
}
