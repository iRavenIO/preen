package perms

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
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
	// ReasonBadPath is a bundle path that is not clean and absolute.
	ReasonBadPath = "bad-path"
	// ReasonDatabasesReadable refuses All when both privacy databases can be
	// read: the precise reset of each service (ResetApp) is used then.
	ReasonDatabasesReadable = "databases-readable"
)

// ServiceAll is the word tccutil takes for every service of one app. It is not
// in the service table, so that ResetApp can never be given it.
const ServiceAll = "All"

// helpersNote is said in the detail of every result of a reset of all.
const helpersNote = "only the app's own id was reset; permissions of its helpers may remain, see Privacy and Security"

// ResetAllApp resets every privacy decision macOS holds for one app, with
// `tccutil reset All <id>`. It is for an app whose privacy databases could not
// be read, so that no list of services exists (design open point 5).
//
// It takes no id from its caller. The bundle path is only a lookup key: the
// installed apps are read afresh, and the path must be clean and absolute and
// be the path of exactly one app of a complete read. That app must be one the
// scanner offers (apps.App.Offered), and no other installed bundle may carry its
// id, as its own or as a nested one. The id handed to tccutil is the bundle id
// of that fresh read; ExpectID, when set, must equal it. An id that is not
// shaped like a bundle id, starts with "-", is Apple's or Preen's, belongs to a
// protected app or is generic is refused, and so is any reset as root. The
// program is run through the same checked runner as ResetApp, with the fixed
// list `reset All <id>`.
//
// Both privacy databases are read here. When both can be read the reset is
// refused (ReasonDatabasesReadable): ResetApp resets the services the app holds
// and checks the result, and All would reach more than the person confirmed.
//
// A line "asked" with the service All is written before the run and an outcome
// line after it, with verified unknown: the databases could not be read, so
// nothing can be read back. With DryRun nothing is run and no line is written;
// the command is named in Would. Only the main id is reset: the detail says that
// the permissions of its helpers may remain. An error means no usable answer, as
// for ResetApp; one that wraps ErrLog comes with a result.
func ResetAllApp(ctx context.Context, l Logger, bundlePath string, o ResetOptions) (ResetResult, error) {
	if l == nil && !o.DryRun {
		return ResetResult{}, errors.New("perms: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return ResetResult{}, err
	}
	res := ResetResult{DryRun: o.DryRun}
	refuse := func(reason, detail string) (ResetResult, error) {
		res.State, res.Reason, res.Detail = ResetRefused, reason, detail
		return res, nil
	}
	if effectiveUID() == 0 {
		return refuse(ReasonRoot, "a reset is made as the person, never as root")
	}
	if bundlePath == "" || !filepath.IsAbs(bundlePath) || filepath.Clean(bundlePath) != bundlePath || !cleanText(bundlePath) {
		return refuse(ReasonBadPath, "the app's folder is not a clean absolute path")
	}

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
	matches := 0
	all := ix.Apps()
	for i := range all {
		if all[i].Path == bundlePath {
			fresh = &all[i]
			matches++
		}
	}
	switch {
	case fresh == nil:
		return refuse(ReasonChangedApp, "no installed app is at this folder")
	case matches > 1:
		return refuse(ReasonSeveralCopies, "several installed apps are at this folder")
	case !fresh.Offered():
		return refuse(ReasonNotTopLevel, "the app is not one that is offered as an app")
	}
	res.App = fresh.Name
	if o.ExpectID != "" && !strings.EqualFold(o.ExpectID, fresh.BundleID) {
		return refuse(ReasonChangedApp, "the app at this folder is not the one that was planned")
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
	own := ix.ByID(id)
	if len(own) != 1 || own[0].Path != fresh.Path {
		return refuse(ReasonSeveralCopies, "another installed copy carries the same id")
	}
	for _, other := range all {
		if other.Path == fresh.Path {
			continue
		}
		for _, n := range other.NestedIDs {
			if strings.EqualFold(n, id) {
				return refuse(ReasonSeveralCopies, "another installed bundle carries the same id")
			}
		}
	}

	person, system := o.Person, o.System
	if person == nil {
		person = func(ctx context.Context) TCCResult { return ReadTCC(ctx, PersonDB) }
	}
	if system == nil {
		system = func(ctx context.Context) TCCResult { return ReadTCC(ctx, SystemDB) }
	}
	if p, s := person(ctx), system(ctx); p.State == StateOK && s.State == StateOK {
		return refuse(ReasonDatabasesReadable, "the privacy databases can be read, so each permission is reset and checked on its own")
	}
	if err := ctx.Err(); err != nil {
		return ResetResult{}, err
	}

	args := resetArgs(ServiceAll, id)
	item := ResetItem{Key: ServiceAll, Service: ServiceAll, BundleID: id, Args: args, Exit: -1, Pane: PanePrivacy}
	if o.DryRun {
		item.State = ResetDone
		item.Would = "tccutil " + strings.Join(args, " ")
		item.Detail = "dry run: nothing was run; " + helpersNote
		res.Items = []ResetItem{item}
		finishReset(&res)
		return res, nil
	}
	line := func(state records.PermissionState, verified string) records.PermissionRecord {
		r := records.PermissionRecord{Action: ActionReset, State: state, Plan: o.Plan, App: fresh.Name,
			BundleID: id, Service: ServiceAll, Via: records.ViaPerson, Args: item.Args, Verified: verified,
			Reason: item.Reason, Detail: item.Detail}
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
		item.Detail = "macOS took the reset; the privacy databases could not be read, so Preen could not check it; " + helpersNote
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
