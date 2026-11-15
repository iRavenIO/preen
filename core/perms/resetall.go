package perms

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/records"
)

// Reasons of a reset of all that macOS holds for an id, besides those of reset.go.
const (
	ReasonNotTopLevel   = "not-top-level"
	ReasonSeveralCopies = "several-copies"
	ReasonBadID         = "bad-id"
	ReasonIndexUnsure   = "index-incomplete"
)

// ServiceAll is the word tccutil takes for every service of one app. It is not
// in the service table, so that ResetApp can never be given it.
const ServiceAll = "All"

// ResetAllApp resets every privacy decision macOS holds for one app, with
// `tccutil reset All <id>`. It is for an app whose privacy databases could not
// be read, so that no list of services exists (design open point 5).
//
// It takes no id from its caller. The app is found in a snapshot the engine took,
// by its key; the installed apps are read again, and the app must still be at
// the same folder, be a top-level app, and be the only installed bundle that
// carries its id, as its own or as a nested one. The id handed to tccutil is the
// bundle id of that fresh read. An id that is not shaped like a bundle id, starts
// with "-", is Apple's or Preen's, belongs to a protected app or is generic is
// refused, and so is any reset as root. The program is run through the same
// checked runner as ResetApp, with the fixed list `reset All <id>`.
//
// A line "asked" with the service All is written before the run and an outcome
// line after it, with verified unknown: the databases could not be read, so
// nothing can be read back. With DryRun nothing is run and no line is written;
// the command is named in Would. An error means no usable answer, as for
// ResetApp; one that wraps ErrLog comes with a result.
func ResetAllApp(ctx context.Context, l Logger, snapshotID, appKey string, o ResetOptions) (ResetResult, error) {
	if l == nil && !o.DryRun {
		return ResetResult{}, errors.New("perms: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return ResetResult{}, err
	}
	res := ResetResult{DryRun: o.DryRun, AppKey: appKey}
	refuse := func(reason, detail string) (ResetResult, error) {
		res.State, res.Reason, res.Detail = ResetRefused, reason, detail
		return res, nil
	}
	if effectiveUID() == 0 {
		return refuse(ReasonRoot, "a reset is made as the person, never as root")
	}
	snap, ok := Find(snapshotID)
	if !ok || keepClock().Sub(snap.Taken) > keepFor {
		return refuse(ReasonStale, "the list is unknown or out of date: look again")
	}
	var app *AppRef
	for i := range snap.Apps {
		if snap.Apps[i].Key == appKey {
			app = &snap.Apps[i]
		}
	}
	if app == nil {
		return refuse(ReasonNotInSnapshot, "this app is not in the list")
	}
	res.App = app.Name

	index := o.Index
	if index == nil {
		index = func(ctx context.Context) (AppIndex, error) { return apps.Build(ctx) }
	}
	ix, err := index(ctx)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return ResetResult{}, cerr
		}
		return refuse(ReasonStale, "the list of installed apps could not be read again")
	}
	if !ix.Complete() {
		return refuse(ReasonIndexUnsure, "the list of installed apps is not complete, so it is not known that no other copy carries the id")
	}
	var fresh *apps.App
	own := ix.ByID(app.ID)
	for i := range own {
		if own[i].Path == app.Path {
			fresh = &own[i]
		}
	}
	switch {
	case fresh == nil:
		return refuse(ReasonChangedApp, "the app is not the one the list showed")
	case fresh.Depth > 1:
		return refuse(ReasonNotTopLevel, "the app is not a top-level app")
	case len(own) > 1:
		return refuse(ReasonSeveralCopies, "another installed copy carries the same id")
	}
	for _, other := range ix.Apps() {
		if other.Path == fresh.Path {
			continue
		}
		for _, n := range other.NestedIDs {
			if strings.EqualFold(n, fresh.BundleID) {
				return refuse(ReasonSeveralCopies, "another installed bundle carries the same id")
			}
		}
	}
	id := fresh.BundleID
	switch {
	case id == "", strings.HasPrefix(id, "-"), !validBundleID(id), !cleanText(id):
		return refuse(ReasonBadID, "the app's id is not one that may be reset")
	case isAppleID(id):
		return refuse(WhyApple, "an Apple app is never reset")
	case isPreenID(id):
		return refuse("preen", "Preen's own permissions are never reset")
	case o.protected(id):
		return refuse(ReasonProtected, "a protected app keeps its permissions; change them in the tool")
	case o.generic(id):
		return refuse(ReasonGeneric, "the id is one that many apps share")
	}

	args := resetArgs(ServiceAll, id)
	item := ResetItem{Key: ServiceAll, Service: ServiceAll, BundleID: id, Args: args, Exit: -1, Pane: PanePrivacy}
	if o.DryRun {
		item.State = ResetDone
		item.Would = "tccutil " + strings.Join(args, " ")
		item.Detail = "dry run: nothing was run"
		res.Items = []ResetItem{item}
		finishReset(&res)
		return res, nil
	}
	line := func(state records.PermissionState, verified string) records.PermissionRecord {
		r := records.PermissionRecord{Action: ActionReset, State: state, Plan: o.Plan, App: app.Name, AppKey: appKey,
			BundleID: id, Service: ServiceAll, Via: records.ViaPerson, Args: item.Args, Verified: verified,
			Reason: item.Reason, Detail: item.Detail}
		if o.Plan == "" {
			r.Snapshot = snapshotID
		}
		if item.Ran {
			e := item.Exit
			r.Exit = &e
		}
		return r
	}
	if err := ctx.Err(); err != nil {
		return ResetResult{}, err
	}
	if aerr := l.AppendPermission(line(records.PermissionAsked, "")); aerr != nil {
		item.State, item.Reason = ResetFailed, ReasonLogFailed
		item.Detail = "the operations log could not be written, so nothing was run: " + aerr.Error()
		item.Args = nil
		res.Items = []ResetItem{item}
		finishReset(&res)
		res.Reason, res.Detail = ReasonLogFailed, item.Detail
		return res, fmt.Errorf("%w: %v", ErrLog, aerr)
	}
	out, rerr := runTccutil(ctx, ServiceAll, id)
	switch {
	case rerr != nil:
		item.State, item.Reason, item.Detail = ResetFailed, ReasonNoProgram, ReasonText(ReasonNoProgram)
	case out.Bad:
		item.Ran, item.Exit = true, -1
		item.State, item.Reason, item.Detail = ResetFailed, ReasonResetFailed, "tccutil did not end well"
	case out.Exit != 0:
		item.Ran, item.Exit = true, out.Exit
		item.State, item.Reason, item.Detail = ResetFailed, ReasonResetFailed, firstLine(out.Stderr, out.Stdout)
	default:
		item.Ran, item.Exit = true, 0
		item.State = ResetDone
		item.Verified = records.VerifiedUnknown
		item.Reason = ReasonUnverified
		item.Detail = "macOS took the reset; the privacy databases could not be read, so Preen could not check it"
	}
	state := records.PermissionDone
	if item.State == ResetFailed {
		state = records.PermissionFailed
	}
	verified := ""
	if item.Ran && item.State == ResetDone {
		verified = records.VerifiedUnknown
	}
	werr := l.AppendPermission(line(state, verified))
	if werr != nil {
		item.Detail += "; the operations log could not be written: " + werr.Error()
	}
	res.Items = []ResetItem{item}
	finishReset(&res)
	if werr != nil {
		return res, fmt.Errorf("%w: %v", ErrLog, werr)
	}
	return res, nil
}
