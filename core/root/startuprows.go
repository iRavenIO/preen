package root

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/startup"
)

// This file is the one place where the root engine reads the rows of the two
// system folders from package startup. Everything else in the package works on
// the types below, so a change in package startup reaches no further than here.
// It only reads: startup.SystemRows changes nothing and keeps no snapshot.

// The kinds of row the root engine lists, and the words of the states it
// compares. They are the words of package startup, kept here as this package's
// own.
const (
	rowDaemon = "daemon"
	rowAgent  = "agent"

	programMissing = "missing"
	rowOK          = "ok"
)

// StartupRow is one row of a root snapshot, as the helper sends it (design 5.7):
// the fields of the row the person's own list has, plus who signed the program
// and what the root engine allows (Actions). The team id of a signature is never
// in a row.
type StartupRow struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	Label string `json:"label"`
	Plist string `json:"plist,omitempty"`

	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`

	App     string `json:"app,omitempty"`
	AppName string `json:"app_name,omitempty"`
	Match   string `json:"match,omitempty"`
	GoneApp string `json:"gone_app,omitempty"`

	Program       string `json:"program,omitempty"`
	ProgramHidden bool   `json:"program_hidden,omitempty"`
	ProgramState  string `json:"program_state"`

	Enabled    string `json:"enabled"`
	Loaded     string `json:"loaded"`
	LoadedFrom string `json:"loaded_from,omitempty"`
	Running    string `json:"running"`
	PID        int    `json:"pid,omitempty"`

	Broken    bool   `json:"broken"`
	BrokenWhy string `json:"broken_why,omitempty"`

	Signature string `json:"signature,omitempty"`
	SignedBy  string `json:"signed_by,omitempty"`

	// Change is always "administrator": every row of this snapshot is changed
	// by the root engine.
	Change string   `json:"change"`
	WhyNot string   `json:"why_not,omitempty"`
	Locks  []string `json:"locks,omitempty"`
	// Actions are the actions the root engine would run on the row: disable,
	// enable and remove (design 5.6). It is empty for a locked row, for a row
	// whose file name is not its label, and for a row nothing may be done to.
	Actions []string `json:"actions"`
	// NoAction says in a word why Actions is empty when it is not a lock: "name"
	// for a plist whose file name is not its label.
	NoAction string `json:"no_action,omitempty"`
	// OneWay is true for a daemon that can be switched off and whose switch on
	// would be refused, because its program is not the system's own (not owned by
	// root, or open to its group or to others). The window says so before the
	// switch off.
	OneWay bool `json:"one_way,omitempty"`

	// The fields below are read by the uninstall of an app (which jobs are tied
	// to it) and never sent: Apps lists the installed apps a plist names when it
	// names several, AppPath is the folder of the app it is tied to, and Domain
	// is gui or system.
	Apps    []string `json:"-"`
	AppPath string   `json:"-"`
	Domain  string   `json:"-"`
	// Script is the script of an interpreter, the path a daemon is judged by.
	Script string `json:"-"`
	// programNamed is the program as the plist names it, before a link was
	// followed. The helper tool of a gone app must be named directly.
	programNamed string
	scriptNamed  string
	// switchOnWhy is why a switch on would be refused for the program, or "".
	// It is worked out when the snapshot is made.
	switchOnWhy string
}

// rowFacts is a row with what the checks right before an action compare: the
// plist's identity as the folder's handle saw it.
type rowFacts struct {
	row   StartupRow
	ident Identity
}

// startupList is what one reading of the two folders gave.
type startupList struct {
	rows            []rowFacts
	more            int
	notes           []string
	indexIncomplete []string
}

// readSystemRows reads the rows of the two folders for the person. It is a
// variable so that a test gives rows of its own; a release build reads
// package startup.
var readSystemRows = realSystemRows

func realSystemRows(ctx context.Context, p Person) (startupList, error) {
	home, err := filepath.EvalSymlinks(p.phys)
	if err != nil {
		return startupList{}, fmt.Errorf("root: the home folder of the person cannot be resolved: %w", err)
	}
	l, err := startup.SystemRows(ctx, startup.Person{UID: p.UID(), Home: home})
	if err != nil {
		return startupList{}, err
	}
	out := startupList{more: l.More, notes: l.Notes, indexIncomplete: l.IndexIncomplete}
	for _, r := range l.Rows {
		r.Plist, r.AppPath = logicalOf(r.Plist), logicalOf(r.AppPath)
		out.rows = append(out.rows, rowFacts{row: rowOf(r), ident: Identity{Dev: r.Identity.Dev, Ino: r.Identity.Ino, Type: r.Identity.Type, Birth: r.Identity.Birth}})
	}
	return out, nil
}

// logicalOf turns a path that package startup read below the system root into
// the plain logical form every check of this package works with: the same path
// without the system root. In a release build the system root is "/" and the
// path stays as it is. A path that is not below the root stays as it is.
func logicalOf(p string) string {
	if p == "" {
		return p
	}
	root, err := paths.SystemRoot()
	if err != nil || root == "/" {
		return p
	}
	roots := []string{root}
	if res, rerr := filepath.EvalSymlinks(root); rerr == nil && res != root {
		roots = append(roots, res)
	}
	for _, r := range roots {
		if strings.HasPrefix(p, r+"/") {
			return p[len(r):]
		}
	}
	return p
}

func rowOf(r startup.Row) StartupRow {
	return StartupRow{
		ID: r.ID, Kind: r.Kind, Scope: r.Scope, Label: r.Label, Plist: r.Plist, State: r.State, Detail: r.Detail,
		App: r.App, AppName: r.AppName, Match: r.Match, GoneApp: r.GoneApp,
		Program: r.Program, Script: r.Script, programNamed: r.ProgramAsWritten, scriptNamed: r.ScriptAsWritten, ProgramHidden: r.ProgramHidden, ProgramState: r.ProgramState,
		Enabled: r.Enabled, Loaded: r.Loaded, LoadedFrom: r.LoadedFrom, Running: r.Running, PID: r.PID,
		Broken: r.Broken, BrokenWhy: r.BrokenWhy, Signature: r.Signature, SignedBy: r.SignedBy,
		Change: startup.ChangeAdministrator, WhyNot: r.WhyNot, Locks: append([]string(nil), r.Locks...),
		Apps: append([]string(nil), r.Apps...), AppPath: r.AppPath, Domain: r.Domain,
	}
}

// sameRow says whether two readings of a row are the same row in the same state:
// the same plist (identity included), program, tie, state in launchd, locks and
// signature. A pid is not compared: a running program may be restarted.
func sameRow(a, b rowFacts) (bool, string) {
	x, y := a.row, b.row
	diff := func(what string, p, q any) (bool, string) {
		return false, fmt.Sprintf("%s was %v and is now %v", what, p, q)
	}
	switch {
	case a.ident != b.ident:
		return false, "the plist is not the file that was listed"
	case x.Kind != y.Kind:
		return diff("the kind", x.Kind, y.Kind)
	case x.Label != y.Label:
		return diff("the label", x.Label, y.Label)
	case x.Plist != y.Plist:
		return diff("the plist", x.Plist, y.Plist)
	case x.State != y.State:
		return diff("the plist's state", x.State, y.State)
	case x.App != y.App || x.GoneApp != y.GoneApp:
		return false, "the app the item belongs to is not the one that was listed"
	case x.Program != y.Program || x.ProgramState != y.ProgramState:
		return false, "the program of the item, or whether it is there, is not what was listed"
	case x.Enabled != y.Enabled:
		return diff("whether it is switched on", x.Enabled, y.Enabled)
	case x.Loaded != y.Loaded || x.LoadedFrom != y.LoadedFrom:
		return false, "whether launchd has it loaded, or from where, is not what was listed"
	case x.Running != y.Running:
		return diff("whether it runs", x.Running, y.Running)
	case x.Broken != y.Broken:
		return diff("whether it is broken", x.Broken, y.Broken)
	case x.Signature != y.Signature || x.SignedBy != y.SignedBy:
		return false, "the signature of its program is not what was listed"
	case strings.Join(x.Locks, ",") != strings.Join(y.Locks, ",") || x.WhyNot != y.WhyNot:
		return false, "the locks of the item are not what was listed"
	}
	return true, ""
}

// orderRows puts the rows in the fixed order of a snapshot: daemons, then
// agents, each by label and then by plist, and gives them their ids d1, d2, ...
// and a1, a2, .... A row of another kind is not part of a root snapshot.
func orderRows(in []rowFacts) (out []rowFacts, dropped int) {
	var ds, as []rowFacts
	for _, r := range in {
		switch r.row.Kind {
		case rowDaemon:
			ds = append(ds, r)
		case rowAgent:
			as = append(as, r)
		default:
			dropped++
		}
	}
	less := func(s []rowFacts) {
		sort.SliceStable(s, func(i, j int) bool {
			if s[i].row.Label != s[j].row.Label {
				return s[i].row.Label < s[j].row.Label
			}
			return s[i].row.Plist < s[j].row.Plist
		})
	}
	less(ds)
	less(as)
	for i := range ds {
		ds[i].row.ID = fmt.Sprintf("d%d", i+1)
	}
	for i := range as {
		as[i].row.ID = fmt.Sprintf("a%d", i+1)
	}
	return append(ds, as...), dropped
}
