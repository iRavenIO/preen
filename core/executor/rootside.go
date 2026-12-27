package executor

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/iRavenIO/preen/core/plan"
)

// The person's side of an uninstall that the root engine finishes. For an app of the plan's RootApps this executor runs the quit
// phase and stops the person's jobs of the app, and never touches the bundle.
// The root part then moves the bundle (RootStep). Only when it did, the home
// parts and the settings step of the app run; when it did not run or did not move
// the bundle, they do not run and are refused as app-stays.

// RootStep runs the root part of the plan. The executor calls it once, after the
// quit phase and the person's items of every app that does not go to root, with
// one report for each app that goes to root, in plan order. Ready says whether the
// app may go to root: when any report is not ready, the callee does not run the
// root part. It returns the app keys whose bundle the root part moved (in a dry
// run: would move). It must not return before the root part has ended.
type RootStep func(ctx context.Context, apps []RootAppReport) (moved map[string]bool)

// RootAppReport is what became of the person's side of one app that goes to
// root.
type RootAppReport struct {
	AppKey, Name, BundleID, BundlePath string
	// Ready is true when the app may go to root: the log works, the run was not
	// stopped, the quit was not refused, the app does not run, its bundle is still
	// the one the plan saw, and a stop of its person's jobs was tried; a job that did not stop
	// is in the settings report and keeps its plist in place. Reason is then empty.
	Ready bool
	// Reason is why not: the reason of the quit that was refused, cancelled or
	// log-failed. Detail is the sentence for the person.
	Reason, Detail string
	// What the run really did: the jobs stopped, the permissions reset and checked
	// as gone, the permissions macOS took the reset of and Preen could not check,
	// and whether part of the data went to the Trash or was deleted. They are
	// filled in at the end of the run.
	Stopped        []string
	Reset          []string
	ResetUnchecked []string
	Trashed        bool
	Deleted        bool
	// Leftovers are the paths in the home of the parts of the app that did not go,
	// for an app whose bundle the root part moved.
	Leftovers []string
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
		lead = fmt.Sprintf("%s was not made ready (%s)", a.Name, why)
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

// RootNote is the cause text of an app whose root part failed or was skipped:
// it was not uninstalled. why is the sentence for
// the root side (the bundle's detail, or RootSkipDetail); it may be empty. What
// this run did to the app all the same (its jobs were stopped) is not in the note:
// it is in the report's Stopped list and JobsText says it. Nothing is returned
// for an app whose bundle went: the caller does not call it then.
//
//	not uninstalled; <why>
func RootNote(a RootAppReport, why string) string {
	if why == "" {
		return "not uninstalled"
	}
	return "not uninstalled; " + why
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

// rootStillRuns asks again, right before the permissions of a root app are reset,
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

// rootSide decides, for every root app, whether it may go to root, and stops its
// person's jobs, in two passes. It runs before the root part.
//
// Pass 1 changes nothing: no log failure, no cancel, the quit was not refused, the
// app does not run again, and its bundle is still the one the plan saw.
//
// Only when every app passed does pass 2 stop the person's jobs of each app and
// read what its permission reset will need (settingsBefore). If one app is not
// ready no job of any root app is stopped, every app is reported not ready, and
// the detail names the app that held the run back. A step that fails for one app
// makes that app not ready; the others keep their state.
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
		return reports
	}
	// Pass 2: the person's jobs. Each app is asked again whether it runs and
	// whether its bundle is the same, right before.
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
		// The jobs of the app's launch-agent parts are stopped now: once the root part
		// moved the bundle, launchd's list no longer ties them to the app.
		if !r.dryRun {
			if res, _ := r.stopAgentJobs(ctx, ra.Item); res != nil {
				notReady(i, res.Reason, "the job of a launch agent of the app could not be stopped: the operations log could not be written")
				continue
			}
		}
		a := plan.Accepted{Item: ra.Item, Action: plan.ActionTrash}
		if _, stop := r.settingsBefore(ctx, a); stop != nil {
			notReady(i, stop.Reason, "its settings step did not finish: "+stop.Detail)
			continue
		}
		if reason, detail := r.rootStillRuns(ctx, ra); reason != "" {
			notReady(i, reason, detail)
		}
	}
	return reports
}

// rootStep is the root part of a run. The apps are made ready (rootSide), then
// RootStep runs the root plan, which moves their bundles; the bundle of each app
// is then moved or it is not. The parts and the settings step of an app run only
// after its bundle moved.
func (r *run) rootStep(ctx context.Context, p *plan.Plan, logErr error) []RootAppReport {
	reports := r.rootSide(ctx, p, logErr)
	var moved map[string]bool
	if r.e.d.RootStep != nil {
		moved = r.e.d.RootStep(ctx, append([]RootAppReport(nil), reports...))
	}
	for _, ra := range p.RootApps {
		st := bundleFailed
		if moved[ra.AppKey] {
			st = bundleDeleted
		}
		r.setBundle(ra.AppKey, st)
	}
	return reports
}

// refreshRootReports fills in, at the end of the run, what the run did to each
// root app all the same.
func (r *run) refreshRootReports(reports []RootAppReport) {
	for i := range reports {
		key := reports[i].AppKey
		reports[i].Stopped = append([]string(nil), r.u.jobsStopped[key]...)
		reports[i].Reset = append([]string(nil), r.u.resetDone[key]...)
		reports[i].ResetUnchecked = append([]string(nil), r.u.resetUnchecked[key]...)
		reports[i].Trashed, reports[i].Deleted = r.u.trashed[key], r.u.deleted[key]
		reports[i].Leftovers = append([]string(nil), r.leftPaths[key]...)
	}
}
