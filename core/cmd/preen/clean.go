package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/text/unicode/norm"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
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
	// Action is "delete-permanently" for an item that is deleted for good, and
	// left out for every other item.
	Action string `json:"action,omitempty"`
}

type jsonRejection struct {
	Item   string `json:"item"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	// rule is the rule of the rejected item, for the text report only.
	rule string
}

// jsonLeftPart is a part of an app that stays behind although it was asked for.
type jsonLeftPart struct {
	Item   string `json:"item"`
	Path   string `json:"path"`
	Part   string `json:"part"`
	Reason string `json:"reason"`
}

// jsonAppLeft says, for an app whose bundle is in the plan, what happened or
// would happen to it and what stays behind. Outcome is would-move or
// would-delete or would-not-uninstall (dry run), moved, deleted or
// not-uninstalled.
type jsonAppLeft struct {
	App     string `json:"app"`
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
	InTrash int    `json:"in_trash"`
	// Deleted counts the parts deleted (or that would be) permanently.
	Deleted          int            `json:"deleted_permanently,omitempty"`
	Refused          []jsonLeftPart `json:"refused"`
	NotSelected      int            `json:"not_selected"`
	NotSelectedBytes int64          `json:"not_selected_bytes"`
}

// jsonStayInstalled is an app named with --app whose bundle the plan refused,
// so that only its data would go to the Trash.
type jsonStayInstalled struct {
	App    string `json:"app"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	// data says whether the plan accepted a part of the app besides its bundle,
	// that is, whether its data would go on its own. It is not part of the JSON.
	data bool
}

type jsonSummary struct {
	Deleted      int   `json:"deleted"`
	Trashed      int   `json:"trashed"`
	Skipped      int   `json:"skipped"`
	Failed       int   `json:"failed"`
	FreedBytes   int64 `json:"freed_bytes"`
	TrashedBytes int64 `json:"trashed_bytes"`
	// DeletedPermanently and its bytes are a part of Deleted and FreedBytes,
	// left out unless the run deleted something permanently.
	DeletedPermanently      int   `json:"deleted_permanently,omitempty"`
	DeletedPermanentlyBytes int64 `json:"deleted_permanently_bytes,omitempty"`
	// Note is a line about the run as a whole that the person must read.
	Note string `json:"note,omitempty"`
}

// jsonJob is what became of one job of an app that an uninstall stops.
type jsonJob struct {
	Label  string `json:"label"`
	State  string `json:"state"`
	Ran    bool   `json:"ran,omitempty"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// jsonQuit is what became of the quit of one app (or, for a dry run, what would
// become of it). State is gone, quit, force-quit, skipped, refused or would-quit.
type jsonQuit struct {
	Name    string    `json:"name"`
	State   string    `json:"state"`
	Reason  string    `json:"reason,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	Asked   []string  `json:"asked"`
	Running []string  `json:"running"`
	Jobs    []jsonJob `json:"jobs"`
	Forced  bool      `json:"force_quit,omitempty"`
}

// jsonReset is one permission that an uninstall resets, with what became of it.
type jsonReset struct {
	Key    string `json:"key"`
	Plain  string `json:"plain"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	Pane   string `json:"pane,omitempty"`
}

type jsonLeft struct {
	Plain string `json:"plain"`
	Pane  string `json:"pane"`
}

// jsonSettings is what became of the permissions and settings of one app.
type jsonSettings struct {
	Name     string      `json:"name"`
	Resets   []jsonReset `json:"resets"`
	Stops    []jsonJob   `json:"stops"`
	Left     []jsonLeft  `json:"left"`
	ResetAll bool        `json:"reset_all,omitempty"`
	Detail   string      `json:"detail,omitempty"`
}

type jsonClean struct {
	Plan    string `json:"plan"`
	Session string `json:"session"`
	DryRun  bool   `json:"dry_run"`
	// Removal is "delete-permanently" when the run was asked to delete
	// permanently, and left out otherwise.
	Removal    string          `json:"removal,omitempty"`
	Results    []jsonResult    `json:"results"`
	Rejections []jsonRejection `json:"rejections"`
	// Apps is left out unless an app's bundle is in the plan.
	Apps []jsonAppLeft `json:"apps,omitempty"`
	// Quits and Settings say what became of the quit and of the permissions and
	// settings of the apps of an uninstall. They are left out when empty.
	Quits    []jsonQuit     `json:"quits,omitempty"`
	Settings []jsonSettings `json:"settings,omitempty"`
	// StaysInstalled and Notes are left out when empty.
	StaysInstalled []jsonStayInstalled `json:"stays_installed,omitempty"`
	Notes          []string            `json:"notes,omitempty"`
	Summary        jsonSummary         `json:"summary"`
	// The free space of the volume that holds the home folder, in bytes,
	// measured around an --apply run. Both are left out in a dry run.
	FreeBefore *int64 `json:"free_space_before,omitempty"`
	FreeAfter  *int64 `json:"free_space_after,omitempty"`
	// Files is the Files part of the plan, left out when it holds none of that
	// module's items.
	Files *jsonFilesPlan `json:"files,omitempty"`
	// LeftOut counts the safe items that were not selected because they are
	// partial or blocked. NoAccess names the groups that could not be read at
	// all, and PartAccess the groups that list items but had an unreadable folder.
	LeftOut      int      `json:"left_out"`
	LeftOutBytes int64    `json:"left_out_bytes"`
	NoAccess     []string `json:"no_access"`
	PartAccess   []string `json:"part_access"`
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
		appNames, resetNames     []string
		sources                  []string
		dupGroup, keepCopy       string
		exItems, exGroups        []string
		exRules                  []string
		modules                  []string
		deletePermanently        bool
		quit, keepSettings, yes  bool
		ff                       filesFlags
		confirmCount             int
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
			"  --app <name|id|path>    an installed app: its bundle and its default parts (applications)\n" +
			"  --reset <name|id|path>  the same without the bundle: its default data parts\n" +
			"  --source <app>   the entries of ~/Downloads that an app downloaded (files), as scan prints them;\n" +
			"                   never-auto entries and ones another module offers are left for --item\n" +
			"  --except-group, --except-rule, --except-item take items out again\n" +
			"The applications module has no whole-module selector: --all and --group installed-apps\n" +
			"select nothing of it and stop the command; name apps with --app or --reset. A name that\n" +
			"fits several apps selects nothing and lists them; use the path of the bundle then.\n" +
			"--group leftovers takes the leftovers of apps that are gone.\n" +
			"All but --all and --none can be repeated. A partial item, one whose app is running,\n" +
			"an ignored or a protected one is refused with its reason, however it was selected.\n" +
			"A never-auto item is also confirmed one at a time, which needs --apply and a\n" +
			"terminal; no flag confirms it. The Trash group is part of a clean and is ticked; it is emptied for good, with its count\n" +
			"and size said first. Take it out with --except-group trash.\n\n" +
			"--dup-group <group> --keep <copy> (files) takes every copy of a group of equal files but the\n" +
			"one that stays. It looks for equal files first, which reads file contents; the folder is set\n" +
			"with --in. The group is the id preen scan files --duplicates printed, or the path of any copy of\n" +
			"it, because the ids change with every scan; --keep is the path of the copy that stays (or its\n" +
			"item id). The last copy of a group is never removed.\n\n" +
			"--delete-permanently deletes, instead of moving to the Trash, only what Preen may delete directly:\n" +
			"some caches that tools fetch again (Xcode module and documentation caches, Maven, pnpm,\n" +
			"CocoaPods, Playwright), old installers, and an app, its exact-matched data and its\n" +
			"leftovers. Everything else in the same run still goes to the Trash. Without --apply it\n" +
			"is a dry run that says what would be deleted permanently. With --apply you type the\n" +
			"number of items at a terminal; no flag stands for it. It cannot be undone and the Trash\n" +
			"keeps no copy. It is never done as root.\n\n" +
			"An app that runs is not uninstalled unless --quit says it may be asked to quit, the way Quit in\n" +
			"the Dock does (it may ask to save). Its jobs are stopped, and its permissions that macOS can\n" +
			"reset are reset; --keep-settings leaves the permissions alone. With --apply the quit asks a\n" +
			"yes at a terminal, which --yes says in advance. An app that stays running is then asked\n" +
			"about at the terminal: ask again, Force Quit (typed, never --yes) or skip; without a\n" +
			"terminal it is skipped. A dry run says what would be quit, stopped and reset.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("dup-group") && strings.TrimSpace(dupGroup) == "" {
				return usageErr("--dup-group needs a group id or the path of a copy")
			}
			if cmd.Flags().Changed("keep") && strings.TrimSpace(keepCopy) == "" {
				return usageErr("--keep needs the path of the copy that stays")
			}
			if dupGroup != "" && keepCopy == "" {
				return usageErr("--dup-group %q needs --keep: name the copy that stays (its path, as scan prints it)", dupGroup)
			}
			if keepCopy != "" && dupGroup == "" {
				return usageErr("--keep goes with --dup-group: it names the copy of that group that stays")
			}
			if dupGroup != "" {
				ff.withDups = true
			}
			if all && none {
				return usageErr("--all and --none cannot be used together")
			}
			if yes && !(apply && quit) {
				return usageErr("--yes goes with --apply and --quit; it says the yes to quit apps in advance, and without them nothing asks it")
			}
			removal := plan.Removal("")
			if deletePermanently {
				removal = plan.RemovalDeletePermanently
				switch {
				case a.isRoot():
					fmt.Fprintln(a.stderr, "preen: deleting permanently is never done as root; run preen as yourself; nothing was run")
					return &exitCode{exitUsage, nil}
				// The list and the question go to stderr, so stderr must be a
				// terminal too. A pseudo-terminal can always stand in for both, and
				// that cannot be prevented: this is a guard against a slip, such as
				// a pipe or a script that feeds the answer, not against a person who
				// wants to get around it.
				case apply && (!a.isTerminal(a.stdin) || a.isTerminalOut == nil || !a.isTerminalOut(a.stderr)):
					fmt.Fprintln(a.stderr, "preen: deleting permanently asks you to type the number of items at a terminal, and shows the list there; no flag stands for it; nothing was run")
					return &exitCode{exitUsage, nil}
				}
			}
			if a.isRoot() {
				fmt.Fprintln(a.stderr, "preen: preen clean is not run as root, because as root it would clean root's home and fill root's Trash; run it as yourself, and use sudo preen root for system files; nothing was run")
				return &exitCode{exitUsage, nil}
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			// A dry run changes nothing, so it opens nothing.
			// They are opened when this run is over: it may need them closed.
			if apply {
				defer func() {
					if names := e.OpenOwed(context.WithoutCancel(cmd.Context())); len(names) > 0 {
						fmt.Fprintf(a.stderr, "preen: Preen opened %s again.\n", visible(strings.Join(names, ", ")))
					}
				}()
			}
			if cmd.Flags().Changed("confirm-count") && deletePermanently {
				return usageErr("--confirm-count is for the files module; no flag stands for the count of a permanent delete, which is typed at a terminal")
			}
			if cmd.Flags().Changed("confirm-count") && !apply {
				return usageErr("--confirm-count goes with --apply; a dry run needs no count")
			}
			sess, err := a.scanModulesWith(cmd.Context(), e, append(modules, args...), &ff, cmd)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(items, func(n string) bool { return strings.HasPrefix(n, scanner.SizeIDPrefix) }) {
				// An item of Folder sizes is found by walking the folder again;
				// its id does not change from one walk to the next.
				res, folder, err := a.walkSizes(cmd.Context(), ff.in, nil)
				if err != nil {
					return err
				}
				if _, err := e.SizeItems(cmd.Context(), sess, folder, res.Nodes); err != nil {
					return err
				}
			}
			if dupGroup != "" {
				id, err := dupGroupID(sess, dupGroup)
				if err != nil {
					return err
				}
				dupGroup = id
			}
			res := plan.SelectResult(sess, plan.Selection{
				DupGroup: dupGroup, Keep: keepCopy,
				None: none, All: all, Groups: groups, Rules: rules, Named: items,
				ExceptGroups: exGroups, ExceptRules: exRules, ExceptNamed: exItems,
				Apps: appNames, Resets: resetNames, Sources: sources,
				// A dry run plans the quit of a running app, to say what it would
				// do; a real run does so only when --quit says it may.
				QuitRunning: quit || !apply,
			})
			ids := res.IDs
			if len(res.Unmatched) > 0 || len(res.Refused) > 0 || len(res.Ambiguous) > 0 ||
				len(res.NotOffered) > 0 || len(res.BlockedApps) > 0 || len(res.Conflicts) > 0 {
				for _, u := range res.Unmatched {
					if isAppFlagKind(u.Kind) && (len(res.Ambiguous)+len(res.NotOffered)+len(res.BlockedApps)+len(res.Conflicts)) > 0 &&
						appSelectorReported(res, u) {
						continue
					}
					printLine(a.stderr, "preen: %s", unmatchedText(u))
				}
				for _, r := range res.Refused {
					printLine(a.stderr, "preen: %s", refusedText(r))
				}
				for _, am := range res.Ambiguous {
					for _, line := range ambiguousText(am) {
						printLine(a.stderr, "preen: %s", line)
					}
				}
				for _, n := range res.NotOffered {
					fmt.Fprintf(a.stderr, "preen: --%s %q fits %s, which Preen does not offer (%s), so nothing is selected\n",
						n.Flag, n.Arg, visible(appLine(n.App)), visible(n.App.Why))
				}
				for _, b := range res.BlockedApps {
					printLine(a.stderr, "preen: %s", blockedAppText(b, blockedAppHasResetParts(sess, b)))
				}
				for _, c := range res.Conflicts {
					fmt.Fprintf(a.stderr, "preen: %s is named by both --app and --reset; name it once\n", visible(c))
				}
				fmt.Fprintln(a.stderr, "preen: nothing was run")
				return &exitCode{exitUsage, nil}
			}

			out := jsonClean{Session: sess.ID(), DryRun: !apply, Removal: string(removal),
				Results: []jsonResult{}, Rejections: []jsonRejection{}, NoAccess: []string{}, PartAccess: []string{}}
			out.LeftOut, out.LeftOutBytes = leftOut(sess, ids)
			if dupGroup != "" && len(ids) > 0 {
				out.Notes = append(out.Notes, dupStays(sess, dupGroup, keepCopy))
			}
			for _, n := range res.ProtectedApps {
				out.Notes = append(out.Notes, fmt.Sprintf("%s is a protected kind of app, so nothing of it is selected. Name its bundle and parts one by one with --item; each is confirmed on its own with --apply in a terminal.", visible(n)))
			}
			for _, l := range res.SourceLeftOut {
				if l.NeverAuto > 0 {
					text := fmt.Sprintf("--source %s left out %s that need their own yes; name them one by one with --item.", visible(l.Source), plural(l.NeverAuto, "item"))
					if l.NeverAuto == 1 {
						text = fmt.Sprintf("--source %s left out 1 item that needs its own yes; name it with --item.", visible(l.Source))
					}
					out.Notes = append(out.Notes, text)
				}
				if l.Elsewhere > 0 {
					out.Notes = append(out.Notes, fmt.Sprintf("--source %s left out %s that another module offers.", visible(l.Source), plural(l.Elsewhere, "item")))
				}
			}
			out.NoAccess, out.PartAccess = accessLists(sess.Groups())
			var sum executor.Summary
			sum.DryRun = !apply
			if apply {
				if f, err := a.free(); err == nil {
					out.FreeBefore = &f.Raw
				}
			}
			var execErr error
			if len(ids) > 0 {
				quitApps, settingsApps := uninstallApps(sess, res.Uninstalls, keepSettings)
				// The question about a folder shows what a plan measures of it now.
				var folders []string
				trialYes := map[string]bool{}
				for _, id := range ids {
					if it, ok := sess.Item(id); ok && it.Node {
						folders, trialYes[id] = append(folders, id), true
					}
				}
				measured := map[string]scanner.Item{}
				if apply && len(folders) > 0 {
					trial, err := e.Plan(plan.Request{Session: sess.ID(), Items: folders, Confirmed: trialYes})
					if err != nil {
						return err
					}
					for _, acc := range trial.Accepted {
						measured[acc.Item.ID] = acc.Item
					}
				}
				// What the questions below say is what the run is held to.
				shown := map[string]plan.Shown{}
				for id, it := range measured {
					shown[id] = plan.ShownOf(it)
				}
				confirmed := a.confirm(func(id string) (scanner.Item, bool) {
					it, ok := sess.Item(id)
					if ok && it.Node {
						// One the trial refused is refused again, and not asked about.
						it, ok = measured[id]
					}
					return it, ok
				}, ids, apply, quitApps)
				if a.stopped {
					a.declined(asJSON, "Stopped at a question. Nothing was removed.")
					return &exitCode{exitDeclined, nil}
				}
				req := plan.Request{Session: sess.ID(), Items: ids, Shown: shown, Confirmed: confirmed, Removal: removal,
					QuitApps: quitApps, SettingsApps: settingsApps}
				p, err := e.Plan(req)
				if err != nil {
					if errors.Is(err, plan.ErrFilesTooMany) {
						return usageErr("%v; name fewer items; nothing was run", err)
					}
					return fmt.Errorf("plan: %w", err)
				}
				// A large plan of Files items needs the person's count: typed at a
				// terminal, or given with --confirm-count. The plan is made again with
				// it, after the number was checked against the plan's own.
				if p.Files != nil && p.Files.CountRequired {
					if !apply {
						out.Notes = append(out.Notes, fmt.Sprintf("A real run of this plan needs the number of items typed (%d), or --confirm-count %d.", p.Files.CountNeeded, p.Files.CountNeeded))
					} else {
						n := p.Files.CountNeeded
						terminal := a.isTerminal(a.stdin)
						switch {
						case terminal && cmd.Flags().Changed("confirm-count"):
							// At a terminal the count is typed: a flag must not stand in for the
							// person reading the list.
							fmt.Fprintln(a.stderr, "preen: at a terminal the number of items is typed, so --confirm-count is refused there; leave it out; nothing was run")
							return &exitCode{exitUsage, nil}
						case terminal:
							if !a.askFilesCount(p, n) {
								if asJSON {
									fmt.Fprintln(a.stderr, "Nothing was moved.")
								} else {
									fmt.Fprintln(a.stdout, "Nothing was moved.")
								}
								return &exitCode{exitDeclined, nil}
							}
						case cmd.Flags().Changed("confirm-count"):
							if confirmCount != n {
								fmt.Fprintf(a.stderr, "preen: --confirm-count %d is not the number of items the plan removes (%d); nothing was run\n", confirmCount, n)
								return &exitCode{exitUsage, nil}
							}
						default:
							fmt.Fprintf(a.stderr, "preen: this plan removes %d items; type that number at a terminal, or give --confirm-count %d with --apply; nothing was run\n", n, n)
							return &exitCode{exitUsage, nil}
						}
						first := p
						req.ConfirmedCount = &n
						if p, err = e.Plan(req); err != nil {
							return fmt.Errorf("plan: %w", err)
						}
						// The second plan must accept exactly what the first accepted, and
						// what the person was shown: a count that is equal is not enough.
						if added, dropped := acceptedDiff(first, p); len(added)+len(dropped) > 0 || p.Files == nil || !p.Files.CountRequired || p.Files.CountNeeded != n {
							fmt.Fprintf(a.stderr, "preen: the plan changed while it was confirmed; nothing was run%s\n", diffWords(added, dropped))
							return &exitCode{exitUsage, nil}
						}
					}
				}
				out.Files = filesPlanOf(p)
				out.Plan = p.ID
				for _, r := range p.Rejected {
					rule := ""
					if it, ok := sess.Item(r.ItemID); ok {
						rule = it.RuleID
					}
					out.Rejections = append(out.Rejections, jsonRejection{r.ItemID, r.Path, string(r.Reason), r.Detail, rule})
				}
				// --app means uninstall: a bundle the plan refused must not turn the
				// run into a reset without a word.
				rejectedBy := map[string]plan.Rejected{}
				for _, r := range p.Rejected {
					rejectedBy[r.ItemID] = r
				}
				for _, id := range res.Uninstalls {
					r, ok := rejectedBy[id]
					if !ok {
						continue
					}
					it, _ := sess.Item(id)
					out.StaysInstalled = append(out.StaysInstalled, jsonStayInstalled{App: it.App, Name: it.AppName,
						Reason: string(r.Reason), Detail: r.Detail, data: planHasAppData(p, it.AppKey)})
				}
				if apply && len(out.StaysInstalled) > 0 {
					for _, si := range out.StaysInstalled {
						fmt.Fprintf(a.stderr, "preen: %s\n", stayInstalledText(si, false))
					}
					hint := ""
					for _, si := range out.StaysInstalled {
						if si.data {
							hint = "; use --reset to remove only the data of an app"
						}
					}
					fmt.Fprintln(a.stderr, "preen: nothing was run"+hint)
					return &exitCode{exitUsage, nil}
				}
				lbs := staysBehind(sess, ids, p)
				emptied := trashNote(p, apply)
				if asJSON {
					if emptied != "" {
						out.Notes = append(out.Notes, emptied)
					}
				} else {
					a.cleanHeader(apply)
					if emptied != "" {
						fmt.Fprintln(a.stdout, emptied)
						fmt.Fprintln(a.stdout)
					}
				}
				// The yes to quit apps comes first: nothing is asked of an app
				// without it.
				if apply {
					if code := a.confirmQuit(p, yes, asJSON); code != nil {
						return code
					}
				}
				opts := engine.ExecuteOptions{Removal: removal, QuitApps: p.QuitApps, SettingsApps: p.SettingsApps}
				opts.OnOwner = func(o executor.OwnerReport) {
					if strings.Contains(o.Detail, executor.NotNoted) {
						fmt.Fprintf(a.stderr, "preen: %s: %s.\n", visible(o.Name), executor.NotNoted)
					}
				}
				opts.OnQuit = func(q executor.QuitReport) { out.Quits = append(out.Quits, quitOf(q)) }
				opts.OnSettings = func(s executor.SettingsReport) { out.Settings = append(out.Settings, settingsOf(s)) }
				if apply {
					opts.Decide = a.decideQuit
				}
				// The typed count of a permanent delete, before anything runs. It is the
				// engine's own count; a plain Enter, another number or a closed input
				// stops everything and leaves the plan unused.
				if removal.Permanent() {
					n := p.Totals()[plan.ActionDeletePermanently].Items
					opts.ConfirmedPermanent = &n
					if apply && n > 0 && !a.askPermanent(p, n) {
						// With --json stdout stays one JSON object, or nothing.
						if asJSON {
							fmt.Fprintln(a.stderr, "Nothing was deleted.")
						} else {
							fmt.Fprintln(a.stdout, "Nothing was deleted.")
						}
						return &exitCode{exitDeclined, nil}
					}
				}
				emit := func(r executor.Result) {
					act := ""
					if r.Action == plan.ActionDeletePermanently {
						act = string(r.Action)
					}
					// The command line has one detail field: the cause, then what was done
					// anyway (the jobs that were stopped), as two sentences.
					detail := r.Detail
					if r.StoppedText != "" {
						if detail != "" {
							detail = strings.TrimRight(detail, ". ") + ". "
						}
						detail += r.StoppedText
					}
					out.Results = append(out.Results, jsonResult{r.ItemID, r.Path, r.RuleID,
						string(r.State), r.Reason, r.Bytes, r.DryRun, r.TrashedTo, detail,
						r.Args, filepath.Base(r.Binary), act})
				}
				var o engine.Outcome
				o, execErr = e.ExecuteWith(cmd.Context(), p.ID, !apply, opts, emit)
				sum = o.Summary
				settle(lbs, out.Results, !apply)
				for _, lb := range lbs {
					al := jsonAppLeft{App: lb.ID, Name: lb.Name, Outcome: lb.Outcome, Reason: lb.Reason, InTrash: lb.InTrash, Deleted: lb.Deleted,
						Refused: []jsonLeftPart{}, NotSelected: lb.NotSelectedCount, NotSelectedBytes: lb.NotSelectedBytes}
					for _, lp := range lb.Refused {
						al.Refused = append(al.Refused, jsonLeftPart{lp.Item, lp.Path, lp.Part, lp.Reason})
					}
					out.Apps = append(out.Apps, al)
				}
			} else if !asJSON {
				a.cleanHeader(apply)
			}
			if apply {
				if f, err := a.free(); err == nil {
					out.FreeAfter = &f.Raw
				}
			}
			out.Summary = jsonSummary{sum.Deleted, sum.Trashed, sum.Skipped, sum.Failed,
				sum.FreedBytes, sum.TrashedBytes, sum.DeletedPermanently, sum.DeletedPermanentlyBytes, sum.Note}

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
	f.BoolVar(&quit, "quit", false, "ask an app of --app that runs to quit first, the way Quit in the Dock does (with --apply a yes is asked at a terminal)")
	f.BoolVar(&keepSettings, "keep-settings", false, "leave the permissions and settings of the apps of --app alone (they are reset with the app by default)")
	f.BoolVar(&yes, "yes", false, "answer the question to quit apps with yes in advance (never the one for Force Quit)")
	f.BoolVar(&deletePermanently, "delete-permanently", false, "delete what may be deleted directly instead of moving it to the Trash (with --apply the item count is typed at a terminal)")
	f.BoolVar(&all, "all", false, "take every item listed")
	f.BoolVar(&none, "none", false, "start from nothing instead of the safe items")
	f.StringArrayVar(&groups, "group", nil, "also take every item of this group (repeatable)")
	f.StringArrayVar(&rules, "rule", nil, "also take every item of this rule (repeatable)")
	f.StringArrayVar(&appNames, "app", nil, "an installed app, by name, bundle id or bundle path: its bundle and default parts (repeatable)")
	f.StringArrayVar(&resetNames, "reset", nil, "an installed app, by name, bundle id or bundle path: its default data parts, without the bundle (repeatable)")
	f.StringArrayVar(&sources, "source", nil, "files: also take the Downloads entries that this app downloaded, AirDrop or Other (repeatable)")
	f.StringVar(&dupGroup, "dup-group", "", "files: take every copy of this group of equal files but the one named by --keep; looks for equal files first (group id from scan --duplicates, or the path of any copy)")
	f.StringVar(&keepCopy, "keep", "", "files: with --dup-group, the copy that stays, by exact path or item id")
	f.StringArrayVar(&items, "item", nil, "also take this item, by id or exact path (repeatable)")
	f.StringArrayVar(&exGroups, "except-group", nil, "leave out every item of this group (repeatable)")
	f.StringArrayVar(&exRules, "except-rule", nil, "leave out every item of this rule (repeatable)")
	f.StringArrayVar(&exItems, "except-item", nil, "leave out this item, by id or exact path (repeatable)")
	f.IntVar(&confirmCount, "confirm-count", 0, "files: with --apply, the number of items a large plan removes (25 or more, or 10 GB or more), when there is no terminal to type it at")
	ff.add(cmd)
	return cmd
}

// unmatchedText words a selector that names nothing.
func unmatchedText(u plan.Unmatched) string {
	flag := "--" + u.Kind
	if u.Except {
		flag = "--except-" + u.Kind
	}
	switch u.Kind {
	case "app", "reset":
		return fmt.Sprintf("--%s %q names no installed app (preen scan applications prints them; a bundle path must be written as scan prints it)", u.Kind, u.Name)
	case "source":
		return fmt.Sprintf("%s %q names no source of the Downloads entries that were scanned (preen scan files prints each entry's source)", flag, u.Name)
	case "dup-group":
		return fmt.Sprintf("--dup-group %q names no group of equal files that was found (preen scan files --duplicates prints them; the ids change with every scan, so a path of one of its copies works too)", u.Name)
	case "keep":
		return fmt.Sprintf("--keep %q is not a copy in that group; name the copy that stays by its exact path as scan prints it", u.Name)
	case "item":
		return fmt.Sprintf("%s %q names no scanned item (use an item path exactly as scan prints it)", flag, u.Name)
	default:
		return fmt.Sprintf("%s %q names no %s of the scanned modules (scan prints the ids)", flag, u.Name, u.Kind)
	}
}

// refusedText words a whole-module selector that the applications module does
// not have.
func refusedText(r plan.Refusal) string {
	if r.Module == scanner.FilesModule {
		flag := "--" + r.Kind
		if r.Name != "" {
			flag += " " + r.Name
		}
		return fmt.Sprintf("%s selects nothing of the files module: %s; name each one with --item <id or path> (preen scan files prints them)%s", flag, r.Reason, filesPointer(r))
	}
	flag := "--" + r.Kind
	if r.Name != "" {
		flag += " " + r.Name
	}
	return fmt.Sprintf("%s selects nothing of the applications module: %s; name the app with --app <name> or --reset <name>", flag, r.Reason)
}

// filesPointer adds to the refusal of a whole Downloads selector the way to take
// a source group.
func filesPointer(r plan.Refusal) string {
	if r.Name == scanner.GroupDownloads || r.Name == scanner.RuleDownloads {
		return ", or all that one app downloaded with --source <app>"
	}
	return ""
}

// ambiguousText lists the apps an app name or id fits, with their paths, and
// marks the ones that cannot be offered.
func ambiguousText(am plan.Ambiguity) []string {
	lines := []string{fmt.Sprintf("--%s %q fits %d apps, so nothing is selected; name one by its bundle path:", am.Flag, am.Name, len(am.Candidates))}
	for _, c := range am.Candidates {
		line := "  " + appLine(c)
		if !c.Offered {
			line += "  (not offered: " + visible(c.Why) + ")"
		}
		lines = append(lines, line)
	}
	return lines
}

// confirm asks, one item at a time, about the never-auto items among ids and
// about the app bundles that only the Finder can move, and, for the apps of
// quitApps, the ones their running owner blocks.
// It asks only when the run is real and stdin is a terminal. The prompt goes
// to stderr so that --json output stays clean.
func (a *app) confirm(lookup func(string) (scanner.Item, bool), ids []string, apply bool, quitApps []string) map[string]bool {
	if !apply || !a.isTerminal(a.stdin) {
		return nil
	}
	a.stopped = false
	out := map[string]bool{}
	for _, id := range ids {
		it, ok := lookup(id)
		if !ok || it.Risk != catalogue.RiskNeverAuto && !it.ViaFinder {
			continue
		}
		// An item that the plan refuses whatever is answered is not asked about.
		// One whose owner runs is asked about when the run will quit that app:
		// by then the owner is gone, and the plan needs this yes.
		if it.Blocked != "" && !(it.Blocked == string(plan.ReasonOwnerRunning) && it.AppKey != "" && slices.Contains(quitApps, it.AppKey)) || it.ToolRefuses {
			continue
		}
		if scanner.NeedsOwnYes(it) {
			// A whole folder is named by typing its name; no flag stands for it.
			name := filepath.Base(it.Path)
			what, changed := "folder", scanner.ChangedWords(it.Newest, time.Now())
			if !scanner.IsNodeFolder(it) {
				what, changed = "file", ""
			}
			if changed != "" {
				changed += ". "
			}
			if words := scanner.SyncedWords(it.Synced); words != "" {
				changed += words + " "
			}
			fmt.Fprintf(a.stderr, "Move the %s %q (%s, %d files and folders) to the Trash? %sThe Trash keeps it until it is emptied. Type its name to go on: ",
				what, visible(it.Path), formatSize(it.SizeOnDisk), it.NodeEntries, changed)
			line, _ := a.answer()
			if a.context().Err() != nil {
				a.stopped = true
				return nil
			}
			// One name can be stored in two Unicode forms; a person types one.
			if norm.NFC.String(strings.TrimRight(line, "\r\n")) == norm.NFC.String(name) {
				out[id] = true
			}
			continue
		}
		fmt.Fprint(a.stderr, a.confirmPrompt(it))
		line, _ := a.answer()
		if a.context().Err() != nil {
			a.stopped = true
			return nil
		}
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
	if it.Module == scanner.ExtensionsModule {
		return fmt.Sprintf("Move %q (%s) to the Trash? %s [y/N] ", visible(it.Path), formatSize(it.SizeOnDisk),
			strings.Join(plan.PluginNotes(it.Path), " "))
	}
	if it.Module == scanner.PrivacyModule {
		signOut := ""
		if it.Group == catalogue.SourceBrowserCookies {
			signOut = plan.NoteSignedOut + " "
		}
		if it.Group == catalogue.SourceBrowserHistory && it.Note != "" {
			signOut = visible(it.Note) + " "
		}
		of := ""
		if it.Label != "" {
			of = " of profile " + visible(it.Label)
		}
		return fmt.Sprintf("Move %s%s (%s, %s) to the Trash? %s%s [y/N] ", visible(it.Title), of,
			plural(len(it.Members), "file"), formatSize(it.SizeOnDisk), signOut, plan.NoteTrashKeeps)
	}
	if it.ViaFinder {
		return fmt.Sprintf("Move %q (%s) to the Trash? %s [y/N] ", it.Path, formatSize(it.SizeOnDisk), confirmViaFinder)
	}
	if scanner.IsFiles(it) && it.Synced != "" {
		return fmt.Sprintf("Move %q (%s) to the Trash? It is also removed from the cloud and your other devices. [y/N] ", it.Path, formatSize(it.SizeOnDisk))
	}
	return fmt.Sprintf("Move %q (%s) to the Trash? [y/N] ", it.Path, formatSize(it.SizeOnDisk))
}

// trashNote says that the Trash is in the plan: it is emptied, how many items
// and how much, and that this cannot be undone. It is empty when the plan holds
// no Trash item. A dry run says "would".
func trashNote(p *plan.Plan, apply bool) string {
	var n int
	var size int64
	for _, ac := range p.Accepted {
		if ac.Item.Group == catalogue.GroupTrash {
			n++
			size += ac.Item.SizeOnDisk
		}
	}
	if n == 0 {
		return ""
	}
	verb := "will be emptied"
	if !apply {
		verb = "would be emptied"
	}
	return fmt.Sprintf("The Trash %s: %s, %s. This cannot be undone.", verb, plural(n, "item"), formatSize(size))
}

func (a *app) cleanHeader(apply bool) {
	if apply {
		fmt.Fprintln(a.stdout, "Applying: selected items are removed.")
	} else {
		fmt.Fprintln(a.stdout, "Dry run: nothing is removed. Add --apply to clean.")
	}
	fmt.Fprintln(a.stdout)
}

// printStaysBehind says, for each app whose bundle is in the plan, whether it
// moved to the Trash and what stays behind, so that an uninstall that leaves
// data is never silent. After a real run the lines come from the results.
func (a *app) printStaysBehind(apps []jsonAppLeft, stays []jsonStayInstalled, apply bool) {
	if len(apps) == 0 && len(stays) == 0 {
		return
	}
	w := a.stdout
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Apps")
	for _, si := range stays {
		fmt.Fprintf(w, "  %s\n", stayInstalledText(si, true))
	}
	for _, al := range apps {
		name := visible(al.Name)
		var head string
		switch al.Outcome {
		case "deleted":
			head = name + " deleted permanently"
		case "would-delete":
			head = name + " would be deleted permanently"
		case "moved":
			head = name + " moved to the Trash"
		case "not-uninstalled":
			head = fmt.Sprintf("%s was not uninstalled (%s)", name, al.Reason)
			if al.InTrash > 0 && al.Deleted > 0 {
				head += "; some of its files are in the Trash and some were deleted permanently"
			} else if al.InTrash > 0 {
				head += "; its files are in the Trash"
			} else if al.Deleted > 0 {
				head += "; its data was deleted permanently"
			} else {
				head += "; none of its files were moved"
			}
		case "would-not-uninstall":
			head = fmt.Sprintf("%s would not be uninstalled (%s)", name, al.Reason)
			if al.InTrash > 0 && al.Deleted > 0 {
				head += "; some of its files would go to the Trash and some would be deleted permanently"
			} else if al.InTrash > 0 {
				head += "; its files would go to the Trash"
			} else if al.Deleted > 0 {
				head += "; its data would be deleted permanently"
			} else {
				head += "; none of its files would be moved"
			}
		default:
			head = name + " would move to the Trash"
		}
		if len(al.Refused) == 0 && al.NotSelected == 0 {
			fmt.Fprintf(w, "  %s; nothing else Preen found for it stays behind\n", head)
			continue
		}
		fmt.Fprintf(w, "  %s; these parts stay behind:\n", head)
		for _, p := range al.Refused {
			line := fmt.Sprintf("    %-13s %s  (%s)", p.Part, visible(p.Path), p.Reason)
			if t := appRejectText("apps.part", p.Reason); t != "" {
				line += "  " + t
			}
			fmt.Fprintln(w, line)
		}
		if al.NotSelected > 0 {
			fmt.Fprintf(w, "    %s not selected, %s\n", plural(al.NotSelected, "other part"), formatSize(al.NotSelectedBytes))
		}
	}
}

// stayInstalledText words an app named with --app whose bundle is refused.
func stayInstalledText(si jsonStayInstalled, dry bool) string {
	why := si.Reason
	if t := appReasonText(plan.RuleBundle, si.Reason); t != "" {
		why += ": " + t
	} else if si.Detail != "" {
		why += ": " + visible(si.Detail)
	}
	if !dry {
		return fmt.Sprintf("%s stays installed (%s)", visible(si.Name), why)
	}
	if !si.data {
		return fmt.Sprintf("%s would stay installed (%s); nothing of it would be removed", visible(si.Name), why)
	}
	return fmt.Sprintf("%s would stay installed (%s); only its data would go to the Trash", visible(si.Name), why)
}

// planHasAppData says whether the plan accepted a part of the app with this key
// besides its bundle, so that a bundle that stays does not hide data that goes.
func planHasAppData(p *plan.Plan, appKey string) bool {
	if appKey == "" {
		return false
	}
	for _, ac := range p.Accepted {
		if ac.Item.AppKey == appKey && !plan.IsBundle(ac.Item) {
			return true
		}
	}
	return false
}

// isAppFlagKind says whether an unmatched kind is one of the app selectors.
func isAppFlagKind(k string) bool { return k == "app" || k == "reset" }

// appSelectorReported says whether an app selector that the plan package folds
// into its unmatched list has a message of its own.
func appSelectorReported(res plan.Selected, u plan.Unmatched) bool {
	for _, a := range res.Ambiguous {
		if a.Flag == u.Kind && a.Name == u.Name {
			return true
		}
	}
	for _, n := range res.NotOffered {
		if n.Flag == u.Kind && n.Arg == u.Name {
			return true
		}
	}
	return false
}

// appLine words one app of the index for a message.
func appLine(c plan.AppChoice) string {
	id := c.ID
	if id == "" {
		id = "no bundle id"
	}
	return fmt.Sprintf("%s (%s) at %s", visible(c.Name), visible(id), visible(c.Path))
}

// blockedAppText words an --app that is refused because the bundle is blocked
// or partial.
func blockedAppText(b plan.BlockedApp, hasData bool) string {
	var why string
	switch {
	case b.Blocked != "":
		why = b.Blocked
		switch b.Blocked {
		case "owner-running":
			// The one blocked app that --quit can still uninstall.
			return fmt.Sprintf("--app %q: %s is running; add --quit to quit it first, so nothing of it is selected%s",
				b.Arg, visible(b.Name), map[bool]string{true: "; use --reset to remove only its data"}[hasData])
		case "owner-unknown":
			why += ": cannot tell whether it is running"
		default:
			if t := appReasonText(plan.RuleBundle, b.Blocked); t != "" {
				why += ": " + t
			}
		}
	case b.Partial:
		why = "partial: part of the bundle could not be read"
	}
	hint := ""
	if hasData {
		hint = "; use --reset to remove only its data"
	}
	return fmt.Sprintf("--app %q: %s cannot be uninstalled (%s), so nothing of it is selected%s",
		b.Arg, visible(b.Name), why, hint)
}

// hasResetParts says whether the app with this key has at least one part that
// --reset takes: a default part that is neither the bundle nor a leftover.
func hasResetParts(sess *scanner.Session, appKey string) bool {
	if appKey == "" {
		return false
	}
	for _, it := range sess.Items() {
		if it.AppKey == appKey && plan.IsAppItem(it) && !plan.IsBundle(it) && !plan.IsLeftover(it) && it.AppDefault {
			return true
		}
	}
	return false
}

// blockedAppHasResetParts is hasResetParts for the app of a refused --app,
// found by the path of its bundle.
func blockedAppHasResetParts(sess *scanner.Session, b plan.BlockedApp) bool {
	for _, it := range sess.Items() {
		if plan.IsBundle(it) && it.Path == b.Path {
			return hasResetParts(sess, it.AppKey)
		}
	}
	return false
}

func (a *app) printClean(o jsonClean, apply, empty bool) {
	w := a.stdout
	if empty {
		fmt.Fprintln(w, "Nothing selected.")
	}
	for _, n := range o.Notes {
		fmt.Fprintln(w, visibleMessage(n))
	}
	stateWidth := 13
	if o.Removal != "" {
		stateWidth = 24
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
		if r.Action == string(plan.ActionDeletePermanently) && r.State == "deleted" {
			state = "deleted permanently"
			if r.DryRun {
				state = "would delete permanently"
			}
		}
		reason := r.Reason
		if reason == "" {
			reason = "-"
		}
		printLine(w, "  %-*s %-17s %10s  %s", stateWidth, state, reason, formatSize(r.Bytes), r.Path)
		if isAppRule(r.Rule) {
			if t := appRejectText(r.Rule, r.Reason); t != "" {
				fmt.Fprintf(w, "      %s\n", t)
			}
		}
		if r.Reason == executor.ReasonNoCopyLeft {
			fmt.Fprintf(w, "      %s\n", noCopyLeftText)
		}
		if len(r.Command) > 0 {
			verb := "ran"
			if r.DryRun {
				verb = "would run"
			}
			printLine(w, "      %s: %s", verb, joinCommand(r.tool, r.Command))
		}
		switch {
		case r.Reason == executor.ReasonRecycleFailed:
			fmt.Fprintf(w, "      %s\n", recycleFailedText(r.Detail))
		case r.Detail == executor.DetailPermanentDryRun && r.Reason == "":
			// The state column already says it.
		case r.Reason == executor.ReasonAppStays && r.Detail == executor.DetailAppStays:
			// The sentence of the reason above says it.
		case r.Detail != "" && r.Reason == "":
			printLine(w, "      %s", r.Detail)
		case r.Detail != "":
			printLine(w, "      %s: %s", reason, r.Detail)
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
			line := fmt.Sprintf("  %-18s %s", r.Reason, visible(path))
			if detail != "" {
				line += "  (" + visible(detail) + ")"
			}
			fmt.Fprintln(w, line)
			if isAppRule(r.rule) {
				if t := appRejectText(r.rule, r.Reason); t != "" {
					fmt.Fprintf(w, "      %s\n", t)
				}
			}
		}
	}
	a.printStaysBehind(o.Apps, o.StaysInstalled, apply)
	a.printUninstall(o)
	s := o.Summary
	fmt.Fprintln(w)
	del, tr := "Deleted", "Moved to the Trash"
	if !apply {
		del, tr = "Would delete", "Would move to the Trash"
	}
	if o.Removal != "" {
		// Caches and the Trash group are deleted as always; the rest of the
		// deletes are the ones the person chose.
		perm := "Deleted permanently"
		if !apply {
			perm = "Would delete permanently"
		}
		fmt.Fprintf(w, "%s: %s, %s freed\n", del, plural(s.Deleted-s.DeletedPermanently, "item"), formatSize(s.FreedBytes-s.DeletedPermanentlyBytes))
		fmt.Fprintf(w, "%s: %s, %s freed\n", perm, plural(s.DeletedPermanently, "item"), formatSize(s.DeletedPermanentlyBytes))
	} else {
		fmt.Fprintf(w, "%s: %s, %s freed\n", del, plural(s.Deleted, "item"), formatSize(s.FreedBytes))
	}
	what := "freed when the Trash is emptied"
	if o.Files != nil && (o.Files.FreesAtLeast || o.Files.Frees < o.Files.OnDisk) {
		// Copies that share their blocks give back less than they take; the
		// line of the Files module says how much.
		what = "on disk"
	}
	fmt.Fprintf(w, "%s: %s, %s %s\n", tr, plural(s.Trashed, "item"), formatSize(s.TrashedBytes), what)
	if t := filesPlanLine(o.Files); t != "" {
		fmt.Fprintln(w, t)
	}
	fmt.Fprintf(w, "Skipped: %d\n", s.Skipped)
	fmt.Fprintf(w, "Failed: %d\n", s.Failed)
	if s.Note != "" {
		fmt.Fprintln(w, s.Note)
	}
	fmt.Fprintln(w, "Rejected: "+fmt.Sprint(len(o.Rejections)))
	if o.FreeBefore != nil && o.FreeAfter != nil {
		fmt.Fprintf(w, "Free space: %s before, %s after\n", formatSize(*o.FreeBefore), formatSize(*o.FreeAfter))
	}
	if o.LeftOut > 0 {
		fmt.Fprintf(w, "\nNot selected: %s, %s, not read in full or blocked. preen scan shows why.\n",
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

// askPermanent shows what a permanent run will do and asks for the number of
// items to be typed. It reports whether the exact number was typed. The text
// goes to stderr, so that --json output stays clean. It names the apps, says
// what is refused and what goes to the Trash or elsewhere and why, and says
// that nothing can be undone.
func (a *app) askPermanent(p *plan.Plan, n int) bool {
	w := a.stderr
	tot := p.Totals()
	perm := tot[plan.ActionDeletePermanently]
	fmt.Fprintln(w)
	for _, t := range p.AppTotals() {
		if t.DeleteItems == 0 && t.TrashItems == 0 || t.Shared {
			continue
		}
		if t.DeleteItems == 0 {
			fmt.Fprintf(w, "  %s: goes to the Trash with its data (%s, %s)\n", visible(t.Name), plural(t.TrashItems, "item"), formatSize(t.TrashBytes))
			continue
		}
		line := fmt.Sprintf("  %s: %s, %s deleted permanently", visible(t.Name), plural(t.DeleteItems, "item"), formatSize(t.DeleteBytes))
		if t.TrashItems > 0 {
			line += fmt.Sprintf("; %s, %s goes to the Trash", plural(t.TrashItems, "item"), formatSize(t.TrashBytes))
		}
		fmt.Fprintln(w, line)
	}
	var other []plan.Accepted
	for _, ac := range p.Accepted {
		if ac.Action == plan.ActionDeletePermanently && !plan.IsAppItem(ac.Item) {
			other = append(other, ac)
		}
	}
	if len(other) > 0 {
		fmt.Fprintln(w, "  Also deleted permanently:")
		for _, ac := range other {
			fmt.Fprintf(w, "    %10s  %s\n", formatSize(ac.Item.SizeOnDisk), visible(ac.Item.Path))
		}
	}
	a.trashReasons(w, p)
	if t := tot[plan.ActionRecycle]; t.Items > 0 {
		fmt.Fprintf(w, "  %s, %s go through the Finder, which asks for an administrator password.\n", plural(t.Items, "item"), formatSize(t.Bytes))
	}
	if t := tot[plan.ActionCommand]; t.Items > 0 {
		fmt.Fprintf(w, "  %s, %s are removed by their tool's own command.\n", plural(t.Items, "item"), formatSize(t.Bytes))
	}
	if t := tot[plan.ActionDelete]; t.Items > 0 {
		fmt.Fprintf(w, "  %s, %s are deleted as caches, as always.\n", plural(t.Items, "item"), formatSize(t.Bytes))
	}
	// What stays, before the count is typed.
	if len(p.Rejected) > 0 {
		fmt.Fprintln(w, "  Not included:")
		for _, r := range p.Rejected {
			path := r.Path
			if path == "" {
				path = r.ItemID
			}
			line := fmt.Sprintf("    %s  (%s", visible(path), r.Reason)
			if r.Detail != "" {
				line += ": " + visible(r.Detail)
			}
			fmt.Fprintln(w, line+")")
		}
	}
	fmt.Fprintf(w, "These %s, %s, will be deleted permanently. This cannot be undone and the Trash will not keep a copy.\nType %d to delete them, anything else to stop: ",
		plural(n, "item"), formatSize(perm.Bytes), n)
	line, _ := a.answer()
	fmt.Fprintln(w)
	return strings.TrimSpace(line) == strconv.Itoa(n)
}

// trashReasons says which items go to the Trash in a permanent run, one line for
// each reason: a kind that is never deleted directly, data that follows an app
// that is not deleted for good, an app that could not be checked as removable.
func (a *app) trashReasons(w io.Writer, p *plan.Plan) {
	permBundle, anyBundle := map[string]bool{}, map[string]bool{}
	for _, ac := range p.Accepted {
		if plan.IsBundle(ac.Item) {
			anyBundle[ac.Item.AppKey] = true
			if ac.Action == plan.ActionDeletePermanently {
				permBundle[ac.Item.AppKey] = true
			}
		}
	}
	var kinds, follows, apps struct {
		n int
		b int64
	}
	for _, ac := range p.Accepted {
		if ac.Action != plan.ActionTrash {
			continue
		}
		it := ac.Item
		keys := append([]string{it.AppKey}, it.AppKeys...)
		followed := false
		for _, k := range keys {
			if k != "" && anyBundle[k] && !permBundle[k] {
				followed = true
			}
		}
		switch {
		case plan.IsBundle(it):
			apps.n++
			apps.b += it.SizeOnDisk
		case plan.IsAppItem(it) && followed:
			follows.n++
			follows.b += it.SizeOnDisk
		default:
			kinds.n++
			kinds.b += it.SizeOnDisk
		}
	}
	if kinds.n > 0 {
		fmt.Fprintf(w, "  %s, %s go to the Trash, because these kinds are never deleted directly.\n", plural(kinds.n, "item"), formatSize(kinds.b))
	}
	if follows.n > 0 {
		fmt.Fprintf(w, "  %s, %s go to the Trash, because the app they belong to is not deleted for good.\n", plural(follows.n, "item"), formatSize(follows.b))
	}
	if apps.n > 0 {
		fmt.Fprintf(w, "  %s, %s go to the Trash, because they could not be checked as removable whole.\n", plural(apps.n, "app"), formatSize(apps.b))
	}
}

// accessLists splits the groups that were not read in full: the ids of those
// that could not be read at all, and of those that list items but had an
// unreadable folder. Both lists are never nil.
func accessLists(groups []scanner.GroupSummary) (none, part []string) {
	none, part = []string{}, []string{}
	for _, g := range groups {
		if g.State == scanner.GroupNoAccess {
			none = append(none, g.ID)
		} else if g.Unread {
			part = append(part, g.ID)
		}
	}
	return none, part
}
