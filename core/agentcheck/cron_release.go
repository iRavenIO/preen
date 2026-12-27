//go:build !preentest

package agentcheck

import (
	"context"
	"errors"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
)

// This is the one release file that starts a program. It goes through package
// owner: the path is vetted, no shell is used and a timeout stops the command.
// The language is fixed so that "no crontab for" can be told from a fault.
func runCrontab(ctx context.Context, path string, args []string) (CronOutput, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "crontab", Binaries: []string{path}})
	if err != nil {
		return CronOutput{}, errors.New("agentcheck: crontab cannot be used")
	}
	out, err := owner.Run(ctx, b, args, []string{"LANG=C"}, cronTimeout, owner.ListLimit)
	if err != nil {
		return CronOutput{}, errors.New("agentcheck: crontab did not run")
	}
	bad := out.TimedOut || out.Canceled || out.Signaled || out.Incomplete || out.StdoutCut
	return CronOutput{Exit: out.Exit, Stdout: out.Stdout, Stderr: out.Stderr, Bad: bad}, nil
}
