package root

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// launchctlBinary is the one program the root engine ever starts, by its
// absolute path. It is named here and nowhere else.
const launchctlBinary = "/bin/launchctl"

// systemDomain is what a label is put after to name a service of the system
// domain.
const systemDomain = "system/"

// The label limits of a daemon that is stopped or asked about.
const (
	maxLabel      = 200
	minLabelParts = 3
)

// validLabel is the check every launchctl call makes on its own, whoever
// calls: a label is not empty, has only letters, digits, dots, hyphens and
// underscores, has at least three dot-separated parts and at most 200 bytes.
// An empty label would name the whole system domain.
func validLabel(label string) error {
	switch {
	case label == "":
		return errors.New("the label is empty")
	case len(label) > maxLabel:
		return fmt.Errorf("the label is longer than %d bytes", maxLabel)
	case !allIDChars(label):
		return errors.New("the label has a character that is not a letter, a digit, a dot, a hyphen or an underscore")
	}
	parts := strings.Split(label, ".")
	for _, p := range parts {
		if p == "" {
			return errors.New("the label has an empty part")
		}
	}
	if len(parts) < minLabelParts {
		return fmt.Errorf("the label has fewer than %d parts", minLabelParts)
	}
	return nil
}

// bootoutArgs is the whole argument list of the one command that stops a
// daemon.
func bootoutArgs(label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	return []string{"bootout", systemDomain + label}, nil
}

// printArgs is the argument list of the question whether a service is loaded.
func printArgs(label string) ([]string, error) {
	if err := validLabel(label); err != nil {
		return nil, err
	}
	return []string{"print", systemDomain + label}, nil
}

// parsePrintPath finds the path of the plist a service was loaded from in the
// text of launchctl print. Only the line "path = ..." one level inside the
// service's own block counts, so a path deeper in the text, such as one of an
// endpoint, is never taken for it. It is not found when there is no such line,
// or more than one.
func parsePrintPath(text string) (string, bool) {
	found, path := 0, ""
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") || strings.HasPrefix(line, "\t ") {
			continue
		}
		rest, ok := strings.CutPrefix(line, "\tpath = ")
		if !ok {
			continue
		}
		found++
		path = strings.TrimRight(rest, "\r ")
	}
	if found != 1 || path == "" {
		return "", false
	}
	return path, true
}

// stopOrNot says whether the daemon of a checked plist is loaded from that
// plist. It returns loaded false when the service is not loaded, and a problem
// when it cannot be told or the service was loaded from somewhere else.
func loadedFromPlist(ctx context.Context, t *target) (bool, *problem) {
	if err := validLabel(t.label); err != nil {
		return false, problemf(ReasonLabel, "%v", err)
	}
	loaded, path, err := launchctlLoaded(ctx, t.label)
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
	case ReasonCancelled, ReasonOtherVolume, ReasonMoveFailed, ReasonNotGiven:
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
// outcome line. The asked line of the action is already written.
func (r *run) stop(ctx context.Context, t *target) (Result, error) {
	if _, err := bootoutArgs(t.label); err != nil {
		return r.refuse(ReasonLabel, err.Error())
	}
	exit, tail, err := launchctlBootout(ctx, t.label)
	switch {
	case err != nil && ctx.Err() != nil:
		return r.fail(ReasonCancelled, "the caller stopped waiting")
	case err != nil:
		return r.fail(ReasonRunError, err.Error())
	case exit != 0:
		detail := fmt.Sprintf("launchctl ended with status %d", exit)
		if tail != "" {
			detail += ": " + tail
		}
		return r.fail(ReasonStopFailed, detail)
	}
	r.res.Stopped = true
	return r.end(StateDone, "", "")
}

// stopForRemoval stops the daemon of a plist that is about to be moved, as an
// action of its own with its own asked and outcome lines. The gate of the
// calling action has passed and the plist was checked. It returns a sentence
// when the daemon was not stopped, and an error when a line of the log could
// not be written.
func stopForRemoval(ctx context.Context, log Logger, t *target) (failed string, err error) {
	r := newRun(log, ActionStopDaemon, t.id, t.logicalPath(), t.label)
	r.res.Person = t.person.UID
	if ok, err := r.asked(); !ok {
		return r.res.Detail, err
	}
	res, err := r.stop(ctx, t)
	if res.State != StateDone {
		return strings.TrimSpace(res.Reason + ": " + res.Detail), err
	}
	return "", err
}
