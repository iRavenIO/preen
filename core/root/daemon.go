package root

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gitlab.com/koushamad/preen/core/launchd"
	"gitlab.com/koushamad/preen/core/records"
)

// launchctlBinary is the one program the root engine ever starts, by its
// absolute path. It is named here and nowhere else.
const launchctlBinary = "/bin/launchctl"

// systemDomain is what a label is put after to name a service of the system
// domain.
const systemDomain = "system/"

// validLabel is the check every launchctl call makes on its own, whoever
// calls. The rule lives in package launchd.
func validLabel(label string) error { return launchd.ValidLabel(label) }

// bootoutArgs is the whole argument list of the one command that stops a
// daemon.
func bootoutArgs(label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	return []string{verbBootout, systemDomain + label}, nil
}

// bootoutAgentArgs is the whole argument list of the one command that stops an
// agent of /Library/LaunchAgents: its service is in the graphical domain of
// the person, "gui/<uid>/<label>". The user id is the person's own, never one
// that a request names, and it must be an ordinary account's.
func bootoutAgentArgs(uid uint32, label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	if uid < minPersonUID {
		return nil, errors.New("root: the user id of an agent's domain is not an ordinary account's")
	}
	return []string{verbBootout, domainGUI + "/" + strconv.FormatUint(uint64(uid), 10) + "/" + label}, nil
}

// printArgs is the argument list of the question whether a service is loaded.
func printArgs(label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	return []string{verbPrint, systemDomain + label}, nil
}

// The verbs of launchctl that the root engine uses, and the system domain by
// its bare name. They are named in this file and nowhere else.
const (
	verbBootout       = "bootout"
	verbPrint         = "print"
	verbDisable       = "disable"
	verbEnable        = "enable"
	verbBootstrap     = "bootstrap"
	verbPrintDisabled = "print-disabled"
	domainSystem      = "system"
	domainGUI         = "gui"
)

// daemonForm is one of the forms the switch actions run.
type daemonForm int

const (
	formDisable daemonForm = iota
	formEnable
	formBootstrap
	formPrintDisabled
	formPrint
)

// caller says which action asks for a form. Each may run only its own forms.
type caller int

const (
	callerStop caller = iota
	callerDisable
	callerEnable
)

// callerVerbs are the verbs each caller may run: its own changing forms and
// the read forms.
var callerVerbs = map[caller]map[string]bool{
	callerStop:    {verbBootout: true, verbPrint: true},
	callerDisable: {verbDisable: true, verbBootout: true, verbPrint: true, verbPrintDisabled: true},
	callerEnable:  {verbEnable: true, verbBootstrap: true, verbPrint: true, verbPrintDisabled: true},
}

// disableArgs is the argument list that switches a daemon off for good, until
// it is enabled again.
func disableArgs(label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	return []string{verbDisable, systemDomain + label}, nil
}

// enableArgs is the argument list that takes the override of disable away.
func enableArgs(label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	return []string{verbEnable, systemDomain + label}, nil
}

// bootstrapArgs is the argument list that loads the plist that is named after
// the label, in the folder of the launch daemons, into the system domain.
func bootstrapArgs(label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	return []string{verbBootstrap, domainSystem, daemonFolder + "/" + label + ".plist"}, nil
}

// printDisabledArgs is the argument list of the question which services of the
// system domain are switched off or on by an override. It names no label.
func printDisabledArgs() []string { return []string{verbPrintDisabled, domainSystem} }

// formArgs builds the argument list of one form of the switch actions.
func formArgs(f daemonForm, label string) ([]string, error) {
	switch f {
	case formDisable:
		return disableArgs(label)
	case formEnable:
		return enableArgs(label)
	case formBootstrap:
		return bootstrapArgs(label)
	case formPrintDisabled:
		return printDisabledArgs(), nil
	case formPrint:
		return printArgs(label)
	}
	return nil, errors.New("root: unknown launchctl form")
}

// vetArgs says whether args is exactly one of the forms the root engine runs:
// bootout and print of one service of the system domain, disable and enable of
// one service, bootstrap of the plist named after a label, and print-disabled
// of the system domain, and only a form of the verbs the caller may run. The
// runner asks it right before it starts launchctl, so no other argument list
// can run whatever the caller built.
func vetArgs(c caller, args []string) error {
	if len(args) == 0 || !callerVerbs[c][args[0]] {
		return errors.New("root: this form is not one that the action may run")
	}
	bad := errors.New("root: this argument list is not one of the forms the root engine runs")
	label := func(domain string) (string, bool) {
		l, ok := strings.CutPrefix(domain, systemDomain)
		return l, ok && validLabel(l) == nil
	}
	switch len(args) {
	case 2:
		switch args[0] {
		case verbBootout, verbPrint, verbDisable, verbEnable:
			if _, ok := label(args[1]); ok {
				return nil
			}
		case verbPrintDisabled:
			if args[1] == domainSystem {
				return nil
			}
		}
	case 3:
		if args[0] == verbBootstrap && args[1] == domainSystem {
			if l, ok := strings.CutSuffix(strings.TrimPrefix(args[2], daemonFolder+"/"), ".plist"); ok &&
				strings.HasPrefix(args[2], daemonFolder+"/") && validLabel(l) == nil {
				return nil
			}
		}
	}
	return bad
}

// vetAgentArgs says whether args is exactly the one form of the graphical
// domain, "bootout gui/<uid>/<label>", for the user id uid and for the action
// that stops. uid is the person's own: the form is never accepted for another
// user id, however ordinary it looks, and vetArgs, which does not know the
// person, accepts none of this shape.
func vetAgentArgs(c caller, uid uint32, args []string) error {
	bad := errors.New("root: this argument list is not the one form that stops an agent of the person")
	if c != callerStop || uid < minPersonUID || len(args) != 2 || args[0] != verbBootout {
		return bad
	}
	got, label, ok := agentTarget(args[1])
	if !ok || got != uid || validLabel(label) != nil {
		return bad
	}
	return nil
}

// agentTarget splits "gui/<uid>/<label>" into its user id and label. The user
// id must be the plain decimal number: no sign, no leading zero, no space.
func agentTarget(domain string) (uid uint32, label string, ok bool) {
	rest, found := strings.CutPrefix(domain, domainGUI+"/")
	if !found {
		return 0, "", false
	}
	num, label, found := strings.Cut(rest, "/")
	if !found || num == "" || label == "" {
		return 0, "", false
	}
	n, err := strconv.ParseUint(num, 10, 32)
	if err != nil || strconv.FormatUint(n, 10) != num {
		return 0, "", false
	}
	return uint32(n), label, true
}

// parsePrintPath finds the path of the plist a service was loaded from in the
// text of launchctl print. The rule lives in package launchd.
func parsePrintPath(text string) (string, bool) { return launchd.ParsePrintPath(text) }

// stopOrNot says whether the daemon of a checked plist is loaded from that
// plist. It returns loaded false when the service is not loaded, and a problem
// when it cannot be told or the service was loaded from somewhere else.
func loadedFromPlist(ctx context.Context, t *target) (bool, *problem) {
	return loadedFor(ctx, callerStop, t)
}

// loadedFor is loadedFromPlist asked for by the action c.
func loadedFor(ctx context.Context, c caller, t *target) (bool, *problem) {
	if err := validLabel(t.label); err != nil {
		return false, problemf(ReasonLabel, "%v", err)
	}
	loaded, path, err := launchctlLoaded(ctx, c, t.label)
	switch {
	case err != nil && ctx.Err() != nil:
		return false, problemf(ReasonCancelled, "the caller stopped waiting")
	case err != nil:
		return false, problemf(ReasonLoadedUnknown, "whether %s is loaded could not be found out: %v", t.label, err)
	case !loaded:
		return false, nil
	}
	if want := t.physFolder + "/" + t.name; path != want {
		return true, problemf(ReasonLoadedElsewhere, "the service %s is loaded from %q, not from the plist that was checked (%s)", t.label, path, want)
	}
	return true, nil
}

// daemonFolder is the folder whose plists name the daemons that can be stopped.
const daemonFolder = "/Library/LaunchDaemons"

// StopDaemon asks launchctl to stop one launch daemon of an app, as
// "launchctl bootout system/<label>". The label must be the Label of a plist
// that passes every check of RemoveSystemFile for the same bundle id: the
// plist is named after the label, so the label is the file name without
// ".plist". Nothing is removed.
func StopDaemon(ctx context.Context, log Logger, id, label string, o Options) (Result, error) {
	if log == nil && !o.DryRun {
		return Result{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	path := daemonFolder + "/" + label + ".plist"
	r := newRun(log, ActionStopDaemon, id, path, label)
	if o.DryRun {
		return r.dryStop(ctx, id, label, path)
	}
	person, ok, err := r.gate()
	if !ok {
		return r.res, err
	}
	if ok, err := r.asked(); !ok {
		return r.res, err
	}
	t, pr := inspect(ctx, id, path, person, false)
	if pr != nil {
		return r.refuseOrCancel(pr)
	}
	if t.label != label {
		return r.refuse(ReasonLabel, fmt.Sprintf("the label %q is not the label of the plist of %s", label, id))
	}
	loaded, pr := loadedFromPlist(ctx, t)
	if pr != nil {
		return r.refuseOrCancel(pr)
	}
	if !loaded {
		return r.end(StateDone, "", "the daemon is not loaded, so there was nothing to stop")
	}
	return r.stop(ctx, t)
}

// refuseOrCancel ends the action for a problem of a check. A cancelled wait,
// a move that is not a plain rename on one volume and a move that went wrong
// are failures; anything else is a refusal.
func (r *run) refuseOrCancel(p *problem) (Result, error) {
	switch p.reason {
	case ReasonCancelled, ReasonOtherVolume, ReasonMoveFailed, ReasonMoveDenied, ReasonNotGiven:
		return r.fail(p.reason, p.detail)
	}
	return r.refuse(p.reason, p.detail)
}

func (r *run) dryStop(ctx context.Context, id, label, path string) (Result, error) {
	person, why := resolvePerson()
	if why != "" {
		r.res.State, r.res.Reason, r.res.Detail = StateRefused, ReasonNoPerson, why
		return r.res, nil
	}
	t, pr := inspect(ctx, id, path, person, false)
	if pr != nil {
		r.res.State, r.res.Reason, r.res.Detail = StateRefused, pr.reason, pr.detail
		return r.res, nil
	}
	if t.label != label {
		r.res.State, r.res.Reason = StateRefused, ReasonLabel
		r.res.Detail = fmt.Sprintf("the label %q is not the label of the plist of %s", label, id)
		return r.res, nil
	}
	r.res.State = StateWould
	r.res.Steps = []string{fmt.Sprintf("stop the launch daemon %s with launchctl bootout %s%s", label, systemDomain, label)}
	return r.res, nil
}

// stop runs launchctl bootout for the label of a checked plist and writes the
// outcome line. The asked line of the action is already written. The callers
// have seen the daemon loaded. After any answer of launchctl, status 0 or not,
// the state is read until the job is gone: launchd may answer that it is busy
// stopping it. The result follows what that read says, and the record keeps the
// run with its exit status.
func (r *run) stop(ctx context.Context, t *target) (Result, error) {
	args, aerr := bootoutArgs(t.label)
	if aerr != nil {
		return r.refuse(ReasonLabel, aerr.Error())
	}
	exit, tail, err := launchctlBootout(ctx, callerStop, t.label)
	rec := records.StartupRun{Form: formText(args), Exit: exit}
	if err != nil {
		rec.Exit = -1
	}
	r.runs = append(r.runs, rec)
	switch {
	case err != nil && ctx.Err() != nil:
		return r.fail(ReasonCancelled, "the caller stopped waiting")
	case err != nil:
		return r.fail(ReasonRunError, err.Error())
	}
	switch waitDaemonGone(ctx, callerStop, t.label) {
	case launchd.WaitCancelled:
		return r.fail(ReasonCancelled, "The caller stopped waiting. launchd was asked to stop it, and it is not known whether it stopped")
	case launchd.WaitUnknown:
		if exit != 0 {
			return r.fail(ReasonStopFailed, stopStatus(exit, tail))
		}
		return r.fail(ReasonUnverified, "launchd took the request to stop it, and its state could not be read to say whether it stopped")
	case launchd.WaitListed:
		if exit != 0 {
			return r.fail(ReasonStopFailed, stopStatus(exit, tail))
		}
		return r.fail(ReasonStopFailed, stillListed)
	}
	r.res.Stopped = true
	if exit != 0 {
		return r.end(StateDone, "", fmt.Sprintf("launchctl ended with status %d, and launchd no longer lists it", exit))
	}
	return r.end(StateDone, "", "")
}

// stopUnsure marks a stop whose outcome is not known: the request was taken or
// the caller stopped waiting, and nobody saw whether the job went.
const stopUnsure = "whether it stopped"

// notStoppedText says in one sentence that is true why a request ends after a
// stop: what the label did not do and what is then left alone. A stop whose
// outcome is not known is not called "not stopped".
func notStoppedText(what, label, then, failed string) string {
	if strings.Contains(failed, stopUnsure) {
		return fmt.Sprintf("%s%s: it is not known whether it stopped, so %s: %s", what, label, then, failed)
	}
	return fmt.Sprintf("%s%s was not stopped, so %s: %s", what, label, then, failed)
}

// stopStatus is what a stop says when launchctl ended with a status and the job
// is still there or its state could not be read.
func stopStatus(exit int, tail string) string {
	detail := fmt.Sprintf("launchctl ended with status %d", exit)
	if tail != "" {
		detail += ": " + tail
	}
	return detail
}

// stillListed is what a stop says when launchd took the request and still
// lists the job after the wait. The record keeps the runs.
const stillListed = "launchd was asked to stop it and still lists it; nothing was moved"

// waitDaemonGone reads whether the system domain still has the service, every
// 250 ms for at most 25 seconds, until it is gone (package launchd). It reads
// and changes nothing else.
func waitDaemonGone(ctx context.Context, c caller, label string) launchd.Waited {
	return launchd.StopWaiter().Gone(ctx, func(ctx context.Context) launchd.Seen {
		loaded, _, err := launchctlLoaded(ctx, c, label)
		switch {
		case err != nil:
			return launchd.SeenUnknown
		case loaded:
			return launchd.SeenListed
		}
		return launchd.SeenGone
	})
}

// stopForRemoval stops the daemon of a plist that is about to be moved, as an
// action of its own with its own asked and outcome lines. The gate of the
// calling action has passed and the plist was checked. It returns a sentence
// when the daemon was not stopped, and an error when a line of the log could
// not be written.
func stopForRemoval(ctx context.Context, log Logger, t *target) (failed string, err error) {
	r := newRun(log, ActionStopDaemon, t.id, t.logicalPath(), t.label)
	r.res.Person = t.person.UID()
	if ok, err := r.asked(); !ok {
		return r.res.Detail, err
	}
	res, err := r.stop(ctx, t)
	if res.State != StateDone {
		return strings.TrimSpace(res.Reason + ": " + res.Detail), err
	}
	return "", err
}
