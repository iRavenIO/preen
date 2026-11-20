package main

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// appReasonText says in a plain sentence what a reason of the applications
// module means for an item of the given rule, and what the person can do. The
// reasons that are about an app bundle are worded only for the bundle rule; a
// part or a leftover gets its own words for the reasons it can have. It returns
// "" for a reason it has no words for, which other modules use with their own
// meaning.
func appReasonText(rule, reason string) string {
	switch reason {
	case "shared":
		return "Other apps share this folder, so it stays unless the bundle of every one of them is in the same run."
	case "app-incomplete":
		return "Part of this app's data was not moved, so the app itself was left in place and still starts. Fix the cause and clean again."
	case "app-stays":
		return "The app could not be removed, so its files were left alone."
	case "app-installed":
		return "An app with this id is installed now, so this is not a leftover."
	case "app-unknown":
		return "Preen could not ask macOS whether this app is installed, so the data was left alone. Try again."
	}
	if rule != plan.RuleBundle {
		switch reason {
		case "other-device":
			return "This folder is on another volume than the one it was found on, so Preen leaves it alone."
		case "changed":
			return "This folder changed after the scan, so Preen left it alone. Scan again."
		case "protected":
			return "This folder is protected, so Preen never touches it."
		}
		return ""
	}
	switch reason {
	case "needs-admin":
		return "Preen cannot move this app by itself. Move it to the Trash in Finder."
	case "needs-helper":
		return "Root owns this app, so an administrator must remove it. Switch on Preen's helper in the window, then scan again."
	case "system-extension":
		return "This app holds a system extension. Remove it in Finder, so that macOS removes the extension too."
	case "no-id":
		return "This app has no bundle id, so its data cannot be told from other data. Move it to the Trash in Finder."
	case "apple":
		return "This is an Apple app. Preen never moves it."
	case "protected":
		return "Preen never moves this app. It is listed so that nothing found is hidden."
	case "other-device":
		return "This app is on another volume than its folder. Move it to the Trash in Finder."
	case "bundle-unknown":
		return "Preen could not look inside this app. Scan again, or move it to the Trash in Finder."
	case "changed":
		return "This app is not the one the scan saw. Scan again."
	}
	return ""
}

// confirmViaFinder is the question's second part for an app that only the
// Finder can move: the window says the same words.
const confirmViaFinder = "macOS should ask for an administrator password. The app should go to your Trash."

// recycleFailedText words an app that the system was asked to move and did not:
// the window says the same words.
func recycleFailedText(message string) string {
	return "macOS did not move it: " + visible(message)
}

// systemFileSentence is what Preen says about a file of an app under /Library:
// the window says the same words.
const systemFileSentence = "This file is for all users of the Mac. It needs an administrator, so Preen only lists it. Preen's command line removes it, once its app is gone."

// appRejectText is appReasonText plus the one reason of a part that has words
// of its own: needs-admin on a file of an app under /Library, which only such a
// file can have outside the bundle rule.
func appRejectText(rule, reason string) string {
	if rule != plan.RuleBundle && reason == "needs-admin" {
		return systemFileSentence
	}
	return appReasonText(rule, reason)
}

// visible makes text that was read from disk safe to print: a control
// character (C0 or C1), a bidirectional override or isolate and a zero-width
// character become a question mark.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return '?'
		}
		return r
	}, s)
}

// isAppRule reports whether a rule id belongs to the applications module.
func isAppRule(rule string) bool {
	return rule == scanner.RulePart || rule == scanner.RuleLeftover || rule == plan.RuleBundle
}

// appNoteText says a note of the applications module in plain words. It
// returns false for a note that is not one of the module's.
func appNoteText(n scanner.RuleNote) (string, bool) {
	if !isAppRule(n.RuleID) {
		return "", false
	}
	n.Detail = visible(n.Detail)
	said := func(rest string) string {
		if n.Path == "" {
			return rest
		}
		return visible(n.Path) + ": " + rest
	}
	switch n.Reason {
	case scanner.ReasonBundleRefused:
		return "some apps were left out of the list: " + n.Detail + ". Move them to the Trash in Finder if you want them gone", true
	case scanner.ReasonNoIDApp:
		return said(n.Detail + ". Preen cannot tell whether this is a leftover, so it is not offered"), true
	case scanner.ReasonNoEvidence:
		return said(n.Detail + ". Preen does not call it a leftover without that proof"), true
	case scanner.ReasonUnreadable:
		return said("could not be read, so it is not offered: " + n.Detail), true
	case scanner.ReasonNoID:
		return n.Detail, true
	case scanner.ReasonIndexIncomplete:
		return "no leftovers are offered, because the list of installed apps could not be trusted: " + n.Detail, true
	case scanner.ReasonOfferedElsewhere:
		return n.Detail + ", so it is not offered a second time here", true
	case scanner.ReasonTooRecent:
		return said(n.Detail + ". Preen offers them once nothing in them has changed for that long"), true
	case scanner.ReasonSystemHeld:
		return said(n.Detail + ". Preen does not offer them"), true
	}
	return "", false
}

// holdsWords says why a part is not ticked with its app.
func holdsWords(holds string) string {
	switch holds {
	case "":
		return ""
	case "documents":
		return "holds documents, so it is ticked on its own"
	case scanner.HoldsLarge:
		return "very large, so it is ticked on its own"
	}
	return fmt.Sprintf("holds %q of another module, so it is ticked on its own", holds)
}

// appWords is what a scan says about one item of the applications module,
// after its size and path.
func appWords(it scanner.Item) []string {
	var w []string
	if it.Risk == catalogue.RiskNeverAuto {
		w = append(w, "never-auto: asked about one at a time")
	}
	if it.Partial {
		w = append(w, "partial: part of it could not be read")
	}
	if s := holdsWords(it.Holds); s != "" {
		w = append(w, s)
	}
	if it.ViaFinder && it.Note != "" {
		w = append(w, it.Note+"; it is asked about on its own")
	}
	if len(it.AppKeys) > 1 {
		w = append(w, "shared by "+visible(it.AppName))
	}
	switch it.Blocked {
	case "":
	case scanner.BlockedNeedsAdmin:
		if it.Part == scanner.PartSystem {
			w = append(w, visible(it.BlockedBy), "needs an administrator")
		} else if it.NeedsHelper {
			w = append(w, appReasonText(it.RuleID, "needs-helper"))
		} else if s := appReasonText(it.RuleID, it.Blocked); s != "" {
			w = append(w, s)
		} else {
			w = append(w, "blocked: "+it.Blocked)
		}
	case scanner.BlockedOwnerRunning:
		w = append(w, "quit "+visible(it.BlockedBy)+" to clean")
	case scanner.BlockedOwnerUnknown:
		w = append(w, "cannot tell whether its app is running")
	default:
		if s := appReasonText(it.RuleID, it.Blocked); s != "" {
			w = append(w, s)
		} else {
			w = append(w, "blocked: "+it.Blocked)
		}
	}
	return w
}

// printInstalledApps prints the group of installed apps one app at a time: the
// app's name, id, total size and the day it was last opened, then its parts
// below it. A part that several apps share comes last, under its own heading.
func (a *app) printInstalledApps(items []scanner.Item) {
	type appRow struct {
		key, name, id string
		last          string
		size          int64
		items         []scanner.Item
	}
	rows := map[string]*appRow{}
	var shared []scanner.Item
	var order []string
	for _, it := range items {
		if it.AppKey == "" {
			shared = append(shared, it)
			continue
		}
		r := rows[it.AppKey]
		if r == nil {
			r = &appRow{key: it.AppKey, name: visible(it.AppName), id: visible(it.App), last: "unknown"}
			rows[it.AppKey] = r
			order = append(order, it.AppKey)
		}
		r.size += it.SizeOnDisk
		r.items = append(r.items, it)
		if it.Part == plan.PartBundle {
			r.last = formatDate(it.LastUsed)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		x, y := rows[order[i]], rows[order[j]]
		if ln, rn := strings.ToLower(x.name), strings.ToLower(y.name); ln != rn {
			return ln < rn
		}
		return x.id < y.id
	})
	line := func(it scanner.Item) {
		match := it.Match
		if match == "" {
			match = "-"
		}
		s := fmt.Sprintf("      %-13s %-9s %10s  %s", it.Part, match, formatSize(it.SizeOnDisk), visible(it.Path))
		if w := appWords(it); len(w) > 0 {
			s += "  " + strings.Join(w, "; ")
		}
		fmt.Fprintln(a.stdout, s)
	}
	for _, k := range order {
		r := rows[k]
		id := r.id
		if id == "" {
			id = "no bundle id"
		}
		fmt.Fprintf(a.stdout, "  %s (%s)  %s  last opened %s\n", r.name, id, formatSize(r.size), r.last)
		sort.SliceStable(r.items, func(i, j int) bool {
			x, y := r.items[i], r.items[j]
			if (x.Part == plan.PartBundle) != (y.Part == plan.PartBundle) {
				return x.Part == plan.PartBundle
			}
			if x.SizeOnDisk != y.SizeOnDisk {
				return x.SizeOnDisk > y.SizeOnDisk
			}
			return x.Path < y.Path
		})
		for _, it := range r.items {
			line(it)
		}
	}
	if len(shared) > 0 {
		fmt.Fprintln(a.stdout, "  Shared by several apps")
		for _, it := range shared {
			line(it)
		}
	}
}

// leftBehind is what stays behind for one app whose bundle the plan accepted,
// and, after a real run, what became of it.
type leftBehind struct {
	Name, ID, BundleID string
	// Parts are the parts of the app that are in the plan.
	Parts []leftPart
	// Refused are the parts that were asked for and the plan refused, and, after
	// a run, the parts that were not moved.
	Refused []leftPart
	// NotSelected are the parts of the app that were not asked for.
	NotSelectedCount int
	NotSelectedBytes int64
	// Outcome is "would-move" or "would-not-uninstall" for a dry run and
	// "moved" or "not-uninstalled" after a run, with the Reason of the
	// bundle's result. InTrash counts the parts that went (or would go) to the
	// Trash.
	Outcome string
	Reason  string
	InTrash int
	// Deleted counts the parts that were (or would be) deleted permanently.
	Deleted int
}

type leftPart struct {
	Item, Path, Part, Reason string
}

// staysBehind lists, for each app whose bundle is in the plan, the parts that
// will stay behind: those the plan refused and those that were not selected.
func staysBehind(sess *scanner.Session, ids []string, p *plan.Plan) []leftBehind {
	picked := map[string]bool{}
	for _, id := range ids {
		picked[id] = true
	}
	rejected := map[string]plan.Rejected{}
	for _, r := range p.Rejected {
		rejected[r.ItemID] = r
	}
	inPlan := map[string]bool{}
	for _, ac := range p.Accepted {
		inPlan[ac.Item.ID] = true
	}
	all := sess.Items()
	var out []leftBehind
	for _, ac := range p.Accepted {
		b := ac.Item
		if !plan.IsBundle(b) {
			continue
		}
		lb := leftBehind{Name: b.AppName, ID: b.App, BundleID: b.ID, Outcome: "would-move"}
		for _, it := range all {
			if it.ID == b.ID || plan.IsBundle(it) || plan.IsLeftover(it) || !plan.IsAppItem(it) {
				continue
			}
			mine := it.AppKey == b.AppKey
			for _, k := range it.AppKeys {
				mine = mine || k == b.AppKey
			}
			if !mine {
				continue
			}
			if inPlan[it.ID] {
				lb.Parts = append(lb.Parts, leftPart{it.ID, it.Path, it.Part, ""})
				continue
			}
			switch r, refused := rejected[it.ID]; {
			case refused:
				lb.Refused = append(lb.Refused, leftPart{it.ID, it.Path, it.Part, string(r.Reason)})
			case !picked[it.ID]:
				lb.NotSelectedCount++
				lb.NotSelectedBytes += it.SizeOnDisk
			}
		}
		sort.Slice(lb.Refused, func(i, j int) bool { return lb.Refused[i].Path < lb.Refused[j].Path })
		out = append(out, lb)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// settle turns the plan's view of each app into what a run did, or in a dry
// run what it would do. The bundle's result says whether the app was moved; a
// part counts as staying unless its result is the Trash (or it was already
// gone or ignored).
func settle(lbs []leftBehind, results []jsonResult, dry bool) {
	moved, notMoved, deleted := "moved", "not-uninstalled", "deleted"
	if dry {
		moved, notMoved, deleted = "would-move", "would-not-uninstall", "would-delete"
	}
	perm := func(r jsonResult) bool {
		return r.Action == string(plan.ActionDeletePermanently) && r.State == string(executor.Deleted) && r.Reason == ""
	}
	by := map[string]jsonResult{}
	for _, r := range results {
		by[r.Item] = r
	}
	for i := range lbs {
		lb := &lbs[i]
		br, ok := by[lb.BundleID]
		switch {
		case ok && perm(br):
			lb.Outcome = deleted
		case ok && br.State == string(executor.Trashed) && br.Reason == "":
			lb.Outcome = moved
		case ok:
			lb.Outcome, lb.Reason = notMoved, br.Reason
			if lb.Reason == "" {
				lb.Reason = br.State
			}
		default:
			lb.Outcome, lb.Reason = notMoved, "not-run"
		}
		for _, pt := range lb.Parts {
			r, ok := by[pt.Item]
			switch {
			case ok && perm(r):
				lb.Deleted++
			case ok && r.State == string(executor.Trashed) && r.Reason == "":
				lb.InTrash++
			case ok && r.State == string(executor.Skipped) && (r.Reason == executor.ReasonGone || r.Reason == executor.ReasonIgnored):
			default:
				why := "not-run"
				if ok {
					why = r.Reason
					if why == "" {
						why = r.State
					}
				}
				lb.Refused = append(lb.Refused, leftPart{pt.Item, pt.Path, pt.Part, why})
			}
		}
		sort.Slice(lb.Refused, func(i, j int) bool { return lb.Refused[i].Path < lb.Refused[j].Path })
	}
}

// printSystemCommands prints, after the list, how to remove what needs an
// administrator. For a file of an app that is gone it prints the commands of
// the command line, each on its own line; for a file of an installed app it
// says that the file goes after the app is uninstalled. The commands are text:
// nothing here runs them.
func (a *app) printSystemCommands(items []scanner.Item) {
	var sys []scanner.Item
	for _, it := range items {
		if plan.IsSystem(it) {
			sys = append(sys, it)
		}
	}
	if len(sys) == 0 {
		return
	}
	sort.SliceStable(sys, func(i, j int) bool { return sys[i].Path < sys[j].Path })
	fmt.Fprintln(a.stdout, "To remove what needs an administrator")
	for _, it := range sys {
		if plan.IsLeftover(it) {
			fmt.Fprintln(a.stdout, "  Each command checks again whether the program still runs.")
			break
		}
	}
	for _, it := range sys {
		if !plan.IsLeftover(it) {
			fmt.Fprintf(a.stdout, "  %s  goes after the app is uninstalled\n", visible(it.Path))
			continue
		}
		fmt.Fprintf(a.stdout, "  %s\n", visible(it.Path))
		for _, c := range plan.SystemCommands(it) {
			fmt.Fprintf(a.stdout, "    %s\n", c)
		}
	}
	fmt.Fprintln(a.stdout)
}
