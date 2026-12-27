package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/startup"
)

func init() { commands = append(commands, newStartupCmd) }

// startupSections are the three sections of the list, in order.
var startupSections = []struct {
	title string
	kinds []string
}{
	{"Login items", []string{startup.KindAppService, startup.KindLoginHelper}},
	{"Launch agents", []string{startup.KindAgent}},
	{"Launch daemons", []string{startup.KindDaemon}},
}

func newStartupCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "startup",
		Short: "Show what starts by itself, and switch an item off or on",
		Long: "Show everything that starts by itself when the Mac starts or you log in: login items, launch agents\n" +
			"and launch daemons, each with its app, its program and its state. Nothing is changed.\n\n" +
			"  preen startup disable NAME   switch one launch agent of yours off, and stop it now\n" +
			"  preen startup enable NAME    switch it on again and load it\n" +
			"  preen startup remove NAME    stop it and move its plist to your Trash (Put Back restores it)\n\n" +
			"NAME is a label, or the name of an app that has exactly one item that can be changed. Each of the three is a\n" +
			"dry run unless you add --apply. Nothing here changes a launch daemon or a login item of an app: for a daemon\n" +
			"the command prints the sudo preen root line, and for a login item it points to System Settings.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			snap, err := e.StartupSnapshot(a.context())
			if err != nil {
				return fmt.Errorf("cannot read the startup items: %w", err)
			}
			grants := e.StartupGrants(a.context(), startupQueries(snap.Rows))
			if asJSON {
				return writeJSON(a.stdout, startupJSON(snap, grants))
			}
			a.printStartup(snap, grants)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.AddCommand(a.newStartupChangeCmd(engine.StartupDisable), a.newStartupChangeCmd(engine.StartupEnable), a.newStartupChangeCmd(engine.StartupRemove))
	return cmd
}

// jsonStartup is what `preen startup --json` prints. A row holds what the list
// shows and nothing of the job's arguments or environment: package startup
// never keeps them.
type jsonStartup struct {
	Taken string           `json:"taken"`
	Rows  []jsonStartupRow `json:"rows"`
	Notes startup.Notes    `json:"notes"`
}

// jsonStartupRow is a row with what it may do: the privacy
// grants of its program and of its app, or grants_state unknown with the reason.
// signed_by and signature are the row's own, set for the rows that were checked.
type jsonStartupRow struct {
	startup.Row
	Grants       []engine.RowGrant `json:"grants,omitempty"`
	GrantsState  string            `json:"grants_state,omitempty"`
	GrantsReason string            `json:"grants_reason,omitempty"`
}

// startupQueries is what the join needs of each row.
func startupQueries(rows []startup.Row) []engine.GrantQuery {
	q := make([]engine.GrantQuery, len(rows))
	for i, r := range rows {
		q[i] = engine.GrantQuery{ID: r.ID, Program: r.Program, Script: r.Script, App: r.App}
	}
	return q
}

func startupJSON(snap *startup.Snapshot, grants map[string]engine.RowGrants) jsonStartup {
	out := make([]jsonStartupRow, len(snap.Rows))
	for i, r := range snap.Rows {
		// The path of the app is left out, as it is on the wire.
		r.AppPath = ""
		row := jsonStartupRow{Row: r}
		if g, ok := grants[r.ID]; ok {
			row.Grants, row.GrantsState, row.GrantsReason = g.Grants, g.State, g.Reason
			if len(row.Grants) == 0 {
				row.Grants = nil
			}
		}
		out[i] = row
	}
	return jsonStartup{Taken: snap.Taken.UTC().Format("2006-01-02T15:04:05Z"), Rows: out, Notes: snap.Notes}
}

// startupSigned says how the program of a row is signed, or "" when it was not checked.
func startupSigned(r startup.Row) string {
	switch {
	case r.SignedBy != "":
		return "signed by " + visible(r.SignedBy)
	case r.Signature == "unsigned":
		return "not signed"
	}
	return ""
}

// startupGrantsText says what a row may do.
func startupGrantsText(g engine.RowGrants, ok bool) string {
	switch {
	case !ok:
		return ""
	case g.State == engine.GrantsUnknown:
		return "What it may do: unknown (" + strings.TrimSuffix(visible(perms.ReasonText(g.Reason)), ".") + ")"
	case len(g.Grants) == 0:
		return ""
	}
	var parts []string
	for _, x := range g.Grants {
		parts = append(parts, visible(x.Name)+" ("+x.From+", "+x.State+")")
	}
	return "Grants: " + strings.Join(parts, ", ")
}

// startupChangeText says in words who can change a row.
func startupChangeText(r startup.Row) string {
	switch r.Change {
	case startup.ChangeYou:
		return "you"
	case startup.ChangeAdministrator:
		return "an administrator (sudo)"
	case startup.ChangeSystemSettings:
		return "you, in System Settings, General, Login Items"
	case startup.ChangeWithApp:
		return "nobody on its own: it goes with its app"
	case startup.ChangeNobody:
		return "nobody: macOS offers no way to change it"
	}
	return r.Change
}

// startupApp says which app a row belongs to.
func startupApp(r startup.Row) string {
	switch {
	case r.App != "":
		name := r.AppName
		if name == "" {
			name = r.App
		}
		if name != r.App {
			name += " (" + r.App + ")"
		}
		return visible(name)
	case len(r.Apps) > 0:
		return "one of " + visible(strings.Join(r.Apps, ", "))
	case r.GoneApp != "":
		return visible(r.GoneApp) + " (not installed)"
	}
	return "no app"
}

// startupProgram says what a row runs, or "not shown".
func startupProgram(r startup.Row) string {
	if r.Program == "" || r.ProgramHidden {
		return "not shown"
	}
	p := visible(r.Program)
	if r.Script != "" {
		p += " " + visible(r.Script)
	}
	if r.ProgramState == startup.ProgramMissing {
		p += " (missing)"
	}
	return p
}

// startupState says the state of a row in words: on or off, loaded, running.
func startupState(r startup.Row) string {
	if r.State == startup.StateUnreadable {
		return "its plist cannot be read: " + visible(r.Detail)
	}
	var parts []string
	switch r.Enabled {
	case startup.On:
		parts = append(parts, "on")
	case startup.Off:
		parts = append(parts, "off")
	default:
		parts = append(parts, "on or off is not known")
	}
	switch r.Loaded {
	case startup.Yes:
		parts = append(parts, "loaded")
		switch {
		case r.Running == startup.Yes && r.PID > 0:
			parts = append(parts, fmt.Sprintf("running (pid %d)", r.PID))
		case r.Running == startup.Yes:
			parts = append(parts, "running")
		case r.Running == startup.No:
			parts = append(parts, "not running")
		default:
			parts = append(parts, "whether it runs is not known")
		}
	case startup.No:
		parts = append(parts, "not loaded")
	default:
		parts = append(parts, "whether it is loaded is not known")
	}
	s := strings.Join(parts, ", ")
	if r.Broken {
		why := r.BrokenWhy
		if why == "" {
			why = "it is broken"
		}
		s += "; broken: " + visible(why)
	}
	return s
}

// printStartup prints the three sections and the notes.
func (a *app) printStartup(snap *startup.Snapshot, grants map[string]engine.RowGrants) {
	w := a.stdout
	fmt.Fprintf(w, "Startup items   %d listed\n", len(snap.Rows))
	for _, sec := range startupSections {
		var rows []startup.Row
		for _, r := range snap.Rows {
			for _, k := range sec.kinds {
				if r.Kind == k {
					rows = append(rows, r)
				}
			}
		}
		fmt.Fprintf(w, "\n%s (%d)\n", sec.title, len(rows))
		if len(rows) == 0 {
			fmt.Fprintln(w, "  none")
		}
		for _, r := range rows {
			fmt.Fprintf(w, "  %s\n", visible(r.Label))
			fmt.Fprintf(w, "      App: %s.  Program: %s.\n", startupApp(r), startupProgram(r))
			if r.WhyNot != "" {
				fmt.Fprintf(w, "      State: %s.\n", startupState(r))
			} else {
				fmt.Fprintf(w, "      State: %s.  Can be changed by: %s.\n", startupState(r), startupChangeText(r))
			}
			if sg := startupSigned(r); sg != "" {
				fmt.Fprintf(w, "      Program is %s.\n", sg)
			}
			if gt := startupGrantsText(grants[r.ID], grants != nil && r.ID != ""); gt != "" {
				fmt.Fprintf(w, "      %s.\n", gt)
			}
			if r.WhyNot != "" {
				fmt.Fprintf(w, "      Locked (%s): %s\n", r.WhyNot, startupReason(r.WhyNot))
			}
		}
	}
	n := snap.Notes
	fmt.Fprintln(w, "\nNot listed")
	if n.AppleJobsKnown {
		fmt.Fprintf(w, "  %d jobs of Apple's in /System/Library are macOS and are not listed.\n", n.AppleJobs)
	}
	if n.StaleKnown {
		fmt.Fprintf(w, "  %d launchd overrides belong to items that no longer exist. They do nothing and are not listed.\n", n.StaleOverrides)
	}
	if n.OpenAtLogin != "" {
		fmt.Fprintf(w, "  %s\n", n.OpenAtLogin)
	}
	if len(n.IndexIncomplete) > 0 {
		fmt.Fprintf(w, "  The list of installed apps is not complete, so some items may be tied to no app: %s\n", visible(strings.Join(n.IndexIncomplete, "; ")))
	}
	if n.LoginRecordsUnread > 0 {
		fmt.Fprintf(w, "  %d login item records could not be read.\n", n.LoginRecordsUnread)
	}
	for _, l := range n.Lines {
		fmt.Fprintf(w, "  %s\n", visible(l))
	}
}

// startupVerbs are how the three actions read in a sentence.
var startupVerbs = map[string]struct{ do, doing, done string }{
	engine.StartupDisable: {"switch off", "switching off", "switched off"},
	engine.StartupEnable:  {"switch on", "switching on", "switched on"},
	engine.StartupRemove:  {"move to the Trash", "moving to the Trash", "moved to the Trash"},
}

// How a name fitted the rows.
const (
	fitOne       = iota // exactly one row: the row
	fitManyLabel        // several rows carry the label, the file name or the path
	fitManyApp          // an app has several rows that can be changed
	fitNoneApp          // an app has rows, and none that can be changed
	fitNothing          // no label, no plist and no app
)

// startupKinds are the values of --kind.
var startupKinds = []string{startup.KindLoginHelper, startup.KindAppService, startup.KindAgent, startup.KindDaemon}

// matchStartup picks the row a name stands for. A name is the label of a row,
// the file name of its plist with or without ".plist", its full plist path, or
// the name or the bundle id of an app that has exactly one row of a kind that
// can be changed. Each is compared exactly without regard to case. With kind
// set, only the rows of that kind are looked at. More than one fit selects
// nothing: the fits are returned for a list.
func matchStartup(all []startup.Row, name, kind string) (row *startup.Row, fits []startup.Row, how int) {
	var rows []startup.Row
	for _, r := range all {
		if kind == "" || r.Kind == kind {
			rows = append(rows, r)
		}
	}
	var direct []startup.Row
	for _, r := range rows {
		if strings.EqualFold(r.Label, name) || (r.Plist != "" && (strings.EqualFold(r.Plist, name) || plistNameFits(r.Plist, name))) {
			direct = append(direct, r)
		}
	}
	switch len(direct) {
	case 0:
	case 1:
		return &direct[0], nil, fitOne
	default:
		return nil, direct, fitManyLabel
	}
	var ofApp, changeable []startup.Row
	for _, r := range rows {
		if r.App != "" && (strings.EqualFold(r.AppName, name) || strings.EqualFold(r.App, name)) {
			ofApp = append(ofApp, r)
			if r.Change == startup.ChangeYou || r.Change == startup.ChangeAdministrator || r.Change == startup.ChangeSystemSettings {
				changeable = append(changeable, r)
			}
		}
	}
	switch {
	case len(changeable) == 1:
		return &changeable[0], nil, fitOne
	case len(changeable) > 1:
		return nil, changeable, fitManyApp
	case len(ofApp) > 0:
		return nil, ofApp, fitNoneApp
	}
	return nil, nil, fitNothing
}

// plistNameFits says whether name is the file name of the plist at path, with
// or without the ending ".plist".
func plistNameFits(path, name string) bool {
	base := filepath.Base(path)
	return strings.EqualFold(base, name) || strings.EqualFold(strings.TrimSuffix(base, ".plist"), name)
}

// listFits prints the rows a name fits, one per line, with their kind, scope
// and plist path, so that each can be told from the others.
func listFits(rows []startup.Row) string {
	var b strings.Builder
	for _, r := range rows {
		where := "no plist"
		if r.Plist != "" {
			where = visible(r.Plist)
		}
		fmt.Fprintf(&b, "\n  %s  (%s, %s; %s; %s; changed by %s)", visible(r.Label), r.Kind, r.Scope, where, startupApp(r), startupChangeText(r))
	}
	return b.String()
}

// startupGuide says, for a row that Preen's own actions do not change, who
// does and how. It is "" for a launch agent that the person may change here.
func startupGuide(r startup.Row, action string) string {
	label := visible(r.Label)
	switch {
	case r.Kind == startup.KindDaemon && r.Change == startup.ChangeAdministrator:
		switch action {
		case engine.StartupDisable:
			return fmt.Sprintf("%s is a launch daemon, so an administrator changes it. Preen did nothing. Run:\n  sudo preen root disable-daemon %s", label, visible(shellWord(r.Label)))
		case engine.StartupEnable:
			return fmt.Sprintf("%s is a launch daemon, so an administrator changes it. Preen did nothing. Run:\n  sudo preen root enable-daemon %s", label, visible(shellWord(r.Label)))
		}
		return label + " is a launch daemon. Its file is stopped and removed by an administrator, and only when its app is gone: see preen root stop-daemon --help and preen root remove-system-file --help. Preen did nothing."
	case r.Change == startup.ChangeSystemSettings:
		if action == engine.StartupRemove {
			return label + " goes with its app: remove the app in the Applications module. To stop it now, switch it off in System Settings, General, Login Items. Preen did nothing."
		}
		return label + " is an item of an app. Switch it off or on in System Settings, General, Login Items. Preen did nothing."
	case r.Change == startup.ChangeWithApp:
		return label + " goes with its app: use the Applications module to remove the app. Preen did nothing."
	case r.Change == startup.ChangeNobody:
		return label + " is a record of an app that is gone. macOS offers no way to change it, and Preen never edits launchd's private files. Preen did nothing."
	case action == engine.StartupRemove && r.Scope != startup.ScopeUser:
		return label + " is a file in /Library, which an administrator removes, and only when its app is gone: see preen root stop-daemon --help and preen root remove-system-file --help. Preen did nothing."
	}
	return ""
}

func (a *app) newStartupChangeCmd(action string) *cobra.Command {
	var apply, yes bool
	var kind string
	v := startupVerbs[action]
	use := action + " NAME"
	short := strings.ToUpper(v.do[:1]) + v.do[1:] + " one startup item (a dry run unless --apply)"
	long := map[string]string{
		engine.StartupDisable: "Switch one launch agent of yours off: launchctl disable writes the override, which lasts across restarts, and\n" +
			"the job is stopped now if launchd has it loaded from its plist. Reverse it with preen startup enable.",
		engine.StartupEnable: "Switch one launch agent of yours on: launchctl enable takes the override away, and the plist is loaded when\n" +
			"launchd does not have it.",
		engine.StartupRemove: "Stop one launch agent of yours and move its plist to your Trash, where Put Back in Finder restores it. No\n" +
			"override is written. Nothing is deleted.",
	}[action]
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long: long + "\n\n" +
			"NAME is the label of an item, the file name of its plist (with or without .plist), its full plist path, or the\n" +
			"name of an app that has exactly one item that can be changed, each matched exactly without regard to case.\n" +
			"If more than one fits, nothing is selected and they are listed with their kind and path: give the full path,\n" +
			"or the label together with --kind. An item that cannot be changed is refused with its reason.\n\n" +
			"Without --apply this is a dry run: every check is made and what would be done is listed, and nothing is\n" +
			"changed. With --apply a yes is asked on the terminal; without a terminal, --yes stands for it" +
			map[bool]string{true: ", except for remove, which always needs the word yes typed at a terminal.", false: "."}[action == engine.StartupRemove] + "\n\n" +
			"A launch daemon is changed with sudo preen root disable-daemon or enable-daemon, whose line this command\n" +
			"prints. An item of an app is changed in System Settings, General, Login Items.",
		Args: exactlyOne,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.startupChange(action, args[0], kind, apply, yes)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "only look at items of this kind: login-helper, app-service, agent or daemon")
	cmd.Flags().BoolVar(&apply, "apply", false, "do it, after a yes (without it nothing is changed)")
	if action == engine.StartupRemove {
		cmd.Flags().BoolVar(&yes, "yes", false, "has no effect on remove: its yes is always typed at a terminal")
	} else {
		cmd.Flags().BoolVar(&yes, "yes", false, "stand for the yes that --apply asks on the terminal")
	}
	return cmd
}

// startupError turns an error of the engine into the error the command ends
// with. A log failure that comes with a result is not one: the outcome is
// printed, with its note.
func startupError(err error, res startup.Result) error {
	switch {
	case err == nil, errors.Is(err, startup.ErrLog) && res.State != "":
		return nil
	case errors.Is(err, engine.ErrUnknownSnapshot), errors.Is(err, engine.ErrUnknownRow):
		return fmt.Errorf("the list of startup items is out of date, nothing was done: %w", err)
	}
	return err
}

func (a *app) startupChange(action, name, kind string, apply, yes bool) error {
	v := startupVerbs[action]
	terminal := a.isTerminal(a.stdin)
	switch {
	case apply && a.isRoot():
		return usageErr("startup %s is made as yourself, not as root; use sudo preen root for a launch daemon; nothing was run", action)
	case strings.TrimSpace(name) == "":
		return usageErr("NAME is empty; give the label of an item, see preen startup for the list")
	case kind != "" && !containsString(startupKinds, kind):
		return usageErr("--kind is one of %s", strings.Join(startupKinds, ", "))
	case yes && !apply:
		return usageErr("--yes goes with --apply; without --apply this is a dry run and asks nothing")
	case apply && action == engine.StartupRemove && !terminal:
		return usageErr("moving a plist to the Trash asks for the word yes at a terminal, and --yes does not stand for it; nothing was done")
	case apply && !yes && !terminal:
		return usageErr("%s asks for a yes, and stdin is not a terminal; add --yes to say it in advance", action)
	}
	e, err := a.engine()
	if err != nil {
		return err
	}
	ctx := a.context()
	snap, err := e.StartupSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("cannot read the startup items: %w", err)
	}
	row, fits, how := matchStartup(snap.Rows, name, kind)
	switch how {
	case fitManyLabel, fitManyApp:
		return usageLines(fmt.Sprintf("%q fits %d items, so nothing is selected; give the full plist path of one, or its label with --kind:%s", name, len(fits), listFits(fits)))
	case fitNoneApp:
		return usageLines(fmt.Sprintf("%q is an app with no item that Preen can change:%s", name, listFits(fits)))
	case fitNothing:
		return usageErr("no startup item is named %q; see preen startup for the list", name)
	}
	r := *row
	if r.WhyNot != "" {
		return usageErr("%s cannot be %s from Preen (%s): %s", visible(r.Label), v.done, r.WhyNot, startupReason(r.WhyNot))
	}
	if g := startupGuide(r, action); g != "" {
		fmt.Fprintln(a.stdout, g)
		return &exitCode{exitUsage, nil}
	}
	// The dry run is made on the same list: it shows what would be done, and
	// with --apply it is what the question is about.
	plan, err := e.StartupChange(ctx, snap.ID, r.ID, action, true)
	if err := startupError(err, plan); err != nil {
		return err
	}
	if !apply || plan.State != startup.ResultDone {
		return a.printStartupResult(r, plan)
	}
	fmt.Fprintf(a.stdout, "For %s, Preen will:\n", visible(r.Label))
	for i, s := range plan.Would {
		fmt.Fprintf(a.stdout, "  %d. %s\n", i+1, visible(s))
	}
	for _, n := range startupNotes(r, action) {
		fmt.Fprintln(a.stdout, visible(n))
	}
	if action == engine.StartupRemove {
		q := fmt.Sprintf("%s? Type yes to do it, anything else to leave it: ", startupAsk(r, action))
		if !a.ask(q, "yes") {
			fmt.Fprintln(a.stdout, "Nothing was changed.")
			return &exitCode{exitFailed, nil}
		}
	} else if !yes {
		if !a.ask(fmt.Sprintf("%s? [y/N] ", startupAsk(r, action)), "y", "yes") {
			fmt.Fprintln(a.stdout, "Nothing was changed.")
			return &exitCode{exitFailed, nil}
		}
	}
	res, err := e.StartupChange(ctx, snap.ID, r.ID, action, false)
	if err := startupError(err, res); err != nil {
		return err
	}
	return a.printStartupResult(r, res)
}

// startupAsk is the question about one row.
func startupAsk(r startup.Row, action string) string {
	v := startupVerbs[action]
	s := strings.ToUpper(v.do[:1]) + v.do[1:] + " " + visible(r.Label)
	if action == engine.StartupRemove {
		s = "Move the plist of " + visible(r.Label)
	}
	if r.App != "" {
		s += " of " + startupApp(r)
	}
	if action == engine.StartupRemove {
		s += " to your Trash"
		if r.Loaded == startup.Yes && r.Program != "" && !r.ProgramHidden {
			s += ", after stopping " + startupProgram(r)
		}
		return s
	}
	if action != engine.StartupEnable && r.Loaded == startup.Yes && r.Program != "" && !r.ProgramHidden {
		s += ", which stops " + startupProgram(r) + " now"
	}
	return s
}

// startupNotes are the lines the person reads before the question: what else
// the change means.
func startupNotes(r startup.Row, action string) []string {
	var out []string
	if action == engine.StartupDisable && r.Scope == startup.ScopeAllUsers {
		out = append(out, "This is only for you: the item stays on for the other users of this Mac.")
	}
	if r.App != "" {
		out = append(out, "Some apps need their items to work.")
		if action == engine.StartupRemove {
			out = append(out, startupApp(r)+" may write the plist again on its next launch.")
		}
	}
	return out
}

// printStartupResult says what became of one action, or for a dry run what
// would be done: what was done in order and the
// state that was read back.
func (a *app) printStartupResult(r startup.Row, res startup.Result) error {
	w := a.stdout
	label := visible(r.Label)
	v := startupVerbs[engineAction(res.Action)]
	steps := func(head string) {
		fmt.Fprintln(w, head)
		for i, s := range res.Would {
			fmt.Fprintf(w, "  %d. %s\n", i+1, visible(s))
		}
	}
	switch {
	case res.State == startup.ResultDone && res.DryRun:
		steps("Dry run: every check passed. Nothing was changed. For " + label + ", Preen would:")
		fmt.Fprintf(w, "Run it again with --apply to do it.\n")
		return nil
	case res.State == startup.ResultDone:
		fmt.Fprintf(w, "%s: %s.\n", label, strings.TrimRight(visible(res.Detail), "."))
		a.printStartupRuns(res, "Done, in order:")
		if res.MovedTo != "" {
			fmt.Fprintf(w, "The plist is in your Trash: %s\n", visible(res.MovedTo))
		}
		a.printStartupReadBack(res)
		return nil
	case res.State == startup.ResultRefused:
		head := fmt.Sprintf("%s %s was refused (%s): %s", strings.ToUpper(v.doing[:1])+v.doing[1:], label, res.Reason, startupResultSentence(res))
		fmt.Fprintln(w, head)
		a.printStartupDetail(res)
		if res.DryRun {
			fmt.Fprintln(w, "Nothing would be done.")
		} else {
			fmt.Fprintln(w, "Nothing was changed.")
		}
	default:
		fmt.Fprintf(w, "%s %s failed (%s): %s\n", strings.ToUpper(v.doing[:1])+v.doing[1:], label, res.Reason, startupResultSentence(res))
		a.printStartupDetail(res)
		a.printStartupRuns(res, "What ran, in order:")
		if res.MovedTo != "" {
			fmt.Fprintf(w, "The plist may be in your Trash: %s\n", visible(res.MovedTo))
		}
		a.printStartupReadBack(res)
	}
	return &exitCode{exitFailed, nil}
}

// engineAction turns the name an action has in the log back into the name the
// command takes.
func engineAction(logName string) string {
	switch logName {
	case startup.ActionOff:
		return engine.StartupDisable
	case startup.ActionOn:
		return engine.StartupEnable
	}
	return logName
}

// printStartupDetail prints the engine's own words when they add something to
// the sentence of the reason.
func (a *app) printStartupDetail(res startup.Result) {
	d := visible(res.Detail)
	if d == "" || strings.HasPrefix(d, "locked: ") || strings.EqualFold(strings.TrimRight(d, "."), strings.TrimRight(startupResultSentence(res), ".")) {
		return
	}
	fmt.Fprintf(a.stdout, "  %s\n", d)
}

func (a *app) printStartupRuns(res startup.Result, head string) {
	if len(res.Runs) == 0 {
		return
	}
	fmt.Fprintln(a.stdout, head)
	for i, r := range res.Runs {
		fmt.Fprintf(a.stdout, "  %d. launchctl %s (exit status %d)\n", i+1, visible(r.Form), r.Exit)
	}
}

func (a *app) printStartupReadBack(res startup.Result) {
	if res.Enabled == "" && res.Loaded == "" {
		return
	}
	enabled := map[string]string{startup.On: "on", startup.Off: "off"}[res.Enabled]
	if enabled == "" {
		enabled = "not known"
	}
	loaded := map[string]string{startup.Yes: "loaded", startup.No: "not loaded"}[res.Loaded]
	if loaded == "" {
		loaded = "not known"
	}
	fmt.Fprintf(a.stdout, "Read from launchd afterwards: switched %s, %s.\n", enabled, loaded)
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
