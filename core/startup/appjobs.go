package startup

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/launchd"
)

// The jobs of an app that an uninstall ends before it removes the app
// (uninstall design 4.1 rule 4 and 6.6). Two exported things: the list of
// the jobs of the person's own domain that belong to one app by rules 1, 2 and
// 4 of design 3.3, and the one act that ends such a job. The act is the form
// of launchctl that unloads a label from gui/<own user id>, run through the
// same checked runner as the other actions and under every lock of design 6.
// Nothing is written to the operations log here: the caller writes the lines.

// ActionStopJob is the action of a line of the log for an ended job. The name
// is not the verb of launchctl: the verbs are named in one file only.
const ActionStopJob = "stop-job"

// ReasonNoJob: the row is not a job that an uninstall may end: it is not in the
// person's own domain, it has no label that may be named, or it belongs to its
// app by a declaration alone.
const ReasonNoJob = "not-a-job"

// AppJob is one job of the person's domain that belongs to an app by the
// program it runs, the registration of its parent bundle or its exact id.
type AppJob struct {
	// RowID is the row of the snapshot the job was read from.
	RowID string `json:"row_id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	// Match is program, registered or id (design 3.3).
	Match string `json:"match"`
	// Loaded is yes, no or unknown, as the snapshot read it from launchd, and
	// LoadedFrom the path launchd says it loaded the job from, when it said.
	Loaded     string `json:"loaded"`
	LoadedFrom string `json:"loaded_from,omitempty"`
	Running    string `json:"running"`
	PID        int    `json:"pid,omitempty"`
	Plist      string `json:"plist,omitempty"`
	// WhyNot is the lock that holds for the row, if any. A locked job is
	// listed and never ended.
	WhyNot string `json:"why_not,omitempty"`
}

// tiedByTheJob says whether the match is one of the three that are enough to
// end a job. A declared tie is not.
func tiedByTheJob(match string) bool {
	return match == MatchProgram || match == MatchRegistered || match == MatchID
}

// JobsOfApp lists, in label order, the rows of the snapshot that are jobs of
// the person's own domain, gui, tied to the app with the id and the bundle
// folder by rules 1, 2 or 4. A row tied by a declaration, to several apps, or
// to another copy of the app is not in the list. A nil snapshot has none.
func JobsOfApp(snap *Snapshot, appID, appPath string) []AppJob {
	if snap == nil || appID == "" {
		return nil
	}
	var out []AppJob
	for _, r := range snap.Rows {
		if r.Domain != "gui" || !tiedByTheJob(r.Match) || len(r.Apps) > 0 || r.Label == "" {
			continue
		}
		if !strings.EqualFold(r.App, appID) {
			continue
		}
		if appPath != "" && r.AppPath != "" && !strings.EqualFold(r.AppPath, appPath) {
			continue
		}
		out = append(out, AppJob{RowID: r.ID, Label: r.Label, Kind: r.Kind, Scope: r.Scope, Match: r.Match,
			Loaded: r.Loaded, LoadedFrom: r.LoadedFrom, Running: r.Running, PID: r.PID, Plist: r.Plist, WhyNot: r.WhyNot})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// StopOptions tune one stop.
type StopOptions struct {
	// DryRun makes every check and every read, runs nothing and calls nothing
	// of Asked.
	DryRun bool
	// Inside says whether a path lies inside the bundle of the app or is the
	// plist of its launch-agent part. A job is ended only when launchd itself
	// reports it loaded from such a path; with no path from launchd it is not
	// ended. It is required.
	Inside func(path string) bool
	// Asked is called once, after every check and right before launchctl is
	// run, with the argument list that will be run. An error from it stops the
	// act: nothing is run. The caller writes its "asked" line there.
	Asked func(args []string) error
}

// StopResult is what became of one stop.
type StopResult struct {
	// State is done, failed or refused. A job that was not loaded is done with
	// Ran false.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	DryRun bool   `json:"dry_run"`
	Label  string `json:"label"`
	Kind   string `json:"kind,omitempty"`
	Scope  string `json:"scope,omitempty"`
	Plist  string `json:"plist,omitempty"`
	App    string `json:"app,omitempty"`
	// Args is the argument list of launchctl that was run, or for a dry run
	// the one that would be.
	Args []string `json:"args,omitempty"`
	// Ran says whether launchctl was started; RunForm and RunExit are its form
	// and its exit status (-1 when it did not end well), for the line of the log.
	Ran bool `json:"ran"`
	// RunForm and RunExit are the form run and its exit status.
	RunForm string `json:"run_form,omitempty"`
	RunExit int    `json:"run_exit"`
	// Loaded is the job's state read from launchd after the act: yes, no or
	// unknown. It is empty when it was not read.
	Loaded string `json:"loaded,omitempty"`
}

// loadedInside says whether launchd's own path for the job lies inside the app
// or is the app's launch-agent part. Without that path nothing is assumed: a
// registration or a program path does not say where launchd loaded the job
// from, and another copy of the app may have loaded a job of the same label.
func loadedInside(r Row, inside func(string) bool) bool {
	return r.LoadedFrom != "" && inside(r.LoadedFrom)
}

// StopJob ends one job of the person's domain, by the id of a snapshot the
// engine took and the id of one row of it, never a label or a path. Every lock
// of design section 6 is checked again on a fresh read: for a launch agent the
// plist is opened again and compared with the snapshot's identity, for any
// other job a fresh snapshot is taken and its row must be the one the list saw.
// The job is ended only when launchd reports it loaded from the app (see
// StopOptions.Inside, by launchd's own path). One form of launchctl is run, for the person's own
// domain, and the state is read again.
//
// An error means no outcome could be told: the row is not in the snapshot, the
// context ended before anything ran, or Inside is missing. An error wrapping
// ErrLog comes with a Result in which nothing was run.
func StopJob(ctx context.Context, snapshotID, rowID string, o StopOptions) (StopResult, error) {
	if o.Inside == nil {
		return StopResult{}, errors.New("startup: no way to tell where the job was loaded from")
	}
	if err := ctx.Err(); err != nil {
		return StopResult{}, err
	}
	snap, ok := Find(snapshotID)
	if age := keepClock().Sub(snapTaken(snap)); !ok || age > keepFor || age < -5*time.Second {
		return StopResult{State: ResultRefused, Reason: ReasonChanged, DryRun: o.DryRun,
			Detail: "the list is unknown or out of date: look again"}, nil
	}
	var row *Row
	for i := range snap.Rows {
		if snap.Rows[i].ID == rowID {
			row = &snap.Rows[i]
			break
		}
	}
	if row == nil {
		return StopResult{}, fmt.Errorf("%w: %q", ErrNoRow, rowID)
	}
	res := StopResult{DryRun: o.DryRun, Label: row.Label, Kind: row.Kind, Scope: row.Scope, Plist: row.Plist, App: row.App}
	refuse := func(reason, detail string) (StopResult, error) {
		res.State, res.Reason, res.Detail = ResultRefused, reason, detail
		return res, nil
	}
	switch {
	case row.Domain != "gui", !tiedByTheJob(row.Match), len(row.Apps) > 0, launchd.ValidLabel(row.Label) != nil:
		return refuse(ReasonNoJob, "this row is not a job of your own domain that belongs to its app by its program, its registration or its id")
	case row.WhyNot != "":
		return refuse(row.WhyNot, "locked: "+row.WhyNot)
	case row.Loaded == No:
		res.State, res.Detail, res.Loaded = ResultDone, "the job was not loaded; nothing to end", No
		return res, nil
	case row.Loaded != Yes:
		return refuse(ReasonStateUnknown, "it is not known whether launchd has the job loaded")
	}

	key := actedKey(snapshotID, rowID)
	if o.DryRun {
		if wasActed(key) {
			return refuse(ReasonChanged, "this item was already acted on in this list: look again")
		}
	} else {
		if !reserve(key) {
			return refuse(ReasonChanged, "this item was already acted on in this list: look again")
		}
		actMu.Lock()
		defer actMu.Unlock()
	}
	ran := false
	defer func() {
		if !ran && !o.DryRun {
			release(key)
		}
	}()
	if row.Plist != "" && !plistFresh(row.Plist, snap.seq) {
		return refuse(ReasonChanged, "this item was acted on through a later list: look again")
	}

	fresh, rf, err := freshJob(ctx, *row)
	if err != nil {
		return StopResult{}, err
	}
	if rf != nil {
		return refuse(rf.reason, rf.detail)
	}
	switch {
	case fresh.Loaded == No:
		res.State, res.Detail, res.Loaded = ResultDone, "the job was not loaded; nothing to end", No
		return res, nil
	case fresh.Loaded != Yes:
		return refuse(ReasonStateUnknown, "it is not known whether launchd has the job loaded")
	case fresh.LoadedFrom == "":
		return refuse(ReasonStateUnknown, "launchd gave no path for the job, so it is not known that it was loaded from the app")
	case !loadedInside(fresh, o.Inside):
		return refuse(ReasonLoadedElsewhere, "launchd did not load this job from the app, so it is not ended")
	}
	uid := ownUID()
	args, err := changeArgs(changeBootout, uid, fresh.Label, "")
	if err != nil {
		return refuse(ReasonNoJob, "the label cannot be named safely")
	}
	res.Args = args
	if o.DryRun {
		res.State, res.Detail = ResultDone, "dry run: nothing was run"
		return res, nil
	}
	if err := ctx.Err(); err != nil {
		return StopResult{}, err
	}
	if o.Asked != nil {
		if aerr := o.Asked(append([]string(nil), args...)); aerr != nil {
			res.State, res.Reason = ResultFailed, ReasonLogFailed
			res.Detail = "the operations log could not be written, so nothing was run: " + aerr.Error()
			return res, fmt.Errorf("%w: %v", ErrLog, aerr)
		}
	}
	ran = true
	if row.Plist != "" {
		markPlist(row.Plist)
	}
	x := &exec{ctx: ctx, uid: uid, row: fresh, res: &Result{}}
	ok = x.run(changeBootout, "")
	res.Ran = len(x.runs) > 0
	if len(x.runs) > 0 {
		last := x.runs[len(x.runs)-1]
		res.RunForm, res.RunExit = last.Form, last.Exit
	}
	// After a request that launchd took, the job is read until it is gone.
	res.Loaded = Unknown
	read := func(ctx context.Context) launchd.Seen {
		res.Loaded = readLoaded(ctx, uid, fresh.Label)
		switch res.Loaded {
		case No:
			return launchd.SeenGone
		case Yes:
			return launchd.SeenListed
		}
		return launchd.SeenUnknown
	}
	// After any answer of launchctl: launchd may say it is busy stopping the job.
	launchd.StopWaiter().Gone(ctx, read)
	cancelled := ctx.Err() != nil
	switch {
	case res.Loaded == No:
		res.State, res.Detail = ResultDone, "the job is ended"
		if !ok {
			res.Detail = "launchctl did not end well, and launchd does not have the job loaded"
		}
	case res.Loaded == Yes:
		res.State, res.Reason, res.Detail = ResultFailed, ReasonStopFailed, "launchd still has the job loaded"
		if ok {
			res.Detail = "launchd was asked to stop it and still lists it"
		}
	default:
		res.State, res.Reason = ResultFailed, ReasonUnverified
		res.Detail = "the state of launchd could not be read, so it is not known whether the job is ended"
	}
	if cancelled && res.State == ResultFailed {
		res.Reason = ReasonCancelled
		res.Detail = Sentences("The caller stopped waiting", res.Detail)
	}
	return res, nil
}

// AgentLoaded asks launchd, with one question and nothing else, whether the
// person with the user id has the agent loaded in their session: yes, no or
// unknown. A root engine uses it to wait for a stop. It reads no plist, builds
// no index and signs nothing, so it is quick.
func AgentLoaded(ctx context.Context, person uint32, label string) string {
	if launchd.ValidLabel(label) != nil {
		return Unknown
	}
	a := &asker{ctx: ctx, uid: person, forPerson: true, person: person}
	r, err := a.ask(formPrintGUIService, label)
	if err != nil {
		return Unknown
	}
	switch r.Status {
	case answerAbsent:
		return No
	case answerOK:
		return Yes
	}
	return Unknown
}

// readLoaded asks launchd whether the label is loaded in the person's domain.
func readLoaded(ctx context.Context, uid uint32, label string) string {
	ld, err := readLaunchd(ctx, uid, label)
	if err != nil || ld.GUIState != "ok" {
		return Unknown
	}
	switch ld.Svc["gui/"+label].Status {
	case answerAbsent:
		return No
	case answerOK:
		return Yes
	}
	return Unknown
}

// freshJob is the second look at a job: its row worked out again from a fresh
// read, with every lock, and compared with the row the person was shown.
func freshJob(ctx context.Context, old Row) (Row, *refusal, error) {
	if old.Kind == KindAgent {
		h, rf, err := freshen(ctx, old)
		if err != nil || rf != nil {
			return Row{}, rf, err
		}
		defer h.close()
		return h.row, nil, nil
	}
	snap, err := freshSnapshot(ctx)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return Row{}, nil, cerr
		}
		return Row{}, &refusal{ReasonStateUnknown, "the list of startup items could not be read again"}, nil
	}
	for _, r := range snap.Rows {
		if r.Kind != old.Kind || r.Scope != old.Scope || r.Label != old.Label {
			continue
		}
		switch {
		case r.WhyNot != "":
			return Row{}, &refusal{r.WhyNot, "locked now: " + r.WhyNot}, nil
		case differs(old, r) != "":
			return Row{}, &refusal{ReasonChanged, differs(old, r) + " is not what the list saw"}, nil
		}
		return r, nil, nil
	}
	return Row{}, &refusal{ReasonChanged, "the job is not in the list any more"}, nil
}
