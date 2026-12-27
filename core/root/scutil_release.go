//go:build !preentest

package root

import (
	"context"
	"errors"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
)

// scutilStart starts scutil with the list that scutilRun passed. It is called
// from nowhere else. As pfctlStart does: the program is vetted as package owner
// vets every program, the environment is empty, no shell is used, standard
// input is not written, and the time is scutilTimeout. The reader keeps up to
// owner.ListLimit; scutilRun refuses what is over scutilMaxOutput. A timeout,
// a stop, a signal or a status other than 0 is an error.
func scutilStart(ctx context.Context, args []string) ([]byte, bool, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "scutil", Binaries: []string{scutilBinary}})
	if err != nil {
		return nil, false, err
	}
	out, err := owner.Run(ctx, b, args, []string{}, scutilTimeout, owner.ListLimit)
	switch {
	case err != nil:
		return nil, false, err
	case out.TimedOut:
		return nil, false, errors.New("scutil ran out of time and was stopped")
	case out.Canceled:
		return nil, false, context.Canceled
	case out.Signaled:
		return nil, false, errors.New("scutil was ended by a signal")
	case out.Incomplete:
		return nil, false, errors.New("scutil left its output incomplete")
	case out.Exit != 0:
		return nil, false, scutilExit(out.Exit)
	}
	return out.Stdout, out.StdoutCut, nil
}
