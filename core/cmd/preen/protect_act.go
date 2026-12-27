package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
)

// openRunLog opens the run log the engine writes to.
func openRunLog() (*records.Store, error) {
	dir, err := paths.Expand("~/Library/Application Support/preen")
	if err != nil {
		return nil, err
	}
	return records.Open(dir)
}

func (a *app) protectHome() (string, error) {
	home, err := paths.Expand("~")
	if err != nil {
		return "", &exitCode{exitError, err}
	}
	return home, nil
}

type protectCleanJSON struct {
	DryRun  bool         `json:"dry_run"`
	Plan    string       `json:"plan"`
	Digest  string       `json:"digest"`
	Expires string       `json:"expires"`
	Results []act.Result `json:"results"`
	Note    string       `json:"note,omitempty"`
}

func newProtectCleanCmd(a *app) *cobra.Command {
	var apply, deletePermanently, asJSON bool
	var picks, keeps []string
	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Quarantine, delete or keep what the Protection scan found. A dry run unless --apply",
		Long: "Runs a fresh Protection scan and makes a plan from it. No path is taken from you.\n" +
			"Malware and Adware are picked with the choice Quarantine; Suspicious only when you name it with --pick ID.\n" +
			"--keep ID keeps a finding: it is put on the list of findings you keep and not raised again.\n" +
			"For each finding the order is: switch off what starts it (launchd would start it again after a stop), stop its programs, then move it to the quarantine.\n" +
			"--delete-permanently deletes instead of quarantining, for this run only (with --apply the count is typed at a terminal).\n" +
			"Without --apply nothing is changed.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if deletePermanently {
				switch {
				case a.isRoot():
					fmt.Fprintln(a.stderr, "preen: deleting permanently is never done as root; run preen as yourself; nothing was run")
					return &exitCode{exitUsage, nil}
				case apply && (!a.isTerminal(a.stdin) || a.isTerminalOut == nil || !a.isTerminalOut(a.stderr)):
					fmt.Fprintln(a.stderr, "preen: deleting permanently asks you to type the number of findings at a terminal, and shows the list there; no flag stands for it; nothing was run")
					return &exitCode{exitUsage, nil}
				}
			}
			if a.isRoot() {
				fmt.Fprintln(a.stderr, "preen: preen protect clean is not run as root; the helper acts on root's findings; run it as yourself; nothing was run")
				return &exitCode{exitUsage, nil}
			}
			home, err := a.protectHome()
			if err != nil {
				return err
			}
			o := scan.Options{Home: home, Version: a.version}
			// Without the keep list a finding the person chose to keep would
			// be acted on, so a list that cannot be read stops the run.
			st, err := ignore.OpenAt(home)
			if err == nil {
				o.Ignore, err = st.Matcher()
			}
			if err != nil {
				return &exitCode{exitError, fmt.Errorf("the list of kept findings cannot be read, so nothing was run: %w", err)}
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			res, err := protectScan(ctx, o)
			if ctx.Err() != nil {
				return &exitCode{exitError, errors.New("stopped; nothing was changed")}
			}
			if err != nil {
				return &exitCode{exitError, err}
			}
			p, err := act.BuildPlan(res, act.Options{Home: home, Picks: picks, Keeps: keeps, Delete: deletePermanently})
			if err != nil {
				fmt.Fprintf(a.stderr, "preen: %s nothing was run\n", visible(err.Error()))
				return &exitCode{exitUsage, nil}
			}
			ro := act.RunOptions{Apply: apply}
			if apply {
				log, err := openRunLog()
				if err != nil {
					return &exitCode{exitError, err}
				}
				ro.Log = log
				if n, size := p.DeleteCount(); n > 0 {
					if !a.askProtectDelete(p, n, size) {
						if asJSON {
							fmt.Fprintln(a.stderr, "Nothing was deleted.")
						} else {
							fmt.Fprintln(a.stdout, "Nothing was deleted.")
						}
						return &exitCode{exitDeclined, nil}
					}
					ro.ConfirmedCount = &n
				}
			}
			if apply {
				e, err := a.engine()
				if err != nil {
					return err
				}
				unlock, err := e.Hold(false)
				if err != nil {
					return err
				}
				defer unlock()
			}
			if ctx.Err() != nil {
				return &exitCode{exitError, errors.New("stopped; nothing was changed")}
			}
			results, err := act.Execute(ctx, p, ro)
			if err != nil {
				fmt.Fprintf(a.stderr, "preen: %s\n", visible(err.Error()))
				return &exitCode{exitError, nil}
			}
			bad := false
			for _, r := range results {
				if r.State == act.StateFailed || r.State == act.StateRefused {
					bad = true
				}
			}
			if asJSON {
				out := protectCleanJSON{DryRun: !apply, Plan: p.ID, Digest: p.Digest, Expires: p.Expires.Format("2006-01-02T15:04:05Z07:00"), Results: results}
				enc := json.NewEncoder(a.stdout)
				enc.SetIndent("", "  ")
				if err := enc.Encode(out); err != nil {
					return &exitCode{exitError, err}
				}
			} else {
				printProtectResults(a.stdout, results, apply)
			}
			if ctx.Err() != nil {
				return &exitCode{exitError, errors.New("the run was stopped before it was done")}
			}
			if apply && bad {
				return &exitCode{exitFailed, nil}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&apply, "apply", false, "do it; without this flag nothing is changed")
	f.BoolVar(&deletePermanently, "delete-permanently", false, "delete the picked findings instead of quarantining them (for this run only)")
	f.StringArrayVar(&picks, "pick", nil, "act on this finding of the Suspicious group too (an id from preen protect scan --json)")
	f.StringArrayVar(&keeps, "keep", nil, "keep this finding: it is not raised again")
	f.BoolVar(&asJSON, "json", false, "print the result as JSON")
	return cmd
}

func printProtectResults(w io.Writer, rs []act.Result, apply bool) {
	if len(rs) == 0 {
		fmt.Fprintln(w, "Nothing to do.")
		return
	}
	if !apply {
		fmt.Fprintln(w, "Dry run. Nothing was changed. Add --apply to do it.")
	}
	for _, r := range rs {
		name := visible(r.Path)
		if name == "" {
			name = "(no file found)"
		}
		fmt.Fprintf(w, "\n%s\n", name)
		head := string(r.Choice)
		if r.State == act.StateRefused || r.State == act.StateFailed {
			fmt.Fprintf(w, "  %s (%s): %s\n", r.State, r.Reason, visible(r.Line))
			continue
		}
		fmt.Fprintf(w, "  %s: %s\n", head, r.State)
		for _, s := range r.Steps {
			fmt.Fprintf(w, "  - %s\n", visible(s))
		}
		if r.Line != "" && len(r.Steps) == 0 {
			fmt.Fprintf(w, "  %s\n", visible(r.Line))
		}
		if r.Reason != "" {
			fmt.Fprintf(w, "  Note (%s).\n", r.Reason)
		}
		if r.Quarantine != "" {
			fmt.Fprintf(w, "  Quarantine entry %s. Put it back with: preen protect restore %s --apply\n", r.Quarantine, r.Quarantine)
		}
	}
}

// askProtectDelete shows what a permanent delete will do and asks for the
// number to be typed. It reports whether the exact number was typed.
func (a *app) askProtectDelete(p *act.Plan, n int, size int64) bool {
	w := a.stderr
	fmt.Fprintln(w)
	for _, it := range p.Items {
		if it.Refused == "" && it.Choice == act.Delete {
			fmt.Fprintf(w, "  %10s  %s\n", formatSize(it.Size), visible(it.Target))
		}
	}
	fmt.Fprintf(w, "These %s, %s, will be deleted permanently. This cannot be undone and the Trash will not keep a copy.\nType %d to delete them, anything else to stop: ",
		plural(n, "finding"), formatSize(size), n)
	line, _ := a.answer()
	fmt.Fprintln(w)
	return strings.TrimSpace(line) == strconv.Itoa(n)
}

func newProtectQuarantineCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "quarantine",
		Short: "Show what is in Preen's quarantine",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	var asJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List the quarantine entries",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := a.protectHome()
			if err != nil {
				return err
			}
			es, err := act.List(home)
			if err != nil {
				return &exitCode{exitError, err}
			}
			// The helper's entries come with sudo, each marked root.
			rootEs, rootNote := a.rootQuarantineEntries(cmd.Context())
			es = append(es, rootEs...)
			if asJSON {
				if es == nil {
					es = []act.ListEntry{}
				}
				enc := json.NewEncoder(a.stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(es)
			}
			if len(es) == 0 {
				fmt.Fprintln(a.stdout, "The quarantine is empty.")
				if rootNote != "" {
					fmt.Fprintln(a.stdout, visible(rootNote))
				}
				return nil
			}
			for _, e := range es {
				if e.Damaged != "" {
					printLine(a.stdout, "%s  damaged: %s", e.ID, e.Damaged)
					continue
				}
				who := ""
				if e.Root {
					who = "  (root)"
				}
				fmt.Fprintf(a.stdout, "%s  %s  %s  %s%s\n", e.ID, formatSize(e.Size), e.Time, visible(e.Path), who)
				if o := e.Origin; o != nil {
					fmt.Fprintf(a.stdout, "    From %s, session %s\n", visible(o.Agent), visible(o.Session))
				}
				if e.Note != "" {
					fmt.Fprintf(a.stdout, "    Note: %s\n", visible(e.Note))
				}
			}
			if rootNote != "" {
				fmt.Fprintln(a.stdout, visible(rootNote))
			}
			return nil
		},
	}
	list.Flags().BoolVar(&asJSON, "json", false, "print the list as JSON")
	cmd.AddCommand(list)
	return cmd
}

func newProtectRestoreCmd(a *app) *cobra.Command {
	var apply, asJSON bool
	cmd := &cobra.Command{
		Use:   "restore ID",
		Short: "Put a quarantined item back where it came from. A dry run unless --apply",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return usageErr("%q takes one quarantine id", cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := a.protectHome()
			if err != nil {
				return err
			}
			// An entry of the helper's quarantine is put back through the root engine,
			// by its id. Without --apply it only checks.
			var res act.RestoreResult
			rootEs, rootNote := a.rootQuarantineEntries(cmd.Context())
			if rootNote != "" {
				fmt.Fprintln(a.stderr, visible(rootNote))
			}
			if isRootEntry(rootEs, args[0]) {
				res, err = a.rootQuarantineRestore(cmd.Context(), args[0], apply)
			} else {
				res, err = act.Restore(home, args[0], apply)
				if err == nil && res.Reason != "" && res.Line == noSuchEntryLine && !a.isRoot() {
					res.Line += " An entry of the helper's quarantine is put back with sudo."
				}
			}
			if err != nil {
				return &exitCode{exitError, err}
			}
			if asJSON {
				enc := json.NewEncoder(a.stdout)
				enc.SetIndent("", "  ")
				if err := enc.Encode(res); err != nil {
					return &exitCode{exitError, err}
				}
			} else {
				fmt.Fprintln(a.stdout, visible(res.Line))
			}
			if res.Reason != "" {
				return &exitCode{exitError, nil}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "put it back; without this flag nothing is changed")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	return cmd
}

// noSuchEntryLine is the line act gives for an id that is not in the quarantine.
const noSuchEntryLine = "There is no such entry in the quarantine."

// errNoRootQuarantine says that the helper's quarantine is not read: the
// command does not run as root.
var errNoRootQuarantine = errors.New("the helper's quarantine is read with sudo")

// rootQuarantineEntries lists the helper's quarantine, each entry marked root.
// It returns a quiet note when they cannot be read.
func (a *app) rootQuarantineEntries(ctx context.Context) ([]act.ListEntry, string) {
	var es []act.ListEntry
	var err error
	switch {
	case a.rootQuarList != nil:
		es, err = a.rootQuarList(ctx)
	case !a.isRoot():
		err = errNoRootQuarantine
	default:
		var rs *rootSession
		if rs, err = a.rootEngine(nil, ""); err == nil {
			es, err = rs.e.ProtectQuarantine(ctx, rs.p)
		}
	}
	if err != nil {
		if errors.Is(err, errNoRootQuarantine) {
			return nil, "Entries of the helper's quarantine show when you run this with sudo."
		}
		return nil, "The helper's quarantine could not be read: " + visible(err.Error())
	}
	for i := range es {
		es[i].Root = true
	}
	return es, ""
}

// isRootEntry says whether id is an entry of the helper's quarantine.
func isRootEntry(es []act.ListEntry, id string) bool {
	for _, e := range es {
		if e.ID == id {
			return true
		}
	}
	return false
}

// rootQuarantineRestore puts one entry of the helper's quarantine back, by id.
func (a *app) rootQuarantineRestore(ctx context.Context, id string, apply bool) (act.RestoreResult, error) {
	if a.rootQuarRestore != nil {
		return a.rootQuarRestore(ctx, id, apply)
	}
	rs, err := a.rootEngine(nil, "")
	if err != nil {
		return act.RestoreResult{}, err
	}
	return rs.e.ProtectRestore(ctx, rs.p, id, !apply)
}
