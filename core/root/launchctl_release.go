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

// This is the one release file that starts a program, and the program is
// launchctlBinary alone. It goes through package owner: the absolute path is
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

func launchctlRun(ctx context.Context, args ...string) (owner.Output, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "launchctl", Binaries: []string{launchctlBinary}})
	if err != nil {
		return owner.Output{}, err
	}
	return owner.Run(ctx, b, args, launchctlEnv, launchctlTimeout, owner.LogLimit)
}

// runBootout stops one launch daemon of the system domain.
func runBootout(ctx context.Context, label string) (int, string, error) {
	args, err := bootoutArgs(label)
	if err != nil {
		return -1, "", err
	}
	out, err := launchctlRun(ctx, args...)
	if err != nil {
		return -1, "", err
	}
	tail := strings.TrimSpace(string(out.Stderr))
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
func runLoaded(ctx context.Context, label string) (bool, string, error) {
	args, err := printArgs(label)
	if err != nil {
		return false, "", err
	}
	out, err := launchctlRun(ctx, args...)
	if err != nil {
		return false, "", err
	}
	switch {
	case out.TimedOut:
		return false, "", errors.New("launchctl ran out of time and was stopped")
	case out.Canceled:
		return false, "", context.Canceled
	case out.Exit == 0:
		path, _ := parsePrintPath(string(out.Stdout))
		return true, path, nil
	case out.Exit == exitNotFound:
		return false, "", nil
	}
	return false, "", fmt.Errorf("launchctl print ended with status %d: %s", out.Exit, strings.TrimSpace(string(out.Stderr)))
}
