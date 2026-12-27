package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	rootengine "github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// The commands of the root engine: sudo preen root scan, clean, moves, restore
// and finish. They need root, a dry run included, because a dry run reads sizes
// and entries that only root can read. The engine acts for the user that sudo
// ran the program for (root.FromSudo), who must be an administrator.

const noSystemEntries = "No system entries yet: this version of Preen has no entry for the system's own places, so there is nothing to scan or clean there."

// rootSession is what a command of the root engine works with.
type rootSession struct {
	e *engine.RootEngine
	p rootengine.Person
}

// rootEngine checks that the program runs as root, finds out for whom, and builds
// the root engine. Nothing is scanned, planned or logged by it beyond the engine's
// own start (root's log folder is opened and settled).
func (a *app) rootEngine(cmd *cobra.Command, line string) (*rootSession, error) {
	if !a.isRoot() {
		return nil, needsSudo(cmd, line)
	}
	p, err := rootengine.FromSudo()
	if err != nil {
		return nil, &exitCode{exitUsage, fmt.Errorf("%v; nothing was done", err)}
	}
	e, err := a.newRootEngine()
	if err != nil {
		return nil, fmt.Errorf("cannot start the root engine, so nothing was done: %w", err)
	}
	// The groups of the system entries are kept apart from the person's modules,
	// so their titles are looked up there first.
	cat := e.Catalogue()
	rootTitles := map[string]string{}
	for _, g := range cat.RootGroups() {
		rootTitles[g.ID] = g.Title
	}
	a.titles = func(id string) string {
		if t, ok := rootTitles[id]; ok && t != "" {
			return t
		}
		return cat.GroupTitle(id)
	}
	a.cat = cat
	return &rootSession{e: e, p: p}, nil
}

// rootFail turns an error of the root engine into the words of the command.
func rootFail(err error) error {
	switch {
	case errors.Is(err, rootengine.ErrNotAdmin):
		return &exitCode{exitUsage, errors.New("you are not an administrator of this Mac, so the root engine does not act for you; nothing was done")}
	case errors.Is(err, plan.ErrRootTooLarge):
		return &exitCode{exitUsage, errors.New("select fewer system items: one clean can move at most 300 items or 64 GB as administrator; nothing was run")}
	case errors.Is(err, engine.ErrBusy), errors.Is(err, rootengine.ErrBusy):
		return &exitCode{exitFailed, errors.New("another root run is in progress; nothing was done")}
	}
	return err
}

func (a *app) newRootScanCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scan [module...]",
		Short: "List what is in the system's own places (needs root, changes nothing)",
		Long: "Scan the system's own places that Preen may look at (system caches, logs, crash reports and the like)\n" +
			"as the root engine does: only entries Preen has marked for the system, each place checked against the\n" +
			"allow-list and the protected list, and each item's owner against the owners its entry expects. An\n" +
			"item that does not belong to one of those owners is listed as blocked and is never offered. Nothing\n" +
			"is ticked: system items are chosen by name with sudo preen root clean. Nothing is changed.\n" +
			"Run it as sudo preen root scan. It acts for the user that ran sudo, who must be an administrator.",
		RunE: func(cmd *cobra.Command, args []string) error {
			rs, err := a.rootEngine(cmd, "preen root scan")
			if err != nil {
				return err
			}
			mods := defaultRootModules(rs.e.Modules())
			if len(mods) == 0 {
				fmt.Fprintln(a.stdout, noSystemEntries)
				return nil
			}
			if len(args) > 0 {
				mods = args
			}
			sess, err := rs.e.Scan(cmd.Context(), rs.p, mods, nil)
			if err != nil {
				if errors.Is(err, scanner.ErrUnknownModule) {
					return usageErr("%v", err)
				}
				return rootFail(fmt.Errorf("scan: %w", err))
			}
			fmt.Fprintln(a.stdout, "System places, scanned as administrator. Nothing is changed and nothing is ticked.")
			fmt.Fprintln(a.stdout)
			a.printGroups(sess.Groups(), sortedItems(sess.Items()))
			a.printNotes(sortedNotes(sess.Notes()))
			return nil
		},
	}
	return cmd
}

func (a *app) newRootCleanCmd() *cobra.Command {
	var (
		apply, all, none  bool
		items, groups     []string
		rules             []string
		exItems, exGroups []string
		exRules           []string
	)
	cmd := &cobra.Command{
		Use:   "clean [module...]",
		Short: "Move system items to your Trash (needs root; a dry run unless --apply)",
		Long: "Scan the system's own places, select, plan and run, as the root engine does. Without --apply every check\n" +
			"is made, a dry run of the plan is shown and nothing is moved. Everything that is moved goes to your\n" +
			"Trash, and Preen can put it back with sudo preen root restore; nothing is ever deleted. No item is\n" +
			"ticked for you: name what to clean with the selectors of preen clean:\n" +
			"  --all            every item listed\n" +
			"  --group <id>     every item of a group (ids as sudo preen root scan prints them)\n" +
			"  --rule <id>      every item of a rule\n" +
			"  --item <id|path> one item, by id or exact path\n" +
			"  --except-group, --except-rule, --except-item take items out again\n" +
			"An item whose owner its entry does not expect, one that a program is using, an ignored one and a\n" +
			"protected one are refused with their reason. One clean moves at most 300 items or 64 GB.\n" +
			"With --apply, the plan is shown with, for each item, whether Restore will be available, and you type yes\n" +
			"at a terminal; no flag stands for it. Run it as sudo preen root clean.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && none {
				return usageErr("--all and --none cannot be used together")
			}
			line := "preen root clean"
			if apply {
				line += " --apply"
			}
			rs, err := a.rootEngine(cmd, line)
			if err != nil {
				return err
			}
			mods := defaultRootModules(rs.e.Modules())
			if len(mods) == 0 {
				fmt.Fprintln(a.stdout, noSystemEntries)
				return nil
			}
			if len(args) > 0 {
				mods = args
			}
			sess, err := rs.e.Scan(cmd.Context(), rs.p, mods, nil)
			if err != nil {
				if errors.Is(err, scanner.ErrUnknownModule) {
					return usageErr("%v", err)
				}
				return rootFail(fmt.Errorf("scan: %w", err))
			}
			res := plan.SelectResult(sess, plan.Selection{
				None: none, All: all, Groups: groups, Rules: rules, Named: items,
				ExceptGroups: exGroups, ExceptRules: exRules, ExceptNamed: exItems,
			})
			if len(res.Unmatched) > 0 || len(res.Refused) > 0 {
				for _, u := range res.Unmatched {
					fmt.Fprintf(a.stderr, "preen: %s\n", unmatchedText(u))
				}
				for _, r := range res.Refused {
					fmt.Fprintf(a.stderr, "preen: %s\n", refusedText(r))
				}
				fmt.Fprintln(a.stderr, "preen: nothing was run")
				return &exitCode{exitUsage, nil}
			}
			if len(res.IDs) == 0 {
				fmt.Fprintln(a.stdout, "Nothing is selected. Name system items with --all, --group, --rule or --item (sudo preen root scan lists them).")
				return nil
			}
			confirmed := a.confirm(sess.Item, res.IDs, apply, nil)
			rp, err := rs.e.Plan(cmd.Context(), rs.p, plan.Request{Session: sess.ID(), Items: res.IDs, Confirmed: confirmed})
			if err != nil {
				return rootFail(fmt.Errorf("plan: %w", err))
			}
			a.printRootPlan(rp, apply)
			if rp.Items == 0 {
				return nil
			}
			if !apply {
				fmt.Fprintln(a.stdout)
				fmt.Fprintln(a.stdout, "The checks of a real run were made, and nothing was moved.")
				return nil
			}
			if !a.isTerminal(a.stdin) || !a.isTerminalOut(a.stdout) {
				fmt.Fprintln(a.stderr, "preen: a clean as administrator is confirmed by typing yes at a terminal, and no flag stands for it; nothing was run")
				return &exitCode{exitUsage, nil}
			}
			if !a.askYes(fmt.Sprintf("Type yes to move these %s, %s, to your Trash, anything else to stop: ", plural(rp.Items, "item"), formatSize(rp.Bytes))) {
				fmt.Fprintln(a.stdout, "Nothing was moved.")
				return &exitCode{exitDeclined, nil}
			}
			var lines []executor.Result
			out, err := rs.e.Execute(cmd.Context(), rs.p, rp.Plan.ID, false,
				&engine.RootConfirm{Digest: rp.Digest}, func(r executor.Result) { lines = append(lines, r) })
			if err != nil && len(lines) == 0 {
				return rootFail(fmt.Errorf("run: %w", err))
			}
			a.printRootRun(lines, out, err)
			a.printRootEnd(rs.e.Records().LogPath())
			if out.Summary.Failed > 0 || out.Summary.Skipped > 0 {
				return &exitCode{exitFailed, nil}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&apply, "apply", false, "move the selected items to your Trash (without it, a dry run)")
	f.BoolVar(&all, "all", false, "select every item listed")
	f.BoolVar(&none, "none", false, "start from nothing (the default: no system item is ticked)")
	f.StringArrayVar(&groups, "group", nil, "select every item of a group")
	f.StringArrayVar(&rules, "rule", nil, "select every item of a rule")
	f.StringArrayVar(&items, "item", nil, "select one item, by id or exact path")
	f.StringArrayVar(&exGroups, "except-group", nil, "take a group out of the selection")
	f.StringArrayVar(&exRules, "except-rule", nil, "take a rule out of the selection")
	f.StringArrayVar(&exItems, "except-item", nil, "take an item out of the selection")
	return cmd
}

// defaultRootModules leaves out what is scanned only when it is named: the
// plug-ins are in no default scan and no clean of everything.
func defaultRootModules(all []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(m string) bool { return m == scanner.ExtensionsModule })
}

// askYes asks a question at the terminal and reports whether the whole word yes
// was typed.
func (a *app) askYes(question string) bool {
	fmt.Fprint(a.stdout, question)
	line, _ := a.answer()
	fmt.Fprintln(a.stdout)
	return strings.EqualFold(strings.TrimSpace(line), "yes")
}

// printRootPlan shows the plan and, for each item, whether Restore will be
// available, as the confirmation does.
func (a *app) printRootPlan(rp *engine.RootPlan, apply bool) {
	w := a.stdout
	if apply {
		fmt.Fprintln(w, "Applying: the selected system items are moved to your Trash.")
	} else {
		fmt.Fprintln(w, "Dry run: nothing is moved. Add --apply to clean.")
	}
	fmt.Fprintln(w)
	if rp.Items == 0 {
		fmt.Fprintln(w, "Nothing of the selection can be moved.")
	} else {
		fmt.Fprintf(w, "As administrator: %s, %s. They go to your Trash. Preen can restore them; the Finder's Put Back cannot.\n", plural(rp.Items, "item"), formatSize(rp.Bytes))
		for _, ac := range rp.Plan.Accepted {
			fmt.Fprintf(w, "  %10s  %s\n", formatSize(ac.Item.SizeOnDisk), visible(ac.Item.Path))
			fmt.Fprintf(w, "              %s\n", restoreWords(ac.Restore))
			for _, n := range ac.Notes {
				printLine(w, "              %s", n)
			}
		}
	}
	if len(rp.Plan.Rejected) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Not included:")
		for _, r := range rp.Plan.Rejected {
			path := r.Path
			if path == "" {
				path = r.ItemID
			}
			line := fmt.Sprintf("  %s  (%s", visible(path), r.Reason)
			if r.Detail != "" {
				line += ": " + visible(r.Detail)
			}
			fmt.Fprintln(w, line+")")
		}
	}
}

// restoreWords says whether Restore will be available for an item, and what it
// does not put back.
func restoreWords(f *plan.RestoreFacts) string {
	switch {
	case f == nil:
		return "Restore: not known"
	case !f.Available:
		return "Restore available: no (" + visible(f.Why) + ")"
	}
	entries := "entries"
	if f.Entries == 1 {
		entries = "entry"
	}
	s := fmt.Sprintf("Restore available: yes (%d %s, %s of files)", f.Entries, entries, formatSize(f.Bytes))
	if f.Attributes {
		s += "; extended attributes are not put back"
	} else {
		s += "; extended attributes are not put back (it has none that were found)"
	}
	return s
}

// printRootRun prints what a run did, item by item.
func (a *app) printRootRun(lines []executor.Result, out engine.RootRun, runErr error) {
	w := a.stdout
	for _, r := range lines {
		switch r.State {
		case executor.Trashed:
			fmt.Fprintf(w, "moved   %s to %s\n", visible(r.Path), visible(r.TrashedTo))
			if r.Detail != "" {
				fmt.Fprintf(w, "        %s\n", visible(r.Detail))
			}
		case executor.Skipped:
			fmt.Fprintf(w, "skipped %s (%s) %s\n", visible(r.Path), r.Reason, visible(r.Detail))
		default:
			fmt.Fprintf(w, "failed  %s (%s) %s\n", visible(r.Path), r.Reason, visible(r.Detail))
			if r.TrashedTo != "" {
				fmt.Fprintf(w, "        the item is in your Trash: %s\n", visible(r.TrashedTo))
			}
		}
	}
	s := out.Summary
	fmt.Fprintf(w, "\n%s, %s moved to your Trash; %d skipped, %d failed", plural(s.Trashed, "item"), formatSize(s.TrashedBytes), s.Skipped, s.Failed)
	if out.Changed > 0 {
		fmt.Fprintf(w, " (%d of them changed since the dry run)", out.Changed)
	}
	fmt.Fprintln(w, ".")
	if s.Trashed > 0 {
		fmt.Fprintln(w, "sudo preen root moves lists what can be put back.")
	}
	if runErr != nil {
		printLine(w, "The run ended with an error: %v", runErr)
	}
}

func (a *app) newRootMovesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "moves",
		Short: "List what the root engine moved for you, and what can be done with it (needs root)",
		Long: "List, from the administrator's log, what the root engine moved into your Trash, oldest first, with its\n" +
			"id. A move that finished and can be restored shows the command that puts it back. A move that stopped\n" +
			"between its rename into your Trash and the end of its hand-over shows the command that finishes it.\n" +
			"Run it as sudo preen root moves.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rs, err := a.rootEngine(cmd, "preen root moves")
			if err != nil {
				return err
			}
			moves, err := rs.e.Moves(rs.p)
			if err != nil {
				return rootFail(err)
			}
			if len(moves) == 0 {
				fmt.Fprintln(a.stdout, "The root engine has moved nothing for you.")
				return nil
			}
			for _, m := range moves {
				fmt.Fprintf(a.stdout, "%s  %s  %s  %s\n", m.ID, formatDate(m.Time), m.Status, visible(m.Path))
				if m.TrashedTo != "" {
					fmt.Fprintf(a.stdout, "    in your Trash: %s\n", visible(m.TrashedTo))
				}
				switch {
				case m.CanRestore:
					fmt.Fprintf(a.stdout, "    put it back: sudo preen root restore %s --apply\n", m.ID)
				case m.CanFinish:
					fmt.Fprintf(a.stdout, "    it stopped before it was handed over to you; finish it: sudo preen root finish %s --apply\n", m.ID)
				case m.Reason != "":
					fmt.Fprintf(a.stdout, "    %s: %s\n", m.Reason, visible(m.Detail))
				}
			}
			return nil
		},
	}
}

func (a *app) newRootRestoreCmd() *cobra.Command {
	return a.newRootMoveCmd("restore", "Put one move back where it came from (needs root; --apply to do it)",
		"Make the item of the move with this id again in its old place, from the record that was made before it moved,\n"+
			"with the contents of every file checked byte for byte against what they were. What is in your Trash stays\n"+
			"there and is yours to remove. Extended attributes, access lists, file flags and creation times are not put\n"+
			"back. The id is the one sudo preen root moves prints; a path is never taken. Without --apply it makes every\n"+
			"check and changes nothing. Run it as sudo preen root restore ID --apply.",
		"Put %s back in its old place? Type yes, anything else to stop: ",
		func(rs *rootSession, cmd *cobra.Command, id string, dry bool) (rootengine.Result, error) {
			return rs.e.Restore(cmd.Context(), rs.p, id, engine.RestoreOptions{DryRun: dry, Confirmed: id})
		})
}

func (a *app) newRootFinishCmd() *cobra.Command {
	return a.newRootMoveCmd("finish", "Finish handing over a move that stopped (needs root; --apply to do it)",
		"A move can stop after the item was renamed into your Trash and before it was handed over to you. Finish gives\n"+
			"it to you from the record made before the move, entry by entry, and only the very objects that were moved.\n"+
			"It then counts as a finished move and can be restored. Nothing is deleted or renamed. The id is the one\n"+
			"sudo preen root moves prints. Without --apply it makes every check and changes nothing.",
		"Finish handing over %s to you? Type yes, anything else to stop: ",
		func(rs *rootSession, cmd *cobra.Command, id string, dry bool) (rootengine.Result, error) {
			return rs.e.Finish(cmd.Context(), rs.p, id, engine.RestoreOptions{DryRun: dry, Confirmed: id})
		})
}

// newRootMoveCmd is the command of restore and finish: one move by its id, a dry
// run unless --apply, and for a real one the yes typed at a terminal.
func (a *app) newRootMoveCmd(name, short, long, question string,
	act func(rs *rootSession, cmd *cobra.Command, id string, dry bool) (rootengine.Result, error)) *cobra.Command {
	var apply bool
	cmd := &cobra.Command{
		Use:   name + " ID",
		Short: short,
		Long:  long,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			line := "preen root " + name + " " + shellWord(id)
			if apply {
				line += " --apply"
			}
			rs, err := a.rootEngine(cmd, line)
			if err != nil {
				return err
			}
			if apply {
				if !a.isTerminal(a.stdin) || !a.isTerminalOut(a.stdout) {
					fmt.Fprintf(a.stderr, "preen: %s is confirmed by typing yes at a terminal, and no flag stands for it; nothing was run\n", name)
					return &exitCode{exitUsage, nil}
				}
				if !a.askYes(fmt.Sprintf(question, visible(id))) {
					fmt.Fprintln(a.stdout, "Nothing was changed.")
					return &exitCode{exitDeclined, nil}
				}
			}
			res, err := act(rs, cmd, id, !apply)
			if err != nil {
				var me *rootengine.MoveError
				switch {
				case errors.As(err, &me):
					printLine(a.stdout, "%s was %s (%s): %s", name, me.State, me.Reason, me.Detail)
					fmt.Fprintln(a.stdout, "Nothing was changed by the refusal.")
					return &exitCode{exitFailed, nil}
				case errors.Is(err, rootengine.ErrLog) && res.State != "":
				default:
					return rootFail(err)
				}
			}
			switch res.State {
			case rootengine.StateWould:
				fmt.Fprintln(a.stdout, "Dry run: every check passed. Nothing was changed. It would:")
				for _, s := range res.Steps {
					printLine(a.stdout, "  - %s", s)
				}
				fmt.Fprintf(a.stdout, "Add --apply to do it.\n")
			case rootengine.StateDone:
				fmt.Fprintf(a.stdout, "%s: done. %s\n", name, visible(res.Detail))
				a.printRootEnd(rs.e.Records().LogPath())
			default:
				fmt.Fprintf(a.stdout, "%s %s (%s): %s\n", name, res.State, res.Reason, visible(res.Detail))
				a.printRootEnd(rs.e.Records().LogPath())
				return &exitCode{exitFailed, nil}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "do it (without it, a dry run)")
	return cmd
}
