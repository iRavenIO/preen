package perms

import (
	"context"
	"errors"
	"slices"
	"strings"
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
	Stderr string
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

// cmdTccutil is the one program that changes something: it resets what macOS
// holds for one app. Its argument list is built here from a service and an id
// that pass vetReset, and is never taken from a request.
const cmdTccutil cmdID = "tccutil"

// tccutilBinary is the one program of this package that changes state.
const tccutilBinary = "/usr/bin/tccutil"

// resetArgs builds the argument list of one reset. It is the only place the
// list is built.
func resetArgs(service, id string) []string { return []string{"reset", service, id} }

// vetReset checks that an argument list is exactly "reset <Service> <id>": the
// service is Apple's short name of a service of the table that may be reset,
// or All, and the id is shaped like a bundle id, is clean, and is neither
// Apple's nor Preen's. All is accepted only with an id.
func vetReset(args []string) error {
	if len(args) != 3 || args[0] != "reset" {
		return errors.New("perms: not a reset of one service for one id")
	}
	if args[1] != "All" {
		svc, ok := ServiceByShort(args[1])
		if !ok || !svc.Resettable() {
			return errors.New("perms: not a service that may be reset")
		}
	}
	id := args[2]
	switch {
	case strings.HasPrefix(id, "-"), !validBundleID(id), !cleanText(id):
		return errors.New("perms: not an id that may be reset")
	case isAppleID(id), isPreenID(id):
		return errors.New("perms: not an id that may be reset")
	}
	return nil
}

// runReset runs one reset through start. The check comes first: start is not
// called for a list the check refuses.
func runReset(ctx context.Context, service, id string, start startFunc) (runOutput, error) {
	args := resetArgs(service, id)
	if err := vetReset(args); err != nil {
		return runOutput{}, err
	}
	return start(ctx, cmdTccutil, tccutilBinary, args)
}
