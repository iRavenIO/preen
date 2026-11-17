//go:build !preentest

package startup

import (
	"context"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/owner"
)

// This is the one release file that starts a program, and the program is
// launchctlBinary alone. It goes through package owner: the absolute path is
// vetted (a regular file, owned by root, closed to the group and to others,
// every folder above it likewise), no shell is used, the environment is the
// fixed one below, the working folder is /, and a timeout stops the command.

// launchctlBinary is the one program this package ever starts.
const launchctlBinary = "/bin/launchctl"

const launchctlTimeout = 30 * time.Second

// launchctlEnv is the whole environment of the command.
var launchctlEnv = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C"}

// launchctlRun runs launchctl with one of the read forms and nothing else.
func launchctlRun(ctx context.Context, args []string) (runOutput, error) {
	return runRead(ctx, args, startLaunchctl)
}

// launchctlRunFor is launchctlRun for the person whose user id is given.
func launchctlRunFor(ctx context.Context, uid uint32, args []string) (runOutput, error) {
	return runReadFor(ctx, uid, args, startLaunchctl)
}

// launchctlRunChange runs launchctl with one of the four forms that change a
// login item of the person's own domain and nothing else.
func launchctlRunChange(ctx context.Context, args []string) (runOutput, error) {
	return runChange(ctx, args, startLaunchctl)
}

// startLaunchctl starts launchctl with an argument list that runRead or
// runChange has accepted. It is called from nowhere else.
func startLaunchctl(ctx context.Context, args []string) (runOutput, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "launchctl", Binaries: []string{launchctlBinary}})
	if err != nil {
		return runOutput{}, err
	}
	out, err := owner.Run(ctx, b, args, launchctlEnv, launchctlTimeout, owner.ListLimit)
	if err != nil {
		return runOutput{}, errNoRun
	}
	bad := out.TimedOut || out.Canceled || out.Signaled || out.Incomplete || out.StdoutCut
	return runOutput{Exit: out.Exit, Stdout: string(out.Stdout), Bad: bad}, nil
}
