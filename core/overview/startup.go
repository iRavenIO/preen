package overview

import (
	"sort"
	"strings"

	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/startup"
)

// What can be done about a broken startup row (design section 19).
const (
	// Removable: the person can remove it alone now. It is ticked by default.
	Removable = "removable"
	// NeedsAdmin: an administrator removes it. It joins the plan only when
	// the root helper exists; until then the card shows Command.
	NeedsAdmin = "needs-admin"
	// CannotRemove: no way to remove it from here. CannotWhy says why.
	CannotRemove = "cannot-remove"
)

// AdminCommand is the label of the command an administrator runs for a broken
// launch daemon or all-users agent whose app is gone. The arguments are not
// built here: the root engine decides them and checks all of it again.
const AdminCommand = "sudo preen root stop-daemon, then sudo preen root remove-system-file"

// StartupOut is the Startup card and the startup part of the plan.
type StartupOut struct {
	State    scanner.StepState `json:"state"`
	Snapshot string            `json:"snapshot,omitempty"`
	Rows     int               `json:"rows"`
	On       int               `json:"on"`
	// Broken holds every broken row, in the order of design 5.3: the ones the
	// person changes, then the ones an administrator changes, then the rest,
	// each by name. The card shows the first Rules.StartupShown; the plan
	// takes every Removable one.
	Broken      []BrokenRow `json:"broken"`
	BrokenCount int         `json:"broken_count"`
	// BrokenActionable counts broken rows whose change is you or
	// administrator and that have no lock (design 5.3).
	BrokenActionable int    `json:"broken_actionable"`
	RemovableCount   int    `json:"removable_count"`
	NeedsAdminCount  int    `json:"needs_admin_count"`
	CannotCount      int    `json:"cannot_count"`
	Error            string `json:"error,omitempty"`
}

// BrokenRow is one broken startup row. The first fields are those of the
// Startup snapshot's row; the rest say what can be done.
type BrokenRow struct {
	Row       string `json:"row"`
	Label     string `json:"label"`
	Kind      string `json:"kind"`
	Scope     string `json:"scope"`
	AppName   string `json:"app_name,omitempty"`
	GoneApp   string `json:"gone_app,omitempty"`
	Program   string `json:"program,omitempty"`
	BrokenWhy string `json:"broken_why,omitempty"`
	Change    string `json:"change"`
	WhyNot    string `json:"why_not,omitempty"`

	// Outcome is Removable, NeedsAdmin or CannotRemove.
	Outcome string `json:"outcome"`
	// Snapshot is the snapshot id a request to remove the row names. It is
	// set on Removable rows, together with Row.
	Snapshot string `json:"snapshot,omitempty"`
	// Ticked is true on Removable rows: they start in the plan.
	Ticked bool `json:"ticked"`
	// Command is set on NeedsAdmin rows.
	Command string `json:"command,omitempty"`
	// CannotWhy is set on CannotRemove rows.
	CannotWhy string `json:"cannot_why,omitempty"`
}

var lockWords = map[string]string{
	startup.ReasonApple:           "it belongs to macOS or an Apple app",
	startup.ReasonPreen:           "it belongs to Preen",
	startup.ReasonProtected:       "it belongs to a protected app (a security tool, a password manager or a VPN)",
	startup.ReasonThisSession:     "it is part of what is running this session",
	startup.ReasonLoadedElsewhere: "launchd loaded it from another file",
	startup.ReasonLink:            "its file is a link",
	startup.ReasonStateUnknown:    "its state could not be read",
	startup.ReasonIndexUnsure:     "the list of installed apps is not complete",
	startup.ReasonNoSession:       "there is no login session",
	startup.ReasonNotYours:        "its file is not yours",
}

// classify decides what can be done about a broken row, from the fields of
// the row only. It re-derives no lock: a row with a lock, in WhyNot or in
// Locks, is never removable and never needs an administrator.
func classify(snapshotID string, r startup.Row) BrokenRow {
	b := BrokenRow{Row: r.ID, Label: r.Label, Kind: r.Kind, Scope: r.Scope, AppName: r.AppName,
		GoneApp: r.GoneApp, Program: r.Program, BrokenWhy: r.BrokenWhy, Change: r.Change, WhyNot: r.WhyNot}
	locked := r.WhyNot != "" || len(r.Locks) > 0
	switch {
	case locked:
		why := r.WhyNot
		if why == "" {
			why = r.Locks[0]
		}
		w, ok := lockWords[why]
		if !ok {
			w = "it is locked (" + why + ")"
		}
		return cannot(b, "Preen leaves it alone: "+w)
	case r.State != startup.StateOK:
		return cannot(b, "its file could not be read")
	case r.Kind == startup.KindAgent && r.Scope == startup.ScopeUser && r.Change == startup.ChangeYou &&
		(r.App != "" || len(r.Apps) > 0):
		// It goes with an app that is installed: not for the batch. The person
		// can still remove it one at a time on the Startup screen.
		return cannot(b, "it goes with its app, which is installed")
	case r.Kind == startup.KindAgent && r.Scope == startup.ScopeUser && r.Change == startup.ChangeYou &&
		r.Plist != "" && snapshotID != "" && r.ID != "":
		b.Outcome, b.Snapshot, b.Ticked = Removable, snapshotID, true
		return b
	case (r.Kind == startup.KindDaemon && r.Scope == startup.ScopeSystem && r.Change == startup.ChangeAdministrator) ||
		(r.Kind == startup.KindAgent && r.Scope == startup.ScopeAllUsers && r.Change == startup.ChangeYou):
		if r.App != "" || len(r.Apps) > 0 {
			return cannot(b, "it goes with its app, which is installed")
		}
		b.Outcome, b.Command = NeedsAdmin, AdminCommand
		return b
	case r.Kind == startup.KindAgent && r.Scope == startup.ScopeUser && r.Change == startup.ChangeYou:
		return cannot(b, "its file or the snapshot is not known well enough to remove it")
	}
	switch r.Change {
	case startup.ChangeNobody:
		return cannot(b, "macOS offers no way to remove it, and Preen never edits launchd's private files")
	case startup.ChangeSystemSettings:
		return cannot(b, "it is switched off in System Settings, General, Login Items")
	case startup.ChangeWithApp:
		return cannot(b, "it goes with its app: remove the app in Applications")
	}
	return cannot(b, "this kind of item is not one Preen removes")
}

func cannot(b BrokenRow, why string) BrokenRow {
	b.Outcome, b.CannotWhy = CannotRemove, why
	return b
}

func changeRank(c string) int {
	switch c {
	case startup.ChangeYou:
		return 0
	case startup.ChangeAdministrator:
		return 1
	}
	return 2
}

func rowName(b BrokenRow) string {
	switch {
	case b.AppName != "":
		return b.AppName
	case b.GoneApp != "":
		return b.GoneApp
	}
	return b.Label
}

func summarizeStartup(in Input) StartupOut {
	o := StartupOut{Broken: []BrokenRow{}}
	o.State = stateOf(in, StepStartup, in.Startup != nil, in.StartupErr)
	if in.StartupErr != nil {
		o.Error = in.StartupErr.Error()
		return o
	}
	if in.Startup == nil {
		return o
	}
	snap := in.Startup
	o.Snapshot = snap.ID
	o.Rows = len(snap.Rows)
	for _, r := range snap.Rows {
		if r.Enabled == startup.On {
			o.On++
		}
		if !r.Broken {
			continue
		}
		b := classify(snap.ID, r)
		o.Broken = append(o.Broken, b)
		o.BrokenCount++
		if (r.Change == startup.ChangeYou || r.Change == startup.ChangeAdministrator) && r.WhyNot == "" && len(r.Locks) == 0 {
			o.BrokenActionable++
		}
		switch b.Outcome {
		case Removable:
			o.RemovableCount++
		case NeedsAdmin:
			o.NeedsAdminCount++
		default:
			o.CannotCount++
		}
	}
	sort.SliceStable(o.Broken, func(i, j int) bool {
		a, c := o.Broken[i], o.Broken[j]
		if ra, rc := changeRank(a.Change), changeRank(c.Change); ra != rc {
			return ra < rc
		}
		if na, nc := strings.ToLower(rowName(a)), strings.ToLower(rowName(c)); na != nc {
			return na < nc
		}
		if a.Label != c.Label {
			return a.Label < c.Label
		}
		return a.Row < c.Row
	})
	return o
}
