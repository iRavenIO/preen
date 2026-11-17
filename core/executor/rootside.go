package executor

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/plan"
)

// The person's side of an uninstall that the root engine finishes (part 8, design
// 6.2 and 6.3). For an app of the plan's RootApps this executor runs the quit
// phase, the home parts and the settings step, and never touches the bundle. The
// run then says, per app, whether its side ended well enough for the bundle to
// go: the root plan runs only when every such app is ready (ruling 29).

// RootAppReport is what became of the person's side of one app that goes to
// root.
type RootAppReport struct {
	AppKey, Name, BundleID, BundlePath string
	// Ready is true when every home part of the app went (a dry run: would go),
	// the app does not run, and its settings step is done. Reason is then empty.
	Ready bool
	// Reason is why not: the reason of the quit that was refused, app-incomplete
	// for a home part that did not go, cancelled or log-failed. Detail is the
	// sentence for the person.
	Reason, Detail string
	// What the run really did, for RootNote: the jobs stopped, the permissions
	// reset, and whether part of the data went to the Trash or was deleted.
	Stopped []string
	Reset   []string
	Trashed bool
	Deleted bool
}

// RootReady says whether every app that goes to root is ready: the rule that lets
// the root plan run. A summary with no such app is ready.
func (s Summary) RootReady() bool {
	for _, a := range s.RootApps {
		if !a.Ready {
			return false
		}
	}
	return true
}

// FirstNotReady returns the first app, in plan order, whose side did not end well.
func (s Summary) FirstNotReady() (RootAppReport, bool) {
	for _, a := range s.RootApps {
		if !a.Ready {
			return a, true
		}
	}
	return RootAppReport{}, false
}

// RootSkipDetail is the sentence for every root item when the root part is
// skipped because an app's side did not end well: it names that app and the real
// cause, by the reason of its report.
func RootSkipDetail(a RootAppReport) string {
	why := a.Detail
	if why == "" {
		why = a.Reason
	}
	var lead string
	switch a.Reason {
	case ReasonAppIncomplete:
		lead = fmt.Sprintf("the files of %s in your home did not all go (%s)", a.Name, why)
	case ReasonOwnerRunning:
		lead = fmt.Sprintf("%s is running (%s)", a.Name, why)
	case ReasonCancelled:
		lead = fmt.Sprintf("the run was stopped before %s was finished", a.Name)
	case ReasonLogFailed:
		lead = fmt.Sprintf("the operations log could not be written while %s was handled", a.Name)
	case ReasonChanged, ReasonProtected, ReasonNeedsAdmin, ReasonSystemExtension, ReasonOtherDevice, ReasonBundleUnknown,
		string(plan.ReasonOtherPerson), string(plan.ReasonMacOS):
		lead = fmt.Sprintf("the app %s is not the one that was planned (%s)", a.Name, why)
	default:
		lead = fmt.Sprintf("%s could not be handled (%s)", a.Name, why)
	}
	return lead + ", so nothing was moved as administrator"
}

// RootNote is the report text of an app whose root part failed or was skipped
// (design 6.3, last paragraph): it was not uninstalled, and what this run did to
// it is said, the home files that went to the Trash included. why is the sentence
// for the root side (the bundle's detail, or RootSkipDetail); it may be empty.
// Nothing is returned for an app whose bundle went: the caller does not call it
// then.
//
//	not uninstalled; <why>; its jobs were stopped: ...; its permissions were reset
//	(...), so it will ask again when opened; part of its data is in the Trash
func RootNote(a RootAppReport, why string) string {
	done := doneTextWith(a.Stopped, a.Reset, a.Trashed, a.Deleted, true)
	switch {
	case done == "" && why == "":
		return "not uninstalled"
	case done == "":
		return "not uninstalled; " + why
	case why == "":
		return done
	}
	return "not uninstalled; " + why + strings.TrimPrefix(done, "not uninstalled")
}

// rootRecheck asks again what the plan asked about the bundle of a root app,
// through fresh handles: only the needs-admin verdict and the Finder route are
// lifted, every other doubt (another id or identity, Apple, Preen, the engine,
// a system extension, another device, another person's app, an app macOS keeps)
// is a refusal. It returns the reason and the detail, or "".
func (r *run) rootRecheck(ra plan.RootAppPlan) (string, string) {
	if r.e.d.InspectBundle == nil || r.e.d.EngineExe == nil {
		return ReasonBundleUnknown, "the bundle cannot be looked at again"
	}
	f, err := r.e.d.InspectBundle(ra.BundlePath)
	if err != nil {
		return ReasonBundleUnknown, "the bundle cannot be looked at again: " + err.Error()
	}
	exe, err := r.e.d.EngineExe()
	if err != nil {
		return ReasonBundleUnknown, "the program that runs this engine cannot be told: " + err.Error()
	}
	if reason, detail := plan.RootBundleVerdict(ra.Item, f, exe); reason != "" {
		return string(reason), detail
	}
	return "", ""
}

// whileRunning asks again, right before the permissions of a root app are reset,
// whether the app runs again or anything runs from inside its bundle, as the
// person's own bundle step does. A dry run does not ask: the quit is assumed.
func (r *run) rootStillRuns(ctx context.Context, ra plan.RootAppPlan) (string, string) {
	if r.dryRun {
		return "", ""
	}
	if reason, detail := r.recheckQuit(ctx, ra.AppKey); reason != "" {
		return reason, detail
	}
	resolved := ra.BundlePath
	if rp, err := filepath.EvalSymlinks(filepath.Dir(ra.BundlePath)); err == nil {
		resolved = filepath.Join(rp, filepath.Base(ra.BundlePath))
	}
	if reason := r.appRecheck(ra.Item, resolved); reason != "" {
		return reason, "something of the app runs from inside its bundle"
	}
	if len(ra.Item.Owners) > 0 && r.e.d.Owners != nil {
		running, who, err := r.e.d.Owners(ra.Item.Owners)
		switch {
		case err != nil:
			return ReasonOwnerUnknown, "could not tell whether the app runs: " + err.Error()
		case running:
			return ReasonOwnerRunning, who + " is running"
		}
	}
	return "", ""
}

// rootSide ends the person's side of every app that goes to root, after every
// home part has had its turn, in two passes (ruling 29).
//
// Pass 1 decides, for every root app, whether it is ready up to the settings
// step and changes nothing: no log failure, no cancel, the quit was not refused,
// every home part went, the app does not run again, and its bundle is still the
// one the plan saw. "Went" is the person's own rule for a bundle (noteApp): a
// part moved to the Trash or deleted, already gone or on the ignore list counts.
//
// Only when every app passed does pass 2 run the settings steps (the permission
// reset cannot be undone). If one app is not ready no permission of any root app
// is reset, every app is reported not ready, and the detail names the app that
// held the run back. A settings step that fails for one app makes that app not
// ready; the others keep their state, and each report says what was reset.
func (r *run) rootSide(ctx context.Context, p *plan.Plan, logErr error) []RootAppReport {
	reports := make([]RootAppReport, len(p.RootApps))
	notReady := func(i int, reason, detail string) {
		reports[i].Ready, reports[i].Reason, reports[i].Detail = false, reason, detail
	}
	// Pass 1: nothing is changed.
	for i, ra := range p.RootApps {
		key := ra.AppKey
		reports[i] = RootAppReport{AppKey: key, Name: ra.Name, BundleID: ra.BundleID, BundlePath: ra.BundlePath}
		switch {
		case logErr != nil || r.logErr != nil:
			notReady(i, ReasonLogFailed, "the operations log could not be written")
			continue
		case ctx.Err() != nil:
			notReady(i, ReasonCancelled, "the run was stopped")
			continue
		}
		if b, blocked := r.u.blocked[key]; blocked {
			notReady(i, b.reason, b.detail)
			continue
		}
		if r.incomplete[key] {
			notReady(i, ReasonAppIncomplete, "a file of the app in your home was not removed")
			continue
		}
		if reason, detail := r.rootStillRuns(ctx, ra); reason != "" {
			notReady(i, reason, detail)
			continue
		}
		if reason, detail := r.rootRecheck(ra); reason != "" {
			notReady(i, reason, detail)
			continue
		}
		reports[i].Ready = true
	}
	first := -1
	for i := range reports {
		if !reports[i].Ready {
			first = i
			break
		}
	}
	if first >= 0 {
		held := reports[first]
		for i := range reports {
			if reports[i].Ready {
				notReady(i, ReasonAppIncomplete, RootSkipDetail(held))
			}
		}
	} else {
		// Pass 2: the settings steps. Each is asked again whether the app runs and
		// whether its bundle is the same, right before its own reset.
		for i, ra := range p.RootApps {
			if logErr != nil || r.logErr != nil {
				notReady(i, ReasonLogFailed, "the operations log could not be written")
				continue
			}
			if ctx.Err() != nil {
				notReady(i, ReasonCancelled, "the run was stopped")
				continue
			}
			if reason, detail := r.rootStillRuns(ctx, ra); reason != "" {
				notReady(i, reason, detail)
				continue
			}
			if reason, detail := r.rootRecheck(ra); reason != "" {
				notReady(i, reason, detail)
				continue
			}
			a := plan.Accepted{Item: ra.Item, Action: plan.ActionTrash}
			if _, stop := r.settings(ctx, a); stop != nil {
				notReady(i, stop.Reason, "its settings step did not finish: "+stop.Detail)
				continue
			}
			if reason, detail := r.rootStillRuns(ctx, ra); reason != "" {
				notReady(i, reason, detail)
			}
		}
	}
	for i, ra := range p.RootApps {
		key := ra.AppKey
		reports[i].Stopped = append([]string(nil), r.u.jobsStopped[key]...)
		reports[i].Reset = append([]string(nil), r.u.resetDone[key]...)
		reports[i].Trashed, reports[i].Deleted = r.u.trashed[key], r.u.deleted[key]
	}
	return reports
}
