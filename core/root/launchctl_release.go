//go:build !preentest

package root

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/owner"
)

// This is the one release file that starts a program, and the programs are
// launchctlBinary and, for the reset of the background items list alone,
// sfltoolBinary with the one argument list vetBTMArgs allows. It goes through package owner: the absolute path is
// vetted (a regular file, owned by root, closed to the group and to others,
// every folder above it likewise), no shell is used, the environment is the
// fixed one below, the working folder is /, and a timeout stops the command.

// launchctlTimeout is how long one launchctl command may run.
const launchctlTimeout = 30 * time.Second

// launchctlEnv is the whole environment of the command.
var launchctlEnv = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C"}

// exitNotFound is the status launchctl gives for a service the domain does
// not know.
const exitNotFound = 113

func launchctlRun(ctx context.Context, c caller, args ...string) (runOutput, error) {
	return runVetted(ctx, c, args, startLaunchctl)
}

// runSwitchForm runs one form of the switch actions: disable, enable,
// bootstrap or the read of the overrides.
func runSwitchForm(ctx context.Context, c caller, f daemonForm, label string) (runOutput, error) {
	return runForm(ctx, c, f, label, startLaunchctl)
}

// startLaunchctl starts launchctl with an argument list that runVetted has
// accepted. It is called from nowhere else.
func startLaunchctl(ctx context.Context, args []string) (runOutput, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "launchctl", Binaries: []string{launchctlBinary}})
	if err != nil {
		return runOutput{}, err
	}
	out, err := owner.Run(ctx, b, args, launchctlEnv, launchctlTimeout, owner.ListLimit)
	if err != nil {
		return runOutput{}, err
	}
	return runOutput{
		Exit: out.Exit, Stdout: string(out.Stdout), Stderr: string(out.Stderr),
		TimedOut: out.TimedOut, Canceled: out.Canceled,
		Incomplete: out.Incomplete || out.Signaled, Cut: out.StdoutCut,
	}, nil
}

// runBootout stops one launch daemon of the system domain.
func runBootout(ctx context.Context, c caller, label string) (int, string, error) {
	args, err := bootoutArgs(label)
	if err != nil {
		return -1, "", err
	}
	out, err := launchctlRun(ctx, c, args...)
	if err != nil {
		return -1, "", err
	}
	tail := strings.TrimSpace(out.Stderr)
	switch {
	case out.TimedOut:
		return -1, tail, errors.New("launchctl ran out of time and was stopped")
	case out.Canceled:
		return -1, tail, context.Canceled
	}
	return out.Exit, tail, nil
}

// launchctlRunAgent runs the form that stops an agent of the person: it is
// vetted for the user id of that person.
func launchctlRunAgent(ctx context.Context, c caller, uid uint32, args ...string) (runOutput, error) {
	return runVettedAgent(ctx, c, uid, args, startLaunchctl)
}

// runBootoutAgent stops one agent in the graphical domain of the person. The
// user id is the person's own.
func runBootoutAgent(ctx context.Context, c caller, p Person, label string) (int, string, error) {
	if !p.Valid() {
		return -1, "", ErrNoPerson
	}
	args, err := bootoutAgentArgs(p.UID(), label)
	if err != nil {
		return -1, "", err
	}
	out, err := launchctlRunAgent(ctx, c, p.UID(), args...)
	if err != nil {
		return -1, "", err
	}
	tail := strings.TrimSpace(out.Stderr)
	switch {
	case out.TimedOut:
		return -1, tail, errors.New("launchctl ran out of time and was stopped")
	case out.Canceled:
		return -1, tail, context.Canceled
	}
	return out.Exit, tail, nil
}

// runLoaded asks whether the system domain has a service with the label, and
// from which plist it was loaded. The question changes nothing. A status other
// than success and "not found" is an error, so the answer is never guessed.
func runLoaded(ctx context.Context, c caller, label string) (bool, string, error) {
	args, err := printArgs(label)
	if err != nil {
		return false, "", err
	}
	out, err := launchctlRun(ctx, c, args...)
	if err != nil {
		return false, "", err
	}
	switch {
	case out.TimedOut:
		return false, "", errors.New("launchctl ran out of time and was stopped")
	case out.Canceled:
		return false, "", context.Canceled
	case out.Exit == 0:
		path, _ := parsePrintPath(out.Stdout)
		return true, path, nil
	case out.Exit == exitNotFound:
		return false, "", nil
	}
	return false, "", fmt.Errorf("launchctl print ended with status %d: %s", out.Exit, strings.TrimSpace(out.Stderr))
}

// btmTimeout is how long sfltool resetbtm may run.
const btmTimeout = 30 * time.Second

// btmStart starts sfltool with an argument list that runBTM accepted. The
// program is vetted twice: as package owner vets every program, and as the
// sealed, restricted file of the system (vetSealedBinary). The environment is
// empty, no shell is used, and the output is capped at owner.LogLimit.
func btmStart(ctx context.Context, args []string) (runOutput, error) {
	if err := vetBTMArgs(args); err != nil {
		return runOutput{}, btmNotStarted(err)
	}
	if err := vetSealedBinary(sfltoolBinary); err != nil {
		return runOutput{}, btmNotStarted(err)
	}
	b, err := owner.Resolve(catalogue.Tool{ID: "sfltool", Binaries: []string{sfltoolBinary}})
	if err != nil {
		return runOutput{}, btmNotStarted(err)
	}
	out, err := owner.Run(ctx, b, args, []string{}, btmTimeout, owner.LogLimit)
	if err != nil && errors.Is(err, owner.ErrNotStarted) {
		return runOutput{}, btmNotStarted(err)
	}
	// After the start, an error comes with the output: the run may have done
	// part or all of its work.
	return runOutput{
		Exit: out.Exit, Stdout: string(out.Stdout), Stderr: string(out.Stderr),
		TimedOut: out.TimedOut, Canceled: out.Canceled, Signaled: out.Signaled,
		Incomplete: out.Incomplete, Cut: out.StdoutCut || out.StderrCut,
	}, err
}

// btmVet is the check of a dry run: the program is the sealed one of the
// system. It only reads.
func btmVet() error { return vetSealedBinary(sfltoolBinary) }
