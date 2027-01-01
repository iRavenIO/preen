package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/scanner"
)

func init() { commands = append(commands, newOverviewCmd) }

// jsonOverviewStep is a step of the final record.
type jsonOverviewStep struct {
	ID      string            `json:"id"`
	Title   string            `json:"title"`
	State   scanner.StepState `json:"state"`
	Started *time.Time        `json:"started"`
	Ended   *time.Time        `json:"ended"`
	Error   string            `json:"error,omitempty"`
	Figures overview.Figures  `json:"figures"`
}

type jsonOverview struct {
	Session   string             `json:"session"`
	Steps     []jsonOverviewStep `json:"steps"`
	Summary   overview.Summary   `json:"summary"`
	FreeSpace *jsonFree          `json:"free_space"`
	Notes     []jsonNote         `json:"notes"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func newOverviewCmd(a *app) *cobra.Command {
	var asJSON bool
	var skip []string
	cmd := &cobra.Command{
		Use:   "overview",
		Short: "Look at the whole Mac, step by step, and say what can be freed",
		Long: "Run every ready module, then Memory and Startup, one step after another, and print what can be\n" +
			"freed now, what is worth a look, the apps not opened for six months, the memory held by apps you\n" +
			"could quit and the broken startup items. Nothing is removed.\n\n" +
			"Each step prints its result as it ends. A step that fails or runs too long is reported and the\n" +
			"next one goes on. Exit code 1 means a step failed, timed out or was busy; the summary is still\n" +
			"printed in full. Steps: cleanup, developer, virtual-machines, ai-models, applications, memory and\n" +
			"startup.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageErr("overview takes no arguments, got %q", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			return a.runOverview(cmd.Context(), e, skip, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	cmd.Flags().StringArrayVar(&skip, "skip", nil, "a step to skip (repeatable): a module id, memory or startup")
	return cmd
}

// overviewTitle is the name of a step.
func (a *app) overviewTitle(id string) string {
	switch id {
	case overview.StepMemory:
		return "Memory"
	case overview.StepStartup:
		return "Startup"
	}
	if a.cat != nil {
		for _, m := range a.cat.AllModules() {
			if m.ID == id {
				return m.Title
			}
		}
	}
	return id
}

func (a *app) runOverview(ctx context.Context, e *engine.Engine, skip []string, asJSON bool) error {
	var mu sync.Mutex
	onTerminal := a.isTerminalOut != nil && a.isTerminalOut(a.stderr)
	hooks := engine.OverviewHooks{}
	if onTerminal {
		hooks.Stage = func(_, st string) {
			if t, ok := stageText[st]; ok {
				fmt.Fprintln(a.stderr, t)
			}
		}
	}
	headed := false
	hooks.Step = func(rec scanner.StepRecord, fig overview.Figures) {
		mu.Lock()
		defer mu.Unlock()
		if !headed && !asJSON {
			// Said when the first step is announced, so that a wrong --skip
			// is answered with the error alone.
			headed = true
			fmt.Fprintln(a.stdout, "Looking at the whole Mac, step by step. Nothing is removed.")
		}
		switch {
		case rec.State == scanner.StepRunning:
			if onTerminal {
				fmt.Fprintf(a.stderr, "%s...\n", a.overviewTitle(rec.ID))
			}
		case rec.State.Ended() && rec.State != scanner.StepCancelled && !asJSON:
			fmt.Fprintf(a.stdout, "%-17s %s\n", a.overviewTitle(rec.ID)+":", a.stepLine(rec, fig))
		}
	}
	res, err := e.Overview(ctx, engine.OverviewOptions{Skip: skip}, hooks)
	switch {
	case errors.Is(err, engine.ErrUnknownStep):
		return usageErr("%v", err)
	case ctx.Err() != nil || (res != nil && res.Cancelled):
		return &exitCode{exitError, nil}
	case err != nil:
		return fmt.Errorf("overview: %w", err)
	}

	free, ferr := a.free()
	notes := sortedNotes(res.Session.Notes())
	var shown []scanner.RuleNote
	for _, n := range notes {
		if n.Reason != scanner.ReasonStepStopped {
			shown = append(shown, n)
		}
	}
	if asJSON {
		out := jsonOverview{Session: res.Session.ID(), Steps: []jsonOverviewStep{}, Summary: res.Summary,
			FreeSpace: free, Notes: []jsonNote{}}
		figs := map[string]overview.Figures{}
		for _, s := range res.Summary.Steps {
			figs[s.ID] = s.Figures
		}
		for _, r := range res.Steps {
			js := jsonOverviewStep{ID: r.ID, Title: a.overviewTitle(r.ID), State: r.State,
				Started: timePtr(r.Started), Ended: timePtr(r.Ended), Figures: figs[r.ID]}
			if r.Err != nil {
				js.Error = r.Err.Error()
			}
			out.Steps = append(out.Steps, js)
		}
		for _, n := range notes {
			out.Notes = append(out.Notes, jsonNote{n.RuleID, n.Path, n.Reason, n.Detail, n.Bytes})
		}
		if err := writeJSON(a.stdout, out); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(a.stdout)
		a.printOverviewSummary(res.Summary)
		a.printNotes(shown)
		if ferr != nil {
			fmt.Fprintf(a.stdout, "Free space: unknown (%v)\n", ferr)
		} else {
			fmt.Fprintf(a.stdout, "Free space: %s, %s including purgeable\n", formatSize(free.Raw), formatSize(free.WithPurgeable))
		}
		fmt.Fprintln(a.stdout)
		a.printOverviewNext(res.Summary)
		// The summary already says it when a storage group needs the access.
		if titles := a.unreadableTitles(res.Session.Groups()); len(titles) > 0 && len(res.Summary.Storage.NoAccess) == 0 {
			a.printAccessHelpFor(titles, anyPartlyRead(res.Session.Groups()))
		}
	}
	for _, r := range res.Steps {
		switch r.State {
		case scanner.StepFailed, scanner.StepTimedOut, scanner.StepBusy:
			return &exitCode{exitError, nil}
		}
	}
	return nil
}

// stepLine words the result of one step from its figures. The engine computes
// the figures; this only words them.
func (a *app) stepLine(rec scanner.StepRecord, fig overview.Figures) string {
	switch rec.State {
	case scanner.StepFailed:
		msg := "unknown error"
		if rec.Err != nil {
			msg = rec.Err.Error()
		}
		return "could not finish: " + visible(msg) + notListed(rec.ID)
	case scanner.StepTimedOut:
		return "stopped at its time limit" + notListed(rec.ID)
	case scanner.StepSkipped:
		return "skipped"
	case scanner.StepBusy:
		return "busy: a clean of this module is running"
	}
	switch {
	case fig.Storage != nil:
		s := fig.Storage
		var parts []string
		if s.Ready.Items > 0 {
			parts = append(parts, fmt.Sprintf("ready %s in %s", formatSize(s.Ready.Size), plural(s.Ready.Items, "item")))
		}
		if s.Look.Items > 0 {
			parts = append(parts, fmt.Sprintf("worth a look %s in %s", formatSize(s.Look.Size), plural(s.Look.Items, "item")))
		}
		if s.Blocked.Items > 0 {
			parts = append(parts, fmt.Sprintf("%s blocked by a running app", formatSize(s.Blocked.Size)))
		}
		if s.Unreadable.Items > 0 {
			parts = append(parts, fmt.Sprintf("%s could not be read in full", plural(s.Unreadable.Items, "item")))
		}
		if s.Unremovable.Items > 0 {
			parts = append(parts, fmt.Sprintf("%s the tool will not remove", plural(s.Unremovable.Items, "item")))
		}
		if s.NoAccessGroups > 0 {
			parts = append(parts, fmt.Sprintf("%s need Full Disk Access", plural(s.NoAccessGroups, "group")))
		}
		if len(parts) == 0 {
			return "nothing found"
		}
		return strings.Join(parts, "; ")
	case fig.Apps != nil:
		f := fig.Apps
		parts := []string{plural(f.Installed, "app") + " installed"}
		if f.Unused.Items > 0 {
			parts = append(parts, fmt.Sprintf("%s not opened for six months (%s)", plural(f.Unused.Items, "app"), formatSize(f.Unused.Size)))
		}
		if f.Leftovers.Items > 0 {
			parts = append(parts, fmt.Sprintf("%s of removed apps (%s)", plural(f.Leftovers.Items, "leftover"), formatSize(f.Leftovers.Size)))
		}
		if f.IndexIncomplete != "" {
			parts = append(parts, "the list of apps was incomplete: "+visible(f.IndexIncomplete))
		}
		return strings.Join(parts, "; ")
	case fig.Memory != nil:
		f := fig.Memory
		line := "pressure " + f.Pressure
		if f.Apps > 0 {
			line += fmt.Sprintf("; about %s held by %s you could quit", formatMem(f.Estimate), plural(f.Apps, "app"))
		}
		if f.Unread > 0 {
			line += fmt.Sprintf("; %s of other users were not read", pluralWord(f.Unread, "process", "processes"))
		}
		return line
	case fig.Startup != nil:
		f := fig.Startup
		line := fmt.Sprintf("%s, %d on", plural(f.Rows, "item"), f.On)
		if f.Broken > 0 {
			line += fmt.Sprintf("; %d broken, %d can be removed here", f.Broken, f.Removable)
		}
		return line
	}
	return "done"
}

// sizeAbout words a size, with "about" when it is an estimate.
func sizeAbout(n int64, about bool) string {
	if about {
		return "about " + formatSize(n)
	}
	return formatSize(n)
}

// printOverviewSummary prints the cards of the summary in a fixed
// order. Every group with an item is there, also those nobody can tick.
func (a *app) printOverviewSummary(s overview.Summary) {
	out := a.stdout
	// Ready to clean.
	st := s.Storage
	if st.Ready.Items == 0 {
		fmt.Fprintln(out, "Ready to clean: nothing")
	} else {
		fmt.Fprintf(out, "Ready to clean: %s can be freed now, in %s\n", sizeAbout(st.Ready.Size, st.Ready.About), plural(st.Ready.Items, "item"))
		for _, m := range st.Ready.Modules {
			fmt.Fprintf(out, "  %-17s %s in %s\n", a.overviewTitle(m.Module), formatSize(m.Size), plural(m.Items, "item"))
		}
	}
	for _, b := range st.Blocked.By {
		printLine(out, "  %s more after you quit %s", formatSize(b.Size), b.Name)
	}
	if st.Blocked.Background.Items > 0 {
		fmt.Fprintf(out, "  %s more is in use by background services of macOS and is left alone\n", formatSize(st.Blocked.Background.Size))
	}
	if n := st.Blocked.EmptyOwners; n > 0 {
		fmt.Fprintf(out, "  %s hold only items of 0 B\n", pluralWord(n, "other running app or service", "other running apps or services"))
	}
	if st.Blocked.UnknownItems > 0 {
		fmt.Fprintf(out, "  %s more that cannot be cleaned because it is not known whether its app runs\n", formatSize(st.Blocked.UnknownSize))
	}
	if n := st.Blocked.OtherItems; n > 0 {
		fmt.Fprintf(out, "  %s (%s) left alone for another reason\n", plural(n, "item"), formatSize(st.Blocked.OtherSize))
	}
	if st.Unreadable.Items > 0 {
		fmt.Fprintf(out, "  %s (%s) could not be read in full and are left alone\n", plural(st.Unreadable.Items, "item"), formatSize(st.Unreadable.Size))
	}
	for _, m := range st.Modules {
		switch m.State {
		case scanner.StepFailed, scanner.StepTimedOut, scanner.StepSkipped, scanner.StepBusy:
			fmt.Fprintf(out, "  %s: %s, so it is not in these figures\n", a.overviewTitle(m.Module), m.State)
		}
	}
	fmt.Fprintln(out)

	// Worth a look.
	if st.Look.Items == 0 && len(st.NoAccess) == 0 && len(st.PartAccess) == 0 {
		fmt.Fprintln(out, "Worth a look: nothing")
	} else {
		fmt.Fprintf(out, "Worth a look: %s in %s\n", sizeAbout(st.Look.Size, st.Look.About), plural(st.Look.Items, "item"))
		for _, g := range st.Look.Groups {
			fmt.Fprintf(out, "  %s [%s]  %s in %s  %s\n", a.groupTitle(g.Group), g.Group, formatSize(g.Size), plural(g.Items, "item"), lookWhere(g))
		}
		for _, g := range st.NoAccess {
			fmt.Fprintf(out, "  %s [%s]  cannot be read (needs Full Disk Access)\n", a.groupTitle(g), g)
		}
		for _, g := range st.PartAccess {
			fmt.Fprintf(out, "  %s [%s]  some folders could not be read (needs Full Disk Access)\n", a.groupTitle(g), g)
		}
		if n := len(st.NoAccess) + len(st.PartAccess); n > 0 {
			if len(st.NoAccess) == 0 {
				fmt.Fprintln(out, "  Some folders could not be read because Preen has no Full Disk Access. To let it read them:")
			} else {
				fmt.Fprintf(out, "  %s could not be read because Preen has no Full Disk Access. To let it read them:\n", plural(len(st.NoAccess), "group"))
			}
			fmt.Fprintln(out, "  System Settings > Privacy & Security > Full Disk Access, switch on the app you run preen from, then reopen it.")
		}
	}
	fmt.Fprintln(out)

	// Apps you may not need.
	ap := s.Apps
	switch {
	case ap.State != scanner.StepDone:
		fmt.Fprintf(out, "Apps you may not need: not looked at (%s)\n", ap.State)
	case ap.UnusedCount == 0:
		fmt.Fprintf(out, "Apps you may not need: no app unused for %d months\n", s.Rules.UnusedMonths)
	default:
		fmt.Fprintf(out, "Apps you may not need: %s not opened for %d months, %s\n", plural(ap.UnusedCount, "app"), s.Rules.UnusedMonths, formatSize(ap.UnusedSize))
		for _, u := range ap.Unused {
			line := fmt.Sprintf("  %-28s %10s  last opened %s", visible(u.Name), formatSize(u.Size), formatDate(u.LastOpened))
			if u.ViaFinder {
				line += "  asks for an administrator password"
			}
			fmt.Fprintln(out, line)
		}
		if more := ap.UnusedCount - len(ap.Unused); more > 0 {
			fmt.Fprintf(out, "  and %d more\n", more)
		}
	}
	if ap.NoDateCount > 0 {
		fmt.Fprintf(out, "  %s have no last-opened date and were not judged\n", plural(ap.NoDateCount, "app"))
	}
	if ap.IndexIncomplete != "" {
		printLine(out, "  the list of installed apps was incomplete: %s", ap.IndexIncomplete)
	}
	fmt.Fprintln(out)

	// Leftovers.
	if ap.Leftovers.Items == 0 {
		fmt.Fprintln(out, "Leftovers of removed apps: none")
	} else {
		fmt.Fprintf(out, "Leftovers of removed apps: %s, %s\n", plural(ap.Leftovers.Items, "leftover"), formatSize(ap.Leftovers.Size))
	}
	fmt.Fprintln(out)

	a.printOverviewMemory(s.Memory)
	fmt.Fprintln(out)
	a.printOverviewStartup(s)
	fmt.Fprintln(out)
}

// lookWhere says where the items of a group go and what a yes it takes.
func lookWhere(g overview.LookGroup) string {
	var w string
	switch {
	case g.Group == "trash":
		return "emptying deletes for good"
	case g.ToTrash:
		w = "to the Trash"
	case g.Remove == "command":
		w = "removed by its tool"
	default:
		w = "deleted"
	}
	if g.Risk == "never-auto" {
		w += ", each needs a yes"
	}
	return w
}

func (a *app) printOverviewMemory(m overview.Memory) {
	out := a.stdout
	switch {
	case m.State != scanner.StepDone:
		if m.Error != "" {
			printLine(out, "Memory: could not be read: %s", m.Error)
		} else {
			fmt.Fprintf(out, "Memory: not looked at (%s)\n", m.State)
		}
		return
	case m.Fine:
		fmt.Fprintf(out, "Memory: fine (pressure %s, %s of %s in use)\n", m.Pressure, formatMem(m.Used), formatMem(m.Installed))
	case len(m.Apps) == 0:
		fmt.Fprintf(out, "Memory: pressure %s; no app you could quit holds more than a tenth of memory\n", m.Pressure)
	default:
		fmt.Fprintf(out, "Memory: about %s held by %s you could quit (pressure %s)\n", formatMem(m.Estimate), plural(m.Over, "app"), m.Pressure)
	}
	for _, x := range m.Apps {
		line := fmt.Sprintf("  %-28s about %s", visible(x.Name), formatMem(x.Footprint))
		if x.Heavy {
			line += "  heavy"
		}
		fmt.Fprintln(out, line)
	}
	if m.SwapUsed > 0 {
		fmt.Fprintf(out, "  swap used: %s\n", formatMem(m.SwapUsed))
	}
	if m.Cached > 0 {
		fmt.Fprintf(out, "  %s is cached files, which macOS gives back by itself when apps need memory\n", formatMem(m.Cached))
	}
	if m.Unread > 0 {
		fmt.Fprintf(out, "  %s of other users were not read\n", pluralWord(m.Unread, "process", "processes"))
	}
	if len(m.Apps) > 0 {
		fmt.Fprintln(out, "  Quitting an app gives back up to about its share. Part of it may be compressed and take less room now.")
	}
}

func (a *app) printOverviewStartup(s overview.Summary) {
	out := a.stdout
	st := s.Startup
	switch {
	case st.State != scanner.StepDone:
		if st.Error != "" {
			printLine(out, "Startup: could not be read: %s", st.Error)
		} else {
			fmt.Fprintf(out, "Startup: not looked at (%s)\n", st.State)
		}
		return
	case st.BrokenCount == 0:
		fmt.Fprintln(out, "Startup: nothing broken")
		return
	}
	fmt.Fprintf(out, "Startup: %s\n", plural(st.BrokenCount, "broken startup item"))
	for _, b := range st.Broken {
		name := b.AppName
		if name == "" {
			name = b.GoneApp
		}
		if name == "" {
			name = b.Label
		}
		if name == b.Label {
			fmt.Fprintf(out, "  %s\n", visible(name))
		} else {
			fmt.Fprintf(out, "  %s (%s)\n", visible(name), visible(b.Label))
		}
		if b.BrokenWhy != "" {
			fmt.Fprintf(out, "    why: %s\n", visible(b.BrokenWhy))
		}
		if b.Program != "" {
			fmt.Fprintf(out, "    program: %s\n", visible(b.Program))
		}
		switch b.Outcome {
		case overview.Removable:
			fmt.Fprintf(out, "    you can remove it: %s\n", startupRemoveCommand(b.Label))
		case overview.NeedsAdmin:
			fmt.Fprintf(out, "    an administrator removes it: %s\n", visible(b.Command))
		default:
			fmt.Fprintf(out, "    cannot be removed here: %s\n", visible(b.CannotWhy))
		}
	}
	fmt.Fprintf(out, "  Removed here: %d. Removed by an administrator: %d. Listed only: %d.\n",
		st.RemovableCount, st.NeedsAdminCount, st.CannotCount)
}

// printOverviewNext says what to run next, in words and as commands.
func (a *app) printOverviewNext(s overview.Summary) {
	out := a.stdout
	fmt.Fprintln(out, "To clean what is ready:      preen clean all --apply    (without --apply it is a dry run)")
	fmt.Fprintln(out, "                             It scans again, so its totals may differ a little from these.")
	if s.Startup.RemovableCount > 0 {
		for _, b := range s.Startup.Broken {
			if b.Outcome == overview.Removable {
				fmt.Fprintf(out, "To remove a broken item:     %s\n", startupRemoveCommand(b.Label))
			}
		}
	}
	fmt.Fprintln(out, "To look at an unused app:    preen scan applications")
	fmt.Fprintln(out, "To quit a heavy app:         preen memory quit <name>")
	fmt.Fprintln(out, "To act on a broken item:     preen startup")
}

// pluralWord is plural for a word with its own plural.
func pluralWord(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// notListed says that what a module step had not reached is not in the lists.
func notListed(step string) string {
	if step == overview.StepMemory || step == overview.StepStartup {
		return ""
	}
	return " (what it had not reached is not listed)"
}

// startupRemoveCommand is the command that removes one startup item, to be
// copied. The "--" ends the flags, so that a label that starts with a dash is
// still a name.
// A label that holds a control character is not put in a command a person
// would paste: the command is then the list, where the item can be chosen.
func startupRemoveCommand(label string) string {
	if visible(label) != label {
		return "preen startup"
	}
	return "preen startup remove --apply -- " + shellWord(label)
}
