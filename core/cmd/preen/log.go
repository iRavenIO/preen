package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/records"
)

func init() { commands = append(commands, newLogCmd) }

func newLogCmd(a *app) *cobra.Command {
	var (
		asJSON bool
		n      int
	)
	cmd := &cobra.Command{
		Use:   "log",
		Short: "Show the operations log, newest last",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if n < 1 {
				return usageErr("-n must be at least 1")
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			// Keep only the last n records while reading.
			var ring []records.Entry
			// An asked line whose item has no outcome line after it means
			// the engine stopped during the delete. The whole log is read to
			// find them, not only the lines shown.
			open := map[string]bool{}
			last := unended{}
			err = e.Records().ReadEntries(func(r records.Entry) error {
				if r.Run == nil && r.Quit == nil && r.Free == nil && r.Root == nil && r.Startup == nil && r.Permission == nil && r.Maintenance == nil && r.Update == nil {
					if r.Record.State == records.Asked {
						open[askedKey(r.Record)] = true
					} else {
						delete(open, askedKey(r.Record))
					}
				}
				switch {
				case r.Maintenance != nil:
					last.note(maintenanceKey(*r.Maintenance), r.Maintenance.Time, r.Maintenance.State)
				case r.Update != nil:
					last.note(updateKey(*r.Update), r.Update.Time, r.Update.State)
				}
				if len(ring) == n {
					copy(ring, ring[1:])
					ring = ring[:n-1]
				}
				ring = append(ring, r)
				return nil
			})
			var damaged *records.DamagedLog
			if errors.As(err, &damaged) {
				printLine(a.stderr, "preen: %d lines of the log are damaged and are not shown (line %d of %s first)",
					damaged.Count, damaged.Lines[0], damaged.Path)
			} else if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(a.stdout, append([]records.Entry{}, ring...))
			}
			for _, en := range ring {
				if en.Run != nil {
					printRun(a.stdout, *en.Run)
					continue
				}
				if en.Quit != nil {
					printQuit(a.stdout, *en.Quit)
					continue
				}
				if en.Free != nil {
					printFree(a.stdout, *en.Free)
					continue
				}
				if en.Root != nil {
					printRoot(a.stdout, *en.Root)
					continue
				}
				if en.Startup != nil {
					printStartupLine(a.stdout, *en.Startup)
					continue
				}
				if en.Permission != nil {
					printPermission(a.stdout, *en.Permission)
					continue
				}
				if m := en.Maintenance; m != nil {
					state := m.State
					if state == stateAsked && last.has(maintenanceKey(*m), m.Time) {
						state += "  " + noEndWords
					}
					printLine(a.stdout, "%s  maintenance  %s  %s", m.Time.Local().Format(time.DateTime), m.Task, state)
					continue
				}
				if u := en.Update; u != nil {
					reason := u.Reason
					if reason == "" {
						reason = "-"
					}
					if u.State == stateAsked && last.has(updateKey(*u), u.Time) {
						reason = noEndWords
					}
					printLine(a.stdout, "%s  update  %s  %s -> %s  %s  %s", u.Time.Local().Format(time.DateTime),
						u.Name, u.From, u.To, u.State, reason)
					continue
				}
				r := en.Record
				dry := ""
				if r.DryRun {
					dry = " (dry run)"
				}
				reason := r.Reason
				if reason == "" {
					reason = "-"
				}
				if r.State == records.Asked && open[askedKey(r)] {
					reason = noOutcomeWords
				}
				printLine(a.stdout, "%s  %-8s %-16s %10s  %s%s",
					r.Time.Local().Format("2006-01-02 15:04:05"), r.State, reason,
					formatSize(r.Bytes), r.Path, dry)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON list")
	cmd.Flags().IntVarP(&n, "lines", "n", 50, "how many of the last lines to show")
	return cmd
}

// noOutcomeWords is what the log says of an asked line that has no outcome
// line after it.
const noOutcomeWords = "started, no outcome: may be partly deleted"

// stateAsked is the state of a line written before a maintenance task or an
// update starts.
const stateAsked = "asked"

// noEndWords is the same for a maintenance task or an update.
const noEndWords = "started, no outcome: it may not have finished"

// unended holds, for each task or update, the times of the asked lines that no
// outcome line follows.
type unended map[string][]time.Time

func (e unended) note(key string, at time.Time, state string) {
	if state == stateAsked {
		e[key] = append(e[key], at)
	} else if n := len(e[key]); n > 0 {
		e[key] = e[key][:n-1]
	}
}

func (e unended) has(key string, at time.Time) bool {
	return slices.ContainsFunc(e[key], at.Equal)
}

func maintenanceKey(m records.MaintenanceRecord) string { return "maintenance\x00" + m.Task }

func updateKey(u records.UpdateRecord) string { return "update\x00" + u.BundleID + "\x00" + u.Name }

// askedKey names the item an asked line and its outcome line share.
func askedKey(r records.Record) string { return r.Plan + "\x00" + r.Item }

// printRun shows the line that closes a run.
func printRun(w io.Writer, r records.Run) {
	counts := fmt.Sprintf("%d deleted, %d trashed, %d skipped, %d failed", r.Deleted, r.Trashed, r.Skipped, r.Failed)
	if r.Quarantined > 0 {
		counts += fmt.Sprintf(", %d quarantined", r.Quarantined)
	}
	line := fmt.Sprintf("%s  run  %s  %s freed", r.Time.Local().Format("2006-01-02 15:04"), counts, formatSize(r.FreedBytes))
	if r.Quits > 0 {
		line += "  " + plural(r.Quits, "app") + " asked to quit"
	}
	if r.Settings > 0 {
		line += "  permissions and settings of " + plural(r.Settings, "app") + " handled"
	}
	if r.FreeBefore != nil && r.FreeAfter != nil {
		line += fmt.Sprintf("  free space %s -> %s", formatSize(*r.FreeBefore), formatSize(*r.FreeAfter))
	}
	fmt.Fprintln(w, line)
}

// printQuit shows the line of one request to quit an app: what was asked, of
// which app, and what came of it.
func printQuit(w io.Writer, q records.QuitRecord) {
	who := q.Name
	if q.BundleID != "" {
		who += " (" + q.BundleID + ")"
	}
	verb := "quit"
	if q.Force {
		verb = "force quit"
	}
	if q.Via == records.ViaReopen {
		if q.State == records.QuitOpened {
			fmt.Fprintln(w, safeLogLine(q.Time, "quit", "Preen opened "+q.Name+" again", q.Reason, q.Detail))
		} else {
			fmt.Fprintln(w, safeLogLine(q.Time, "quit", "Preen could not open "+q.Name+" again", q.Reason, q.Detail))
		}
		return
	}
	var what string
	switch q.State {
	case records.QuitAsked:
		what = "asked " + who + " to " + verb
	case records.QuitDone:
		what = who + " ended after the request to " + verb
	case records.QuitStillRunning:
		what = who + " is still running after the request to " + verb
	case records.QuitGone:
		what = who + " was no longer running"
	case records.QuitRefused:
		what = "the request to " + verb + " " + who + " was refused"
	case records.QuitFailed:
		what = "the request to " + verb + " " + who + " failed"
	default:
		what = string(q.State) + " " + who
	}
	switch q.Via {
	case records.ViaUninstall:
		what += " for an uninstall"
	case records.ViaClean:
		what += " to clean"
	}
	fmt.Fprintln(w, safeLogLine(q.Time, "quit", what, q.Reason, q.Detail))
}

// printFree shows the line of one emptying of the file cache: what happened
// and, when the line holds them, the free memory and the cached files before
// and after. A line written before the figures were kept shows none.
func printFree(w io.Writer, f records.FreeRecord) {
	var what string
	switch f.State {
	case records.FreeAsked:
		what = "asked to empty the file cache"
	case records.FreeDone:
		what = "emptied the file cache"
	case records.FreeRefused:
		what = "emptying the file cache was refused"
	case records.FreeFailed:
		what = "emptying the file cache failed"
		if f.Exit > 0 {
			what += fmt.Sprintf(" (exit status %d)", f.Exit)
		}
	default:
		what = string(f.State) + " emptying the file cache"
	}
	what += freeFigures(f)
	fmt.Fprintln(w, safeLogLine(f.Time, "free", what, f.Reason, f.Detail))
}

// printRoot shows the line of one action of the root engine: what was asked,
// of what, and what came of it.
func printRoot(w io.Writer, r records.RootRecord) {
	what := r.Action
	switch {
	case r.Label != "":
		what += " " + r.Label
	case r.Path != "":
		what += " " + r.Path
	case r.BundleID != "":
		what += " " + r.BundleID
	}
	switch r.State {
	case records.RootAsked:
		what = "asked " + what
	case records.RootDone:
		what = "did " + what
		if r.TrashedTo != "" {
			what += " (now " + r.TrashedTo + ")"
		}
	case records.RootMoved:
		what = "moved " + what
		if r.TrashedTo != "" {
			what += " (now " + r.TrashedTo + ", being handed over to you)"
		}
	case records.RootRefused:
		what = "refused " + what
	case records.RootFailed:
		what = "failed " + what
		if r.TrashedTo != "" {
			what += " (item is " + r.TrashedTo + ")"
		}
	default:
		what = string(r.State) + " " + what
	}
	what += rootSwitchWords(r) + launchctlForms(r.Runs)
	fmt.Fprintln(w, safeLogLine(r.Time, "root", what, r.Reason, r.Detail))
}

// rootSwitchWords says in plain words what disable-daemon and enable-daemon
// did or were asked to do, as a note after the action's name. The other actions
// have none.
func rootSwitchWords(r records.RootRecord) string {
	var verb, done string
	switch r.Action {
	case "disable-daemon":
		verb, done = "to switch it off", "switched off"
	case "enable-daemon":
		verb, done = "to switch it on", "switched on"
	default:
		return ""
	}
	if r.State == records.RootAsked {
		return " (asked " + verb + ")"
	}
	if r.State == records.RootDone {
		return " (" + done + ")"
	}
	return " (" + verb + ")"
}

// launchctlForms lists the forms of launchctl an action ran, in order, each
// with its exit status. It is empty when the action ran none. A form is the
// verb and the label or the plist, never anything of the job's arguments.
func launchctlForms(runs []records.StartupRun) string {
	if len(runs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(runs))
	for _, r := range runs {
		parts = append(parts, fmt.Sprintf("launchctl %s (exit status %d)", visible(r.Form), r.Exit))
	}
	return ", ran " + strings.Join(parts, ", ")
}

// startupWords gives the two forms of an action on a startup item that a line
// of the log uses: what was asked and what was done.
func startupWords(action string) (ask, done string) {
	switch action {
	case "off":
		return "switch off", "switched off"
	case "on":
		return "switch on", "switched on"
	case "remove":
		return "move to the Trash", "moved to the Trash"
	case "stop-job":
		return "end the job of", "ended"
	}
	return action, action + " done"
}

// printStartupLine shows the line of one action on a startup item: what was
// asked, of which item, what came of it and the forms of launchctl that ran.
// The arguments of the job are never in a line.
func printStartupLine(w io.Writer, s records.StartupRecord) {
	ask, done := startupWords(s.Action)
	who := visible(s.Label)
	if s.App != "" {
		who += " (" + visible(s.App) + ")"
	}
	var what string
	switch s.State {
	case records.StartupAsked:
		what = "asked to " + ask + " " + who
	case records.StartupDone:
		what = who + " was " + done
		if s.TrashedTo != "" {
			what += " (now " + visible(s.TrashedTo) + ")"
		}
	case records.StartupRefused:
		what = "the request to " + ask + " " + who + " was refused"
	case records.StartupFailed:
		what = "the request to " + ask + " " + who + " failed"
		if s.TrashedTo != "" {
			what += " (the plist is " + visible(s.TrashedTo) + ")"
		}
	default:
		what = string(s.State) + " " + ask + " " + who
	}
	what += launchctlForms(s.Runs)
	fmt.Fprintln(w, safeLogLine(s.Time, "startup", what, s.Reason, s.Detail))
}

// logLine is the time, the kind of line, what happened, and the reason and
// detail when there are any.
func logLine(t time.Time, kind, what, reason, detail string) string {
	reason, detail = visible(reason), visible(detail)
	line := fmt.Sprintf("%s  %-5s %s", t.Local().Format("2006-01-02 15:04:05"), kind, what)
	switch {
	case reason != "" && detail != "":
		line += ": " + reason + " (" + detail + ")"
	case reason != "":
		line += ": " + reason
	case detail != "":
		line += ": " + detail
	}
	return line
}

// freeFigures says the figures of a free line, each as "before -> after", or
// as the one value that was read, with ", " in front. It is empty for a line
// without figures.
func freeFigures(f records.FreeRecord) string {
	one := func(label string, before, after *uint64) string {
		switch {
		case before != nil && after != nil:
			return fmt.Sprintf(", %s %s -> %s", label, formatMem(*before), formatMem(*after))
		case before != nil:
			return fmt.Sprintf(", %s %s before", label, formatMem(*before))
		case after != nil:
			return fmt.Sprintf(", %s %s after", label, formatMem(*after))
		}
		return ""
	}
	return one("free memory", f.FreeBefore, f.FreeAfter) + one("cached files", f.CachedBefore, f.CachedAfter)
}

// printPermission shows the line of one reset of a permission: what was asked,
// of which app, the program that was run with its exit status, and what the
// read back found. Nothing of the privacy database is in a line.
func printPermission(w io.Writer, r records.PermissionRecord) {
	who := visible(r.App)
	if r.BundleID != "" {
		who += " (" + visible(r.BundleID) + ")"
	}
	what := visible(r.Service) + " of " + who
	if r.Action != "reset" {
		what = visible(r.Action) + " " + what
	}
	switch r.State {
	case records.PermissionAsked:
		what = "asked to reset " + what
	case records.PermissionDone:
		what = "reset " + what
	case records.PermissionRefused:
		what = "the request to reset " + what + " was refused"
	case records.PermissionFailed:
		what = "the request to reset " + what + " failed"
	case records.PermissionSkipped:
		what = "skipped the reset of " + what
	default:
		what = string(r.State) + " " + what
	}
	if len(r.Args) > 0 {
		what += ", ran tccutil " + visible(strings.Join(r.Args, " "))
		if r.Exit != nil {
			what += fmt.Sprintf(" (exit status %d)", *r.Exit)
		}
	}
	switch r.Verified {
	case records.VerifiedGone:
		what += ", checked: gone"
	case records.VerifiedStillThere:
		what += ", checked: still there"
	case records.VerifiedUnknown:
		what += ", could not be checked"
	}
	if r.Via == records.ViaRoot {
		what += " (as root)"
	}
	fmt.Fprintln(w, safeLogLine(r.Time, "perm", what, r.Reason, r.Detail))
}

// safeLogLine is logLine made safe for the terminal as a whole.
func safeLogLine(t time.Time, kind, what, reason, detail string) string {
	return visible(logLine(t, kind, what, reason, detail))
}
