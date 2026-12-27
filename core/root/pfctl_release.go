//go:build !preentest

package root

import (
	"context"
	"errors"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
)

// pfctlStart starts pfctl with an argument list that Pfctl.Run accepted. It is
// called from nowhere else. As btmStart does: the list is vetted again, the
// program is vetted as package owner vets every program and as the sealed,
// restricted file of the system, the environment is empty, no shell is used,
// and the output is capped at owner.LogLimit. A timeout, a stop or a signal is
// an error.
func pfctlStart(ctx context.Context, args []string, input []byte) (string, string, int, error) {
	var err error
	if input == nil {
		err = vetPfctlArgs(args)
	} else {
		err = vetPfctlInput(args, input)
	}
	if err != nil {
		return "", "", -1, err
	}
	if err := vetSealedBinary(pfctlBinary); err != nil {
		return "", "", -1, err
	}
	b, err := owner.Resolve(catalogue.Tool{ID: "pfctl", Binaries: []string{pfctlBinary}})
	if err != nil {
		return "", "", -1, err
	}
	if input != nil {
		b = b.WithInput(input)
	}
	out, err := owner.Run(ctx, b, args, []string{}, pfctlTimeout, owner.LogLimit)
	stdout, stderr := string(out.Stdout), string(out.Stderr)
	switch {
	case err != nil:
		return stdout, stderr, out.Exit, err
	case out.TimedOut:
		return stdout, stderr, out.Exit, errors.New("pfctl ran out of time and was stopped")
	case out.Canceled:
		return stdout, stderr, out.Exit, context.Canceled
	case out.Signaled:
		return stdout, stderr, out.Exit, errors.New("pfctl was ended by a signal")
	}
	return stdout, stderr, out.Exit, nil
}
