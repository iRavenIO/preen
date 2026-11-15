//go:build !preentest

package perms

import (
	"context"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/owner"
)

// This is the one release file that starts a program, and the programs are the
// three of cmdForms alone, each with its one fixed list. It goes through
// package owner: the absolute path is vetted (a regular file, owned by root,
// closed to the group and to others, every folder above it likewise), no shell
// is used, the environment is the fixed one below, the working folder is /, and
// a timeout stops the command.

const commandTimeout = 20 * time.Second

// commandEnv is the whole environment of a command.
var commandEnv = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C"}

// runSystem runs one command of the table.
func runSystem(ctx context.Context, id cmdID) (runOutput, error) {
	return runCommand(ctx, id, startProgram)
}

// startProgram starts a program with an argument list that runCommand has
// accepted. It is called from nowhere else.
func startProgram(ctx context.Context, id cmdID, binary string, args []string) (runOutput, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: string(id), Binaries: []string{binary}})
	if err != nil {
		return runOutput{}, errNoRun
	}
	out, err := owner.Run(ctx, b, args, commandEnv, commandTimeout, owner.ListLimit)
	if err != nil {
		return runOutput{}, errNoRun
	}
	bad := out.TimedOut || out.Canceled || out.Signaled || out.Incomplete || out.StdoutCut
	return runOutput{Exit: out.Exit, Stdout: string(out.Stdout), Bad: bad}, nil
}
