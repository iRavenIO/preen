//go:build preentest

package root

import (
	"context"
	"errors"
)

var scutilStub scutilStarter

// scutilStart in a test build never runs scutil: it answers with the stand-in
// that SetScutilForTest set, or refuses.
func scutilStart(ctx context.Context, args []string) ([]byte, bool, error) {
	seamMu.Lock()
	f := scutilStub
	seamMu.Unlock()
	if f == nil {
		return nil, false, errors.New("root: scutil is not run in a test build")
	}
	return f(ctx, append([]string(nil), args...))
}

// SetScutilForTest sets the answer of every run of scutil. It sees the
// argument list the runner passed. No test build runs the real program.
func SetScutilForTest(f func(ctx context.Context, args []string) (out []byte, cut bool, err error)) (restore func()) {
	seamMu.Lock()
	prev := scutilStub
	scutilStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); scutilStub = prev; seamMu.Unlock() }
}
