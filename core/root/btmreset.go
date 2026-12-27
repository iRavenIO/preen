package root

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/records"
)

// The reset of macOS's background items list. It
// is the one action that runs sfltool, and resetbtm is the one verb it may be
// given. clear, resetlist, archive and every other verb are never built.

// ActionBTMReset is the line of one reset of the background items list.
const ActionBTMReset = "btm-reset"

// Reasons of a reset that did not end as done.
const (
	// ReasonOutcomeUnknown: sfltool started and did not end with status 0 (a
	// non-zero status, a timeout, a signal, or an error after the start), so
	// the list may be partly reset. It is logged as failed with this reason.
	ReasonOutcomeUnknown = "outcome-unknown"
	// ReasonNotSealed: the program is not the vetted one of the sealed volume.
	ReasonNotSealed = "binary-not-vetted"
	// ReasonResetRefused: sfltool ended with a non-zero status because macOS
	// did not give it the administrator right (root has no screen to ask on),
	// so it changed nothing. It is logged as failed with this reason.
	ReasonResetRefused = "reset-refused"
)

// btmRefusedDetail is the detail of a reset macOS refused.
const btmRefusedDetail = "macOS did not allow the reset"

// btmAuthRefused says whether the output of a run that ended with a non-zero
// status is macOS refusing the authorization right before anything changed.
func btmAuthRefused(out runOutput) bool {
	for _, s := range []string{out.Stderr, out.Stdout} {
		if strings.Contains(s, "errAuthorizationInteractionNotAllowed") || strings.Contains(s, "Error obtaining right") {
			return true
		}
	}
	return false
}

// errBTMNotStarted is wrapped by every error of a btmStartFunc that came
// before sfltool started. Any other error came after the start.
var errBTMNotStarted = errors.New("root: sfltool was not started")

type btmNotStartedError struct{ err error }

func (e btmNotStartedError) Error() string   { return e.err.Error() }
func (e btmNotStartedError) Unwrap() []error { return []error{e.err, errBTMNotStarted} }

func btmNotStarted(err error) error { return btmNotStartedError{err} }

// sfltoolBinary is the one path of the program.
const sfltoolBinary = "/usr/bin/sfltool"

// btmVerbs is the whole table of verbs that may be built. It has one entry.
var btmVerbs = map[string]bool{"resetbtm": true}

// btmArgs builds the argument list of the reset. It is the only place the list
// is built, and it takes nothing from a caller.
func btmArgs() []string { return []string{"resetbtm"} }

// vetBTMArgs checks that an argument list is exactly ["resetbtm"].
func vetBTMArgs(args []string) error {
	if len(args) != 1 || !btmVerbs[args[0]] || args[0] != "resetbtm" {
		return errors.New("root: not the argument list of the background items reset")
	}
	return nil
}

// btmStartFunc starts sfltool with a vetted argument list. The release build
// goes through package owner; a test build has a stand-in and never runs it.
// An error that wraps errBTMNotStarted means nothing ran; any other error
// comes with the output of a run that started.
type btmStartFunc func(ctx context.Context, args []string) (runOutput, error)

// runBTM vets the argument list and then starts it through start. start is
// never called for a list the check refuses.
func runBTM(ctx context.Context, args []string, start btmStartFunc) (runOutput, error) {
	if err := vetBTMArgs(args); err != nil {
		return runOutput{}, btmNotStarted(err)
	}
	return start(ctx, append([]string(nil), args...))
}

// btmRestricted is the restricted flag of a file of the system (SF_RESTRICTED).
const btmRestricted = 0x00080000

// VetSealedBinary checks that path is a program of the sealed system volume.
// Other packages ask before they signal a process of such a program.
func VetSealedBinary(path string) error { return vetSealedBinary(path) }

// vetSealedBinary checks the program at path beyond what package owner checks:
// a regular file (no link), owned by root, not writable by the group or others,
// carrying the restricted flag, on a volume mounted at / that is read only and a
// snapshot (the sealed system volume).
func vetSealedBinary(path string) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return fmt.Errorf("root: %s: %w", path, err)
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		return fmt.Errorf("root: %s is not a regular file", path)
	case st.Uid != 0:
		return fmt.Errorf("root: %s is not owned by root", path)
	case st.Mode&0o022 != 0:
		return fmt.Errorf("root: %s can be written by the group or others", path)
	case st.Flags&btmRestricted == 0:
		return fmt.Errorf("root: %s does not carry the restricted flag", path)
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(path, &fs); err != nil {
		return fmt.Errorf("root: %s: %w", path, err)
	}
	mnt := unix.ByteSliceToString(fs.Mntonname[:])
	if mnt != "/" || fs.Flags&unix.MNT_RDONLY == 0 || fs.Flags&unix.MNT_SNAPSHOT == 0 {
		return fmt.Errorf("root: %s is not on the sealed system volume", path)
	}
	return nil
}

// BTMResetFor resets the background items list for the person p, who a
// constructor made. A dry run runs nothing: it checks the program and says
// what would run. A real one writes an asked line, runs sfltool resetbtm once,
// and writes the outcome line: done (status 0), failed with ReasonRunError
// when it never started, or failed with ReasonOutcomeUnknown for every other
// ending, as the tool gives no sign of how far it got. Detail holds the status
// and the first line of the tool's error output.
//
// The run does not follow ctx's cancel: once asked, it goes to its end, and
// only its own time limit stops it, so a closed window cannot cut a reset in
// half.
func BTMResetFor(ctx context.Context, log Logger, p Person, o Options) (Result, error) {
	return btmReset(ctx, log, o, btmStart, btmVet, func(r *run) (Person, bool, error) { r.fixed = &p; return r.gate() })
}

func btmReset(ctx context.Context, log Logger, o Options, start btmStartFunc, vet func() error, gate func(*run) (Person, bool, error)) (Result, error) {
	if log == nil && !o.DryRun {
		return Result{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	r := newRun(log, ActionBTMReset, "", sfltoolBinary, "")
	if o.DryRun {
		if err := vet(); err != nil {
			r.res.State, r.res.Reason, r.res.Detail = StateRefused, ReasonNotSealed, err.Error()
			return r.res, nil
		}
		r.res.State = StateWould
		r.res.Steps = []string{"reset the background items list with " + sfltoolBinary + " resetbtm (needs root)"}
		return r.res, nil
	}
	if _, ok, err := gate(r); !ok {
		return r.res, err
	}
	if ok, err := r.asked(); !ok {
		return r.res, err
	}
	out, err := runBTM(context.WithoutCancel(ctx), btmArgs(), start)
	if err != nil && errors.Is(err, errBTMNotStarted) {
		r.runs = append(r.runs, records.StartupRun{Form: "resetbtm", Exit: -1})
		return r.fail(ReasonRunError, err.Error())
	}
	r.runs = append(r.runs, records.StartupRun{Form: "resetbtm", Exit: out.Exit})
	first := firstLine(out.Stderr)
	switch {
	case err != nil:
		return r.fail(ReasonOutcomeUnknown, btmDetail("sfltool started, then: "+err.Error(), first))
	case out.TimedOut, out.Canceled, out.Signaled:
		return r.fail(ReasonOutcomeUnknown, btmDetail("sfltool was stopped before it ended", first))
	case out.Exit == 0:
		return r.end(StateDone, "", "")
	case btmAuthRefused(out):
		return r.fail(ReasonResetRefused, btmDetail(btmRefusedDetail, first))
	}
	return r.fail(ReasonOutcomeUnknown, btmDetail(fmt.Sprintf("sfltool ended with status %d", out.Exit), first))
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return strings.TrimSpace(s)
}

func btmDetail(a, b string) string {
	if b == "" {
		return a
	}
	return a + ": " + b
}
