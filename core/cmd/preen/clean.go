package main

import (
	"bufio"
	"fmt"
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
}

func newCleanCmd(a *app) *cobra.Command {
	var (
		apply, asJSON bool
		items         []string
	)
	cmd := &cobra.Command{
		Use:   "clean [module...]",
		Short: "Clean what a scan finds (a dry run unless --apply)",
		Long: "Scan the named modules (default: all), select, plan and run.\n\n" +
			"Without --apply every check is made and nothing is removed.\n" +
			"All safe items are taken. A review or never-auto item is taken only\n" +
			"when named by --item, with its exact path. A never-auto item is also\n" +
			"confirmed one at a time, which needs --apply and a terminal.",
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			sess, err := a.scanModules(cmd.Context(), e, args)
			if err != nil {
				return err
			}
			ids, unmatched := plan.Select(sess, plan.Selection{AllSafe: true, Named: items})
			if len(unmatched) > 0 {
				for _, u := range unmatched {
					fmt.Fprintf(a.stderr, "preen: --item %q names no scanned item (use an item path exactly as scan prints it)\n", u)
				}
				fmt.Fprintln(a.stderr, "preen: nothing was run")
				return &exitCode{exitUsage, nil}
			}

			out := jsonClean{Session: sess.ID(), DryRun: !apply,
				Results: []jsonResult{}, Rejections: []jsonRejection{}}
			var sum executor.Summary
			sum.DryRun = !apply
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
						string(r.State), r.Reason, r.Bytes, r.DryRun, r.TrashedTo})
				})
			} else if !asJSON {
				a.cleanHeader(apply)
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
	cmd.Flags().StringArrayVar(&items, "item", nil, "also take this item, by id or exact path (repeatable)")
	return cmd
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
		if in == nil {
			in = bufio.NewReader(a.stdin)
		}
		fmt.Fprintf(a.stderr, "Move %q (%s) to the Trash? [y/N] ", it.Path, formatSize(it.SizeOnDisk))
		line, _ := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			out[id] = true
		}
	}
	return out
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
	}
	if len(o.Rejections) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Rejected")
		for _, r := range o.Rejections {
			path := r.Path
			if path == "" {
				path = r.Item
			}
			line := fmt.Sprintf("  %-18s %s", r.Reason, path)
			if r.Detail != "" {
				line += "  (" + r.Detail + ")"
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
	if !apply {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Dry run: nothing was removed.")
	}
}
