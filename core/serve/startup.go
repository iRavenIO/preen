package serve

import (
	"context"
	"errors"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/startup"
)

// startupRowBody is one row of a startup snapshot. ID is what a change names,
// together with the snapshot. Plist is shown and never taken back in a
// request. The plist's arguments and environment are not a field of any row:
// the engine never holds them.
type startupRowBody struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Scope         string   `json:"scope"`
	Label         string   `json:"label"`
	Plist         string   `json:"plist,omitempty"`
	State         string   `json:"state"`
	Detail        string   `json:"detail,omitempty"`
	App           string   `json:"app,omitempty"`
	AppName       string   `json:"app_name,omitempty"`
	Apps          []string `json:"apps,omitempty"`
	Match         string   `json:"match,omitempty"`
	GoneApp       string   `json:"gone_app,omitempty"`
	Program       string   `json:"program,omitempty"`
	Script        string   `json:"script,omitempty"`
	ProgramHidden bool     `json:"program_hidden,omitempty"`
	ProgramState  string   `json:"program_state"`
	Starts        []string `json:"starts,omitempty"`
	Enabled       string   `json:"enabled"`
	Loaded        string   `json:"loaded"`
	LoadedFrom    string   `json:"loaded_from,omitempty"`
	Running       string   `json:"running"`
	PID           int      `json:"pid,omitempty"`
	Broken        bool     `json:"broken"`
	BrokenWhy     string   `json:"broken_why,omitempty"`
	Change        string   `json:"change"`
	WhyNot        string   `json:"why_not,omitempty"`
	Locks         []string `json:"locks,omitempty"`

	// The fields below are the whole Mac's (part 8 design 5.2 to 5.4). By is
	// "administrator" for a row the root helper gave (its id is one serve made,
	// r1, r2, ...). Signature and SignedBy say how the program is signed and by
	// whom; Actions lists what the row offers (disable, enable, remove) and
	// NoAction why it offers none. Grants are what the program and the app of the
	// row may do, from the privacy grants; GrantsState is ok, or unknown with
	// GrantsReason when the source could not be read.
	By        string   `json:"by,omitempty"`
	Signature string   `json:"signature,omitempty"`
	SignedBy  string   `json:"signed_by,omitempty"`
	Actions   []string `json:"actions,omitempty"`
	NoAction  string   `json:"no_action,omitempty"`
	// OneWay is true for a daemon that can be switched off and whose switch on
	// would be refused because its program is not the system's own.
	OneWay       bool              `json:"one_way,omitempty"`
	Grants       []engine.RowGrant `json:"grants,omitempty"`
	GrantsState  string            `json:"grants_state,omitempty"`
	GrantsReason string            `json:"grants_reason,omitempty"`
}

func startupRowOf(r startup.Row) startupRowBody {
	return startupRowBody{
		ID: r.ID, Kind: r.Kind, Scope: r.Scope, Label: r.Label, Plist: r.Plist, State: r.State, Detail: r.Detail,
		App: r.App, AppName: r.AppName, Apps: r.Apps, Match: r.Match, GoneApp: r.GoneApp,
		Program: r.Program, Script: r.Script, ProgramHidden: r.ProgramHidden, ProgramState: r.ProgramState, Starts: r.Starts,
		Enabled: r.Enabled, Loaded: r.Loaded, LoadedFrom: r.LoadedFrom, Running: r.Running, PID: r.PID,
		Broken: r.Broken, BrokenWhy: r.BrokenWhy, Change: r.Change, WhyNot: r.WhyNot, Locks: r.Locks,
		Signature: r.Signature, SignedBy: r.SignedBy,
	}
}

// startupNotesBody is the lines of the list that are not rows.
type startupNotesBody struct {
	AppleJobs          int      `json:"apple_jobs"`
	AppleJobsKnown     bool     `json:"apple_jobs_known"`
	StaleOverrides     int      `json:"stale_overrides"`
	StaleKnown         bool     `json:"stale_overrides_known"`
	OpenAtLogin        string   `json:"open_at_login"`
	IndexIncomplete    []string `json:"index_incomplete,omitempty"`
	LoginRecordsUnread int      `json:"login_records_unread"`
	Lines              []string `json:"lines,omitempty"`
	// RootReason is the code of the failure when the helper was asked for the rows
	// of the two system folders and did not give them; a line says it in words.
	RootReason string `json:"root_reason,omitempty"`
}

type startupEvent struct {
	Type      string           `json:"type"`
	RequestID string           `json:"request_id"`
	Snapshot  string           `json:"snapshot"`
	Taken     string           `json:"taken"`
	Rows      []startupRowBody `json:"rows"`
	Notes     startupNotesBody `json:"notes"`
}

// startupRunBody is one form of launchctl that a change ran and the exit
// status it ended with, -1 when it did not run to an end.
type startupRunBody struct {
	Form string `json:"form"`
	Exit int    `json:"exit"`
}

// startupDoneEvent ends a change. State is done, failed or refused; Reason says
// why for the last two and for the others that have one. Would lists, for a
// dry run, what would be done in order, and Runs what was run. Enabled and
// Loaded are the row's state read again after the change.
type startupDoneEvent struct {
	Type      string           `json:"type"`
	RequestID string           `json:"request_id"`
	Action    string           `json:"action"`
	State     string           `json:"state"`
	Reason    string           `json:"reason,omitempty"`
	Detail    string           `json:"detail,omitempty"`
	DryRun    bool             `json:"dry_run"`
	Label     string           `json:"label,omitempty"`
	Kind      string           `json:"kind,omitempty"`
	Scope     string           `json:"scope,omitempty"`
	App       string           `json:"app,omitempty"`
	AppName   string           `json:"app_name,omitempty"`
	Program   string           `json:"program,omitempty"`
	Script    string           `json:"script,omitempty"`
	Would     []string         `json:"would,omitempty"`
	Runs      []startupRunBody `json:"runs,omitempty"`
	Enabled   string           `json:"enabled,omitempty"`
	Loaded    string           `json:"loaded,omitempty"`
	TrashedTo string           `json:"trashed_to,omitempty"`

	// The fields below are set for a change of a root row. By is "administrator".
	// Running is the row's state after. Steps are what a real change did, in
	// order (a dry run's go in Would). Moved are the files that went to the
	// Trash, Records the ids of those moves (root_restore takes one), Restore
	// what Restore can do, Stopped says the job was stopped. Refresh says the
	// change used the row up: take a new list before the next one.
	By      string       `json:"by,omitempty"`
	Running string       `json:"running,omitempty"`
	Steps   []string     `json:"steps,omitempty"`
	Moved   []string     `json:"moved,omitempty"`
	Records []string     `json:"records,omitempty"`
	Restore *restoreBody `json:"restore,omitempty"`
	Stopped bool         `json:"stopped,omitempty"`
	Refresh bool         `json:"refresh,omitempty"`
}

// startupSnapshot answers with one reading of the startup items. With a ready
// helper the rows of the two system folders come from it (design 5.2).
func (s *server) startupSnapshot(req request) {
	ctx, ok := s.start(req.RequestID, "startup")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		call := s.helperStartup(id)
		snap, err := s.eng.StartupSnapshot(ctx)
		var end callEnd
		if call != nil {
			if err != nil {
				s.relayCancel(call)
				s.relayFinish(call, callEnd{code: "cancelled", msg: "the list was given up"})
			} else {
				// A cancel while serve waits for the helper ends the request at once;
				// the helper's late answer meets a call that is over and is dropped.
				select {
				case end = <-call.done:
				case <-ctx.Done():
					s.relayCancel(call)
					s.relayFinish(call, callEnd{code: "cancelled", msg: "the request was cancelled"})
					end = <-call.done
				case <-s.ctx.Done():
					s.relayFinish(call, callEnd{code: rcNoAnswer, msg: "the app went away"})
					end = <-call.done
				}
			}
		}
		stopped := ctx.Err() != nil
		if stopped && err == nil {
			s.finish(id)
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		}
		switch {
		case err != nil && (stopped || errors.Is(err, context.Canceled)):
			s.finish(id)
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.finish(id)
			s.sendError(id, codeStartupFailed, err.Error())
			return
		}
		ev := startupEvent{Type: "startup", RequestID: id, Snapshot: snap.ID,
			Taken: snap.Taken.UTC().Format(time.RFC3339), Rows: []startupRowBody{},
			Notes: startupNotesBody{
				AppleJobs: snap.Notes.AppleJobs, AppleJobsKnown: snap.Notes.AppleJobsKnown,
				StaleOverrides: snap.Notes.StaleOverrides, StaleKnown: snap.Notes.StaleKnown,
				OpenAtLogin: snap.Notes.OpenAtLogin, IndexIncomplete: snap.Notes.IndexIncomplete,
				LoginRecordsUnread: snap.Notes.LoginRecordsUnread, Lines: snap.Notes.Lines,
			}}
		person := make([]startupRowBody, 0, len(snap.Rows))
		for _, r := range snap.Rows {
			person = append(person, startupRowOf(r))
		}
		ev.Rows = person
		switch {
		case call == nil:
		case end.failed():
			ev.Notes.RootReason = end.code
			ev.Notes.Lines = append(ev.Notes.Lines, startupRootNote(end))
		default:
			rows, notes, kept := s.joinRootRows(person, end.reply.v.(*hwStartupRows))
			ev.Rows = rows
			ev.Notes.Lines = append(ev.Notes.Lines, notes...)
			ev.Notes.Lines = append(ev.Notes.Lines, rootNotesLines(end.reply.v.(*hwStartupRows).Notes)...)
			s.saveRootStartup(snap.ID, kept)
		}
		s.addGrants(ctx, ev.Rows)
		s.finish(id)
		s.send(ev)
	}()
}

// startupChange acts on one row of a startup snapshot. A change the checks
// refuse is an answer, startup_done with state refused, not an error. So is
// every outcome that was reached, failed ones included. An error event means no
// outcome was reached: a snapshot or row that does not exist, a malformed
// request, a cancel before anything ran, or an unexpected failure. A request
// without dry_run is refused, so that a missing field never means a real change.
func (s *server) startupChange(req request) {
	id := req.RequestID
	if req.DryRun == nil {
		s.sendError(id, codeBadRequest, "startup_change needs dry_run")
		return
	}
	dry := *req.DryRun
	if req.Snapshot == "" || req.Row == "" {
		s.sendError(id, codeBadRequest, "startup_change needs a snapshot and a row")
		return
	}
	switch req.Action {
	case engine.StartupDisable, engine.StartupEnable, engine.StartupRemove:
	default:
		s.sendError(id, codeBadRequest, "startup_change needs an action: disable, enable or remove")
		return
	}
	ctx, ok := s.start(id, "startup_change")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		row := req.Row
		if st, rr := s.rootRowOf(req.Snapshot, req.Row); rr != nil {
			if rr.personID != "" && !containsString(rr.actions, req.Action) {
				// A joined agent offers what its row offered, whatever the window sends.
				s.refuseNotOffered(id, req, dry, rr)
				return
			}
			if rr.personID == "" || req.Action == engine.StartupRemove {
				// A row of the helper's: the change is made there.
				s.rootStartupChange(ctx, req, dry, st, rr)
				return
			}
			// The switch of an agent of /Library/LaunchAgents is the person's own.
			row = rr.personID
		}
		res, err := s.eng.StartupChange(ctx, req.Snapshot, row, req.Action, dry)
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case errors.Is(err, engine.ErrUnknownSnapshot):
			s.sendError(id, codeUnknownSnapshot, err.Error())
			return
		case errors.Is(err, engine.ErrUnknownRow):
			s.sendError(id, codeUnknownRow, err.Error())
			return
		case errors.Is(err, engine.ErrBadStartupAction):
			s.sendError(id, codeBadRequest, err.Error())
			return
		case err != nil && !errors.Is(err, startup.ErrLog):
			if stopped || errors.Is(err, context.Canceled) {
				s.sendError(id, codeCancelled, "the request was cancelled before anything was run")
				return
			}
			s.sendError(id, codeChangeFailed, err.Error())
			return
		}
		// An error that wraps ErrLog comes with a result whose detail says
		// what could not be written: the outcome is still reported.
		ev := startupDoneEvent{Type: "startup_done", RequestID: id, Action: req.Action, State: res.State,
			Reason: res.Reason, Detail: res.Detail, DryRun: res.DryRun, Label: res.Label, Kind: res.Kind,
			Scope: res.Scope, App: res.App, AppName: res.AppName, Program: res.Program, Script: res.Script,
			Would: res.Would, Enabled: res.Enabled, Loaded: res.Loaded, TrashedTo: res.MovedTo}
		for _, r := range res.Runs {
			ev.Runs = append(ev.Runs, startupRunBody{Form: r.Form, Exit: r.Exit})
		}
		s.send(ev)
	}()
}
