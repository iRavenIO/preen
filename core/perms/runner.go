package perms

import (
	"context"
	"errors"
	"slices"
)

// The system programs this package starts, each with one fixed argument list.
// A caller names a command, never an argument. All three only list.
type cmdID string

const (
	cmdSystemExtensions cmdID = "systemextensions"
	cmdVPN              cmdID = "vpn"
	cmdProfiles         cmdID = "profiles"
)

// cmdForms is the whole of what may be started: the program and its argument
// list, per command.
var cmdForms = map[cmdID]struct {
	Binary string
	Args   []string
}{
	cmdSystemExtensions: {"/usr/bin/systemextensionsctl", []string{"list"}},
	cmdVPN:              {"/usr/sbin/scutil", []string{"--nc", "list"}},
	cmdProfiles:         {"/usr/bin/profiles", []string{"list"}},
}

// runOutput is what a command gave: its exit status, its text, and whether the
// run is not to be trusted (timeout, signal, cut output).
type runOutput struct {
	Exit   int
	Stdout string
	Bad    bool
}

var errNoRun = errors.New("perms: the program did not run")

// startFunc starts a program of the table with an argument list. In a release
// build it goes through package owner; a test passes a stand-in.
type startFunc func(ctx context.Context, id cmdID, binary string, args []string) (runOutput, error)

// vetCommand checks that the command and its argument list are exactly one
// form of the table.
func vetCommand(id cmdID, args []string) error {
	f, ok := cmdForms[id]
	if !ok {
		return errors.New("perms: not a command of this package")
	}
	if !slices.Equal(f.Args, args) {
		return errors.New("perms: not the argument list of the command")
	}
	return nil
}

// runCommand starts one command of the table through start. The check comes
// first: start is not called for a list the check refuses.
func runCommand(ctx context.Context, id cmdID, start startFunc) (runOutput, error) {
	f, ok := cmdForms[id]
	if !ok {
		return runOutput{}, errors.New("perms: not a command of this package")
	}
	args := append([]string(nil), f.Args...)
	if err := vetCommand(id, args); err != nil {
		return runOutput{}, err
	}
	return start(ctx, id, f.Binary, args)
}
