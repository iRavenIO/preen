package startup

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gitlab.com/koushamad/preen/core/launchd"
)

// The forms of launchctl this package may run. Each is a fixed shape of
// argument list built from a checked label and the engine's own user id. All
// seven only read. No form that changes the state of launchd exists here.
type form int

const (
	formList form = iota
	formPrintGUI
	formPrintGUIService
	formPrintSystem
	formPrintSystemService
	formPrintDisabledGUI
	formPrintDisabledSystem
)

// The words of the forms: the three subcommands that read, and the domains.
const (
	verbList          = "list"
	verbPrint         = "print"
	verbPrintDisabled = "print-disabled"
	domainSystem      = "system"
	domainGUIPrefix   = "gui/"
)

// guiDomain is the name of the person's domain.
func guiDomain(uid uint32) string { return domainGUIPrefix + strconv.FormatUint(uint64(uid), 10) }

// argsFor builds the argument list of one form. A form with a label takes it
// only after the label rule of the root engine.
func argsFor(f form, uid uint32, label string) ([]string, error) {
	switch f {
	case formList:
		return []string{verbList}, nil
	case formPrintGUI:
		return []string{verbPrint, guiDomain(uid)}, nil
	case formPrintSystem:
		return []string{verbPrint, domainSystem}, nil
	case formPrintDisabledGUI:
		return []string{verbPrintDisabled, guiDomain(uid)}, nil
	case formPrintDisabledSystem:
		return []string{verbPrintDisabled, domainSystem}, nil
	case formPrintGUIService, formPrintSystemService:
		if err := launchd.ValidLabel(label); err != nil {
			return nil, err
		}
		if f == formPrintGUIService {
			return []string{verbPrint, guiDomain(uid) + "/" + label}, nil
		}
		return []string{verbPrint, domainSystem + "/" + label}, nil
	}
	return nil, errors.New("startup: unknown launchctl form")
}

var (
	guiRE       = regexp.MustCompile(`^gui/[0-9]{1,10}$`)
	guiServiceR = regexp.MustCompile(`^gui/[0-9]{1,10}/(.+)$`)
)

// vetArgs says whether args is exactly one of the seven forms. The runner
// asks it right before it starts launchctl, so no other argument list can run
// whatever the caller built.
func vetArgs(args []string) error { return vetArgsFor(args, ownUID()) }

// vetArgsFor is vetArgs for the person whose user id is given. The root engine
// asks it for the person it acts for, never for its own user id.
func vetArgsFor(args []string, uid uint32) error {
	bad := errors.New("startup: this argument list is not one of the read forms of launchctl")
	switch len(args) {
	case 1:
		if args[0] == verbList {
			return nil
		}
	case 2:
		switch args[0] {
		case verbPrint, verbPrintDisabled:
			d := args[1]
			if d == domainSystem || (guiRE.MatchString(d) && d == guiDomain(uid)) {
				return nil
			}
			if args[0] == verbPrint {
				if rest, ok := cutPrefix(d, domainSystem+"/"); ok && launchd.ValidLabel(rest) == nil {
					return nil
				}
				if m := guiServiceR.FindStringSubmatch(d); m != nil && launchd.ValidLabel(m[1]) == nil &&
					strings.HasPrefix(d, guiDomain(uid)+"/") {
					return nil
				}
			}
		}
	}
	return bad
}

func cutPrefix(s, p string) (string, bool) { return strings.CutPrefix(s, p) }

// exitUnknownService is the status launchctl gives for a service or a domain
// it does not know.
const exitUnknownService = 113

// runOutput is what a finished launchctl left behind. Stderr is not kept.
type runOutput struct {
	Exit   int
	Stdout string
	// Bad is set when the output cannot be trusted: the command ran out of
	// time, was stopped, was signalled or left output that was cut or whose end
	// may be missing.
	Bad bool
}

// answer is what one question to launchctl came to.
type answer struct {
	// Status is ok for exit status 0, absent for 113, and unknown for
	// everything else, including a command that did not run.
	Status string
	Text   string
	// Capped is set when the question was not asked because the snapshot had
	// reached maxCalls.
	Capped bool
}

const (
	answerOK      = "ok"
	answerAbsent  = "absent"
	answerUnknown = "unknown"
)

// maxCalls bounds how many times launchctl is run for one snapshot. A
// variable so that a test can lower it.
var maxCalls = 400

// asker runs the forms and counts the runs.
type asker struct {
	ctx   context.Context
	uid   uint32
	calls int
	// forPerson is set only for the reading of the system folders by a root
	// engine, which asks about a person who is not itself. The runner's check
	// then pins person, which the caller took from its checked person and not
	// from what built the argument list. Every other asker keeps the check
	// pinned to the engine's own user id.
	forPerson bool
	person    uint32
}

// ask runs one form. The runner is the seam; it checks the argument list
// again. An error never carries output.
func (a *asker) ask(f form, label string) (answer, error) {
	if err := a.ctx.Err(); err != nil {
		return answer{}, err
	}
	args, err := argsFor(f, a.uid, label)
	if err != nil {
		return answer{Status: answerUnknown}, nil
	}
	if a.calls >= maxCalls {
		return answer{Status: answerUnknown, Capped: true}, nil
	}
	a.calls++
	var out runOutput
	if a.forPerson {
		out, err = launchctlRunFor(a.ctx, a.person, args)
	} else {
		out, err = launchctlRun(a.ctx, args)
	}
	if cerr := a.ctx.Err(); cerr != nil {
		return answer{}, cerr
	}
	if err != nil || out.Bad {
		return answer{Status: answerUnknown}, nil
	}
	switch out.Exit {
	case 0:
		return answer{Status: answerOK, Text: out.Stdout}, nil
	case exitUnknownService:
		return answer{Status: answerAbsent}, nil
	}
	return answer{Status: answerUnknown}, nil
}

var errNoRun = fmt.Errorf("startup: launchctl could not be run")
