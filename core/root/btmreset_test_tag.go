//go:build preentest

package root

import (
	"context"
	"errors"
)

var (
	btmStub    func(ctx context.Context, args []string) (runOutput, error)
	btmVetStub func() error
)

// btmStart in a test build never runs sfltool: it answers with the stand-in
// that SetBTMForTest set, or refuses as not started.
func btmStart(ctx context.Context, args []string) (runOutput, error) {
	if err := vetBTMArgs(args); err != nil {
		return runOutput{}, btmNotStarted(err)
	}
	seamMu.Lock()
	f := btmStub
	seamMu.Unlock()
	if f == nil {
		return runOutput{}, btmNotStarted(errors.New("root: sfltool cannot be run in a test build"))
	}
	return f(ctx, append([]string(nil), args...))
}

// btmVet in a test build passes unless SetBTMVetForTest set a check.
func btmVet() error {
	seamMu.Lock()
	f := btmVetStub
	seamMu.Unlock()
	if f == nil {
		return nil
	}
	return f()
}

// BTMOutput is what a stand-in of sfltool answers in a test build. An error
// of the stand-in means sfltool did not start, unless AfterStart is set: then
// it is an error that came after the start, with this output.
type BTMOutput struct {
	Exit       int
	Stderr     string
	TimedOut   bool
	Canceled   bool
	Signaled   bool
	AfterStart bool
}

// SetBTMForTest sets the answer of every run of sfltool resetbtm. It sees the
// context of the run and the argument list that passed the check. No test
// build runs the real program.
func SetBTMForTest(f func(ctx context.Context, args []string) (BTMOutput, error)) (restore func()) {
	seamMu.Lock()
	prev := btmStub
	if f == nil {
		btmStub = nil
	} else {
		btmStub = func(ctx context.Context, args []string) (runOutput, error) {
			o, err := f(ctx, args)
			if err != nil && !o.AfterStart {
				return runOutput{}, btmNotStarted(err)
			}
			return runOutput{Exit: o.Exit, Stderr: o.Stderr, TimedOut: o.TimedOut, Canceled: o.Canceled, Signaled: o.Signaled}, err
		}
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); btmStub = prev; seamMu.Unlock() }
}

// SetBTMVetForTest sets the check of the program that a dry run makes.
func SetBTMVetForTest(f func() error) (restore func()) {
	seamMu.Lock()
	prev := btmVetStub
	btmVetStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); btmVetStub = prev; seamMu.Unlock() }
}
