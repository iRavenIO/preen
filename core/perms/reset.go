package perms

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/records"
)

// The reset of an app's permissions (design 6.1, 6.3, 6.4 and 6.8). One act
// changes state here: tccutil, the one tool macOS gives for it, asked to reset
// one service for one app's own bundle id. Everything before it is a check and
// everything after it is a read.

// Results of a reset.
const (
	ResetDone    = "done"
	ResetFailed  = "failed"
	ResetRefused = "refused"
)

// Reasons of a reset, besides the words of resetWhy.
const (
	ReasonNotInSnapshot = "not-in-snapshot"
	ReasonStale         = "stale"
	ReasonRoot          = "root"
	ReasonChangedApp    = "changed"
	ReasonNoServices    = "no-services"
	ReasonResetFailed   = "reset-failed"
	ReasonResetLeft     = "reset-left"
	ReasonProtected     = "protected"
	ReasonUnverified    = "unverified"
	ReasonLogFailed     = "log-failed"
	ReasonNotRun        = "not-run"
	ReasonGeneric       = "generic-id"
)

// ActionReset is the action of a line of the log.
const ActionReset = "reset"

// ErrLog is returned, wrapped, when a line of the operations log could not be
// written. With the line "asked" nothing was run.
var ErrLog = errors.New("perms: the operations log could not be written")

// Logger takes the lines of a reset. *records.Store is one.
type Logger interface {
	AppendPermission(records.PermissionRecord) error
}

// ResetOptions tune one reset. A nil reader uses the real one.
type ResetOptions struct {
	// DryRun makes every check and every read, runs nothing and writes no line.
	DryRun bool
	// Plan names the plan of an uninstall the reset belongs to, for the lines of
	// the log. A reset of an app that stays has none.
	Plan string
	// ExpectID, when set, is the bundle id the caller planned for the app. A
	// reset of all (ResetAllApp) refuses when the app at the path has another.
	ExpectID string
	// Index reads the installed apps again for the second look.
	Index func(ctx context.Context) (AppIndex, error)
	// Person and System read the two privacy databases for the read back.
	Person func(ctx context.Context) TCCResult
	System func(ctx context.Context) TCCResult
	// Protected says whether an id belongs to a protected app. A nil function
	// asks the catalogue.
	Protected func(id string) bool
	// Generic says whether a nested id is one that many apps ship unchanged. A
	// nil function asks the catalogue.
	Generic func(id string) bool
}

// ResetItem is what became of one service for one id.
type ResetItem struct {
	// Key is the service as the snapshot has it, Service Apple's short name.
	Key      string `json:"key"`
	Service  string `json:"service,omitempty"`
	BundleID string `json:"bundle_id,omitempty"`
	// State is done, failed or refused.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Would is, for a dry run, the command that would be run.
	Would string `json:"would,omitempty"`
	// Args is the argument list that was run, Ran says whether tccutil was
	// started, and Exit is its exit status, -1 when it did not end well.
	Args []string `json:"args,omitempty"`
	Ran  bool     `json:"ran"`
	Exit int      `json:"exit"`
	// Verified is the read back: gone, still-there or unknown.
	Verified string `json:"verified,omitempty"`
	// Pane is where System Settings holds the service, for a row that is left.
	Pane string `json:"pane,omitempty"`
}

// ResetResult is what became of one reset action.
type ResetResult struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	DryRun bool   `json:"dry_run"`
	App    string `json:"app,omitempty"`
	AppKey string `json:"app_key,omitempty"`
	// Items has one entry per service and id, in the order asked.
	Items []ResetItem `json:"items,omitempty"`
}

func (o ResetOptions) protected(id string) bool {
	if o.Protected != nil {
		return o.Protected(id)
	}
	cat, err := catalogue.Default()
	if err != nil {
		return true // not known: not reset
	}
	_, ok := cat.ProtectedApp(id)
	return ok
}

func (o ResetOptions) generic(id string) bool {
	if o.Generic != nil {
		return o.Generic(id)
	}
	cat, err := catalogue.Default()
	if err != nil {
		return true // not known: not reset
	}
	return cat.GenericID(id)
}

// extraWhy are the refusals that need the catalogue, not only the row: the id
// or the app the row is tied to is protected, or a nested id is generic. It
// returns "" when there is none.
func (o ResetOptions) extraWhy(r *Row, appID string) string {
	if o.protected(r.Client) || o.protected(appID) {
		return ReasonProtected
	}
	if r.Match == MatchNested && o.generic(r.Client) {
		return ReasonGeneric
	}
	return ""
}

// candidate is one reset to make: a service of the snapshot and the id of the
// row, which is what tccutil is given.
type candidate struct {
	key string
	svc Service
	row Row
	// heldPerson and heldSystem say which database held a row of this service
	// for this id in the snapshot.
	heldPerson, heldSystem bool
}

// ResetApp resets the permissions of one app of a snapshot the engine took, by
// the id of the snapshot, the key of the app and the keys of the services, as
// the rows of that app in the snapshot name them. It never takes an id, a path
// or an argument from its caller: the id handed to tccutil is the own id of the
// row, and every check of design 6.1 and 6.3 is made again on a fresh read of
// the installed apps. The app need not be quit.
//
// Each reset writes a line "asked" before tccutil is run and an outcome after
// the privacy databases were read again; a line that cannot be written stops
// the run, and nothing more is run. With DryRun nothing is run and no line is
// written. An error means no usable answer: no log, the context ended before
// anything ran, or an error that wraps ErrLog, which comes with a result.
func ResetApp(ctx context.Context, l Logger, snapshotID, appKey string, services []string, o ResetOptions) (ResetResult, error) {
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
	var wanted []string
	seen := map[string]bool{}
	for _, k := range services {
		if !seen[k] {
			seen[k] = true
			wanted = append(wanted, k)
		}
	}
	if len(wanted) == 0 {
		return refuse(ReasonNoServices, "no permission was named")
	}

	// The candidates: each service named must be a row of this app.
	var cands []candidate
	for _, k := range wanted {
		svc, known := ServiceByKey(k)
		var rows []Row
		for _, r := range snap.Rows {
			if r.AppKey == appKey && r.Service == k && (r.Source == SourcePersonTCC || r.Source == SourceSystemTCC) {
				rows = append(rows, r)
			}
		}
		if len(rows) == 0 {
			res.Items = append(res.Items, ResetItem{Key: k, State: ResetRefused, Reason: ReasonNotInSnapshot,
				Detail: "the app has no such permission in this list"})
			continue
		}
		clients := map[string]bool{}
		var firstWhy string
		for _, r := range rows {
			why := resetWhy(&r)
			if why == "" {
				why = o.extraWhy(&r, app.ID)
			}
			if why != "" {
				if firstWhy == "" {
					firstWhy = why
				}
				continue
			}
			if !clients[r.Client] {
				clients[r.Client] = true
				c := candidate{key: k, svc: svc, row: r}
				for _, other := range rows {
					if other.Client == r.Client {
						c.heldPerson = c.heldPerson || other.Source == SourcePersonTCC
						c.heldSystem = c.heldSystem || other.Source == SourceSystemTCC
					}
				}
				cands = append(cands, c)
			}
		}
		if len(clients) == 0 {
			res.Items = append(res.Items, ResetItem{Key: k, Service: svc.Short, BundleID: rows[0].Shown, State: ResetRefused,
				Reason: firstWhy, Detail: "Preen does not reset this: " + firstWhy, Pane: paneOf(known, svc)})
		}
		_ = known
	}

	// The second look: the installed apps are read again and each id must tie
	// to the same app, by its own id or a nested id, as before.
	if len(cands) > 0 {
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
		t := newTier(ix)
		kept := cands[:0]
		for _, c := range cands {
			fresh := t.byID(c.row.Client)
			t.settle([]*Tie{&fresh})
			row := c.row
			row.Tie = fresh
			switch {
			case fresh.Section != SectionApp || fresh.AppPath != app.Path:
				res.Items = append(res.Items, ResetItem{Key: c.key, Service: c.svc.Short, BundleID: c.row.Shown, State: ResetRefused,
					Reason: ReasonChangedApp, Detail: "the app is not the one the list showed"})
			case resetWhy(&row) != "" || o.extraWhy(&row, app.ID) != "":
				why := resetWhy(&row)
				if why == "" {
					why = o.extraWhy(&row, app.ID)
				}
				res.Items = append(res.Items, ResetItem{Key: c.key, Service: c.svc.Short, BundleID: c.row.Shown, State: ResetRefused,
					Reason: why, Detail: "Preen does not reset this now"})
			default:
				kept = append(kept, c)
			}
		}
		cands = kept
	}

	items := make([]ResetItem, len(cands))
	for i, c := range cands {
		args := resetArgs(c.svc.Short, c.row.Client)
		items[i] = ResetItem{Key: c.key, Service: c.svc.Short, BundleID: c.row.Client, Pane: c.svc.PaneKey(), Exit: -1}
		if o.DryRun {
			items[i].State = ResetDone
			items[i].Would = "tccutil " + strings.Join(args, " ")
			items[i].Detail = "dry run: nothing was run"
		}
	}
	if o.DryRun {
		res.Items = append(res.Items, items...)
		finishReset(&res)
		return res, nil
	}

	// The runs, each with its line "asked" first.
	line := func(it ResetItem, state records.PermissionState, verified string) records.PermissionRecord {
		r := records.PermissionRecord{Action: ActionReset, State: state, Plan: o.Plan, App: app.Name, AppKey: appKey,
			BundleID: it.BundleID, Service: it.Service, Via: records.ViaPerson, Args: it.Args, Verified: verified,
			Reason: it.Reason, Detail: it.Detail}
		if o.Plan == "" {
			r.Snapshot = snapshotID
		}
		if it.Ran {
			e := it.Exit
			r.Exit = &e
		}
		return r
	}
	asked := make([]bool, len(items)) // the line "asked" was written
	var askedErr error
	for i := range items {
		it := &items[i]
		if askedErr != nil {
			it.State, it.Reason, it.Detail = ResetFailed, ReasonNotRun, "an earlier line of the log could not be written, so nothing more was run"
			continue
		}
		if err := ctx.Err(); err != nil {
			it.State, it.Reason, it.Detail = ResetFailed, ReasonNotRun, "the caller stopped waiting"
			for j := i + 1; j < len(items); j++ {
				items[j].State, items[j].Reason, items[j].Detail = ResetFailed, ReasonNotRun, "the caller stopped waiting"
			}
			break
		}
		it.Args = resetArgs(it.Service, it.BundleID)
		if aerr := l.AppendPermission(line(*it, records.PermissionAsked, "")); aerr != nil {
			it.State, it.Reason = ResetFailed, ReasonLogFailed
			it.Detail = "the operations log could not be written, so nothing was run: " + aerr.Error()
			it.Args = nil
			askedErr = aerr
			continue
		}
		asked[i] = true
		out, err := runTccutil(ctx, it.Service, it.BundleID)
		switch {
		case err != nil:
			it.State, it.Reason = ResetFailed, ReasonNoProgram
			it.Detail = ReasonText(ReasonNoProgram)
		case out.Bad:
			it.Ran, it.Exit = true, -1
			it.State, it.Reason, it.Detail = ResetFailed, ReasonResetFailed, "tccutil did not end well"
		case out.Exit != 0:
			it.Ran, it.Exit = true, out.Exit
			it.State, it.Reason, it.Detail = ResetFailed, ReasonResetFailed, firstLine(out.Stderr, out.Stdout)
		default:
			it.Ran, it.Exit = true, 0
			it.State = ResetDone // macOS took the request; the read back says more
		}
	}

	// The read back: the databases are read again, once for the app.
	needRead := false
	for _, it := range items {
		if it.State == ResetDone {
			needRead = true
		}
	}
	if needRead {
		person, system := o.Person, o.System
		if person == nil {
			person = func(ctx context.Context) TCCResult { return ReadTCC(ctx, PersonDB) }
		}
		if system == nil {
			system = func(ctx context.Context) TCCResult { return ReadTCC(ctx, SystemDB) }
		}
		p, s := person(context.WithoutCancel(ctx)), system(context.WithoutCancel(ctx))
		for i := range items {
			it := &items[i]
			if it.State != ResetDone {
				continue
			}
			svc, _ := ServiceByShort(it.Service)
			it.Verified = verifyGone(svc, it.BundleID, cands[i].heldPerson, cands[i].heldSystem, p, s)
			switch it.Verified {
			case records.VerifiedGone:
				it.Detail = "reset, and checked: it is gone"
			case records.VerifiedStillThere:
				it.State, it.Reason = ResetFailed, ReasonResetLeft
				it.Detail = "macOS took the request and the permission is still listed; open System Settings to remove it"
			default:
				it.Reason = ReasonUnverified
				it.Detail = "macOS took the reset; Preen could not check it"
			}
		}
	}

	// The outcome lines.
	var logErr error
	for i := range items {
		if !asked[i] {
			continue // no line "asked", so no outcome line
		}
		it := items[i]
		state := records.PermissionDone
		if it.State == ResetFailed {
			state = records.PermissionFailed
		}
		if werr := l.AppendPermission(line(it, state, it.Verified)); werr != nil && logErr == nil {
			logErr = werr
			items[i].Detail += "; the operations log could not be written: " + werr.Error()
		}
	}
	res.Items = append(res.Items, items...)
	finishReset(&res)
	if askedErr != nil {
		res.State, res.Reason = ResetFailed, ReasonLogFailed
		for _, it := range items {
			if it.Reason == ReasonLogFailed {
				res.Detail = it.Detail
				break
			}
		}
		return res, fmt.Errorf("%w: %v", ErrLog, askedErr)
	}
	if logErr != nil {
		return res, fmt.Errorf("%w: %v", ErrLog, logErr)
	}
	return res, nil
}

func paneOf(known bool, s Service) string {
	if known {
		return s.PaneKey()
	}
	return PanePrivacy
}

// finishReset sets the state of the whole action from its items.
func finishReset(r *ResetResult) *ResetResult {
	failed, done := 0, 0
	for _, it := range r.Items {
		switch it.State {
		case ResetFailed:
			failed++
		case ResetDone:
			done++
		}
	}
	switch {
	case failed > 0:
		r.State = ResetFailed
	case done > 0:
		r.State = ResetDone
	default:
		r.State = ResetRefused
	}
	return r
}

// verifyGone says whether a row of the service for the id remains in any
// readable privacy database. Both databases are always read: the service's
// Where is a note for the reader and decides nothing. A row in a database that
// is not behind is still-there. A row only in a database that may be behind is
// unknown. Otherwise the answer is unknown when a database that matters could
// not be read in full, and gone when none did. A database matters when it held
// the row in the snapshot, or, for a service that either database may hold, in
// every case.
func verifyGone(svc Service, id string, heldPerson, heldSystem bool, person, system TCCResult) string {
	unknownDB := false
	for _, d := range []struct {
		db   TCCResult
		held bool
	}{{person, heldPerson}, {system, heldSystem}} {
		matters := d.held || svc.Where == WhereEither
		if d.db.State != StateOK {
			if matters {
				unknownDB = true
			}
			continue
		}
		found := false
		for _, r := range d.db.Rows {
			if r.Service == svc.Key && r.Kind == KindBundle && strings.EqualFold(r.Client, id) {
				found = true
				break
			}
		}
		switch {
		case found && !d.db.MayBeBehind:
			return records.VerifiedStillThere
		case found, d.db.MayBeBehind && matters:
			unknownDB = true
		}
	}
	if unknownDB {
		return records.VerifiedUnknown
	}
	return records.VerifiedGone
}

// firstLine is the first line of the text that tccutil gave, from stderr or else
// stdout, with every control and format character escaped and at most 200
// bytes.
func firstLine(texts ...string) string {
	for _, t := range texts {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if i := strings.IndexAny(t, "\r\n"); i >= 0 {
			t = t[:i]
		}
		if len(t) > 200 {
			t = t[:200]
		}
		return escapeText(t)
	}
	return "tccutil gave no text"
}
