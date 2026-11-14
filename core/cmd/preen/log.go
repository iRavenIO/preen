package main

import (
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/records"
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
			ring := make([]records.Entry, 0, n)
			err = e.Records().ReadEntries(func(r records.Entry) error {
				if len(ring) == n {
					copy(ring, ring[1:])
					ring = ring[:n-1]
				}
				ring = append(ring, r)
				return nil
			})
			if err != nil {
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
				r := en.Record
				dry := ""
				if r.DryRun {
					dry = " (dry run)"
				}
				reason := r.Reason
				if reason == "" {
					reason = "-"
				}
				fmt.Fprintf(a.stdout, "%s  %-8s %-16s %10s  %s%s\n",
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

// printRun shows the line that closes a run.
func printRun(w io.Writer, r records.Run) {
	line := fmt.Sprintf("%s  run  %d deleted, %d trashed, %d skipped, %d failed  %s freed",
		r.Time.Local().Format("2006-01-02 15:04"), r.Deleted, r.Trashed, r.Skipped, r.Failed,
		formatSize(r.FreedBytes))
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
	fmt.Fprintln(w, logLine(q.Time, "quit", what, q.Reason, q.Detail))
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
	fmt.Fprintln(w, logLine(f.Time, "free", what, f.Reason, f.Detail))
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
	fmt.Fprintln(w, logLine(r.Time, "root", what, r.Reason, r.Detail))
}

// logLine is the time, the kind of line, what happened, and the reason and
// detail when there are any.
func logLine(t time.Time, kind, what, reason, detail string) string {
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
