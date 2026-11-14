package main

import (
	"bufio"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

func init() { commands = append(commands, newCleanCmd) }

type jsonResult struct {
	Item      string `json:"item"`
	Path      string `json:"path"`
	Rule      string `json:"rule"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Bytes     int64  `json:"bytes"`
	DryRun    bool   `json:"dry_run"`
	TrashedTo string `json:"trashed_to,omitempty"`
	// Detail says more about a command item's outcome, when the executor set
	// it, such as "exit status 1; the item is still there".
	Detail string `json:"detail,omitempty"`
	// Command is the argument list that ran, or in a dry run would run, for a
	// command item.
	Command []string `json:"command,omitempty"`
	// tool is the name of the program of Command, for the text report only.
	tool string
}

type jsonRejection struct {
	Item   string `json:"item"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

type jsonSummary struct {
	Deleted      int   `json:"deleted"`
	Trashed      int   `json:"trashed"`
	Skipped      int   `json:"skipped"`
	Failed       int   `json:"failed"`
	FreedBytes   int64 `json:"freed_bytes"`
	TrashedBytes int64 `json:"trashed_bytes"`
}

type jsonClean struct {
	Plan       string          `json:"plan"`
	Session    string          `json:"session"`
	DryRun     bool            `json:"dry_run"`
	Results    []jsonResult    `json:"results"`
	Rejections []jsonRejection `json:"rejections"`
	Summary    jsonSummary     `json:"summary"`
	// The free space of the volume that holds the home folder, in bytes,
	// measured around an --apply run. Both are left out in a dry run.
	FreeBefore *int64 `json:"free_space_before,omitempty"`
	FreeAfter  *int64 `json:"free_space_after,omitempty"`
	// LeftOut counts the safe items that were not selected because they are
	// partial or blocked, and NoAccess names the groups that could not be read.
	LeftOut      int      `json:"left_out"`
	LeftOutBytes int64    `json:"left_out_bytes"`
	NoAccess     []string `json:"no_access"`
}

// leftOut counts the safe items outside ids that are partial or blocked.
func leftOut(sess *scanner.Session, ids []string) (n int, bytes int64) {
	picked := map[string]bool{}
	for _, id := range ids {
		picked[id] = true
	}
	for _, it := range sess.Items() {
		if it.Risk != catalogue.RiskSafe || picked[it.ID] {
			continue
		}
		if it.Partial || it.Blocked != "" {
			n++
			bytes += it.SizeOnDisk
		}
	}
	return n, bytes
}

func newCleanCmd(a *app) *cobra.Command {
	var (
		apply, asJSON, all, none bool
		items, groups, rules     []string
		exItems, exGroups        []string
		exRules                  []string
		modules                  []string
	)
	cmd := &cobra.Command{
		Use:   "clean [module...]",
		Short: "Clean what a scan finds (a dry run unless --apply)",
		Long: "Scan the named modules, select, plan and run.\n\n" + moduleHelp +
			"Without --apply every check is made and nothing is removed.\n\n" +
			"The selection starts from the items a scan marks [x], the safe ones that are fully\n" +
			"readable and not in use. Then these add to it, and the --except flags take from it:\n" +
			"  --all            every item listed\n" +
			"  --none           start from nothing instead\n" +
			"  --group <id>     every item of a group (ids as scan prints them)\n" +
			"  --rule <id>      every item of a rule\n" +
			"  --item <id|path> one item, by id or exact path\n" +
			"  --except-group, --except-rule, --except-item take items out again\n" +
			"All but --all and --none can be repeated. A partial item, one whose app is running,\n" +
			"an ignored or a protected one is refused with its reason, however it was selected.\n" +
			"A never-auto item is also confirmed one at a time, which needs --apply and a\n" +
			"terminal; no flag confirms it. The Trash group is emptied only when selected.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if all && none {
				return usageErr("--all and --none cannot be used together")
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			sess, err := a.scanModules(cmd.Context(), e, append(modules, args...))
			if err != nil {
				return err
			}
			ids, unmatched := plan.Select(sess, plan.Selection{
				None: none, All: all, Groups: groups, Rules: rules, Named: items,
				ExceptGroups: exGroups, ExceptRules: exRules, ExceptNamed: exItems,
			})
			if len(unmatched) > 0 {
				for _, u := range unmatched {
					fmt.Fprintf(a.stderr, "preen: %s\n", unmatchedText(u))
				}
				fmt.Fprintln(a.stderr, "preen: nothing was run")
				return &exitCode{exitUsage, nil}
			}

			out := jsonClean{Session: sess.ID(), DryRun: !apply,
				Results: []jsonResult{}, Rejections: []jsonRejection{}, NoAccess: []string{}}
			out.LeftOut, out.LeftOutBytes = leftOut(sess, ids)
			for _, g := range sess.Groups() {
				if g.State == scanner.GroupNoAccess {
					out.NoAccess = append(out.NoAccess, g.ID)
				}
			}
			var sum executor.Summary
			sum.DryRun = !apply
			if apply {
				if f, err := a.free(); err == nil {
					out.FreeBefore = &f.Raw
				}
			}
			var execErr error
			if len(ids) > 0 {
				confirmed := a.confirm(sess.Item, ids, apply)
				p, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids, Confirmed: confirmed})
				if err != nil {
					return fmt.Errorf("plan: %w", err)
				}
				out.Plan = p.ID
				for _, r := range p.Rejected {
					out.Rejections = append(out.Rejections, jsonRejection{r.ItemID, r.Path, string(r.Reason), r.Detail})
				}
				if !asJSON {
					a.cleanHeader(apply)
				}
				sum, execErr = e.Execute(cmd.Context(), p.ID, !apply, func(r executor.Result) {
					out.Results = append(out.Results, jsonResult{r.ItemID, r.Path, r.RuleID,
						string(r.State), r.Reason, r.Bytes, r.DryRun, r.TrashedTo, r.Detail,
						r.Args, filepath.Base(r.Binary)})
				})
			} else if !asJSON {
				a.cleanHeader(apply)
			}
			if apply {
				if f, err := a.free(); err == nil {
					out.FreeAfter = &f.Raw
				}
			}
			out.Summary = jsonSummary{sum.Deleted, sum.Trashed, sum.Skipped, sum.Failed,
				sum.FreedBytes, sum.TrashedBytes}

			if asJSON {
				if err := writeJSON(a.stdout, out); err != nil {
					return err
				}
			} else {
				a.printClean(out, apply, len(ids) == 0)
			}
			if execErr != nil {
				return fmt.Errorf("run: %w", execErr)
			}
			if apply && sum.Failed > 0 {
				return &exitCode{exitFailed, nil}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "remove for real (default is a dry run)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	f := cmd.Flags()
	f.StringArrayVar(&modules, "module", nil, moduleFlagHelp)
	f.BoolVar(&all, "all", false, "take every item listed")
	f.BoolVar(&none, "none", false, "start from nothing instead of the safe items")
	f.StringArrayVar(&groups, "group", nil, "also take every item of this group (repeatable)")
	f.StringArrayVar(&rules, "rule", nil, "also take every item of this rule (repeatable)")
	f.StringArrayVar(&items, "item", nil, "also take this item, by id or exact path (repeatable)")
	f.StringArrayVar(&exGroups, "except-group", nil, "leave out every item of this group (repeatable)")
	f.StringArrayVar(&exRules, "except-rule", nil, "leave out every item of this rule (repeatable)")
	f.StringArrayVar(&exItems, "except-item", nil, "leave out this item, by id or exact path (repeatable)")
	return cmd
}

// unmatchedText words a selector that names nothing.
func unmatchedText(u plan.Unmatched) string {
	flag := "--" + u.Kind
	if u.Except {
		flag = "--except-" + u.Kind
	}
	switch u.Kind {
	case "item":
		return fmt.Sprintf("%s %q names no scanned item (use an item path exactly as scan prints it)", flag, u.Name)
	default:
		return fmt.Sprintf("%s %q names no %s of the scanned modules (scan prints the ids)", flag, u.Name, u.Kind)
	}
}

// confirm asks, one item at a time, about the never-auto items among ids.
// It asks only when the run is real and stdin is a terminal. The prompt goes
// to stderr so that --json output stays clean.
func (a *app) confirm(lookup func(string) (scanner.Item, bool), ids []string, apply bool) map[string]bool {
	if !apply || !a.isTerminal(a.stdin) {
		return nil
	}
	var in *bufio.Reader
	out := map[string]bool{}
	for _, id := range ids {
		it, ok := lookup(id)
		if !ok || it.Risk != catalogue.RiskNeverAuto {
			continue
		}
		// An item that the plan refuses whatever is answered is not asked about.
		if it.Blocked != "" || it.ToolRefuses {
			continue
		}
		if in == nil {
			in = bufio.NewReader(a.stdin)
		}
		fmt.Fprint(a.stderr, a.confirmPrompt(it))
		line, _ := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			out[id] = true
		}
	}
	return out
}

// confirmPrompt is the question for one never-auto item. Each virtual machine,
// each model and each backup is asked about on its own, in words that say what
// will happen to it: it goes to the Trash, or its owner's command runs.
func (a *app) confirmPrompt(it scanner.Item) string {
	if it.Remove == catalogue.RemoveCommand && len(it.Command) > 0 {
		name := it.Path
		if it.Label != "" {
			name = it.Label
		}
		return fmt.Sprintf("Remove %q (%s) by running %q? [y/N] ", name, formatSize(it.SizeOnDisk),
			a.commandText(it.RuleID, it.Command))
	}
	return fmt.Sprintf("Move %q (%s) to the Trash? [y/N] ", it.Path, formatSize(it.SizeOnDisk))
}

func (a *app) cleanHeader(apply bool) {
	if apply {
		fmt.Fprintln(a.stdout, "Applying: selected items are removed.")
	} else {
		fmt.Fprintln(a.stdout, "Dry run: nothing is removed. Add --apply to clean.")
	}
	fmt.Fprintln(a.stdout)
}

func (a *app) printClean(o jsonClean, apply, empty bool) {
	w := a.stdout
	if empty {
		fmt.Fprintln(w, "Nothing selected.")
	}
	for _, r := range o.Results {
		state := r.State
		if r.DryRun {
			switch r.State {
			case "deleted":
				state = "would delete"
			case "trashed":
				state = "would trash"
			}
		}
		reason := r.Reason
		if reason == "" {
			reason = "-"
		}
		fmt.Fprintf(w, "  %-13s %-17s %10s  %s\n", state, reason, formatSize(r.Bytes), r.Path)
		if len(r.Command) > 0 {
			verb := "ran"
			if r.DryRun {
				verb = "would run"
			}
			fmt.Fprintf(w, "      %s: %s\n", verb, joinCommand(r.tool, r.Command))
		}
		if r.Detail != "" {
			fmt.Fprintf(w, "      %s: %s\n", reason, r.Detail)
		}
	}
	if len(o.Rejections) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Rejected")
		for _, r := range o.Rejections {
			path := r.Path
			if path == "" {
				path = r.Item
			}
			detail := r.Detail
			if r.Reason == string(plan.ReasonOwnerRunning) && strings.HasPrefix(detail, "quit ") {
				detail, _, _ = strings.Cut(detail, " (")
			}
			line := fmt.Sprintf("  %-18s %s", r.Reason, path)
			if detail != "" {
				line += "  (" + detail + ")"
			}
			fmt.Fprintln(w, line)
		}
	}
	s := o.Summary
	fmt.Fprintln(w)
	del, tr := "Deleted", "Moved to the Trash"
	if !apply {
		del, tr = "Would delete", "Would move to the Trash"
	}
	fmt.Fprintf(w, "%s: %s, %s freed\n", del, plural(s.Deleted, "item"), formatSize(s.FreedBytes))
	fmt.Fprintf(w, "%s: %s, %s freed when the Trash is emptied\n", tr, plural(s.Trashed, "item"), formatSize(s.TrashedBytes))
	fmt.Fprintf(w, "Skipped: %d\n", s.Skipped)
	fmt.Fprintf(w, "Failed: %d\n", s.Failed)
	fmt.Fprintln(w, "Rejected: "+fmt.Sprint(len(o.Rejections)))
	if o.FreeBefore != nil && o.FreeAfter != nil {
		fmt.Fprintf(w, "Free space: %s before, %s after\n", formatSize(*o.FreeBefore), formatSize(*o.FreeAfter))
	}
	if o.LeftOut > 0 {
		fmt.Fprintf(w, "\nNot selected: %s, %s, partial or with a running app. preen scan shows why.\n",
			plural(o.LeftOut, "item"), formatSize(o.LeftOutBytes))
	}
	if len(o.NoAccess) > 0 {
		titles := make([]string, len(o.NoAccess))
		for i, id := range o.NoAccess {
			titles[i] = a.groupTitle(id)
		}
		a.printAccessHelp(titles)
	}
	if !apply {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Dry run: nothing was removed.")
	}
}
