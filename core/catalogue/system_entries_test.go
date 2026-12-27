package catalogue

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The built-in catalogue has exactly these entries of scope root: the system
// groups of Cleanup. Each is held to the load checks, is moved to the Trash
// only, is never ticked in advance and is never read by the person's side.
func TestBuiltinCatalogueHasExactlyTheSystemRootEntries(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		group  string
		paths  string
		owners string
		minAge int
	}{
		// Live stores of system accounts are not offered: root only.
		"cleanup.system-caches":       {"system-caches", "/Library/Caches/*", "[root]", 0},
		"cleanup.system-logs.library": {"system-logs", "/Library/Logs/*", "[root]", 7},
		// Rotated files as they are; a plain log only when it was quiet for 7 days.
		"cleanup.system-logs.var-log":       {"system-logs", "/private/var/log/*.log.* /private/var/log/*.gz /private/var/log/*.bz2", "[root _mdnsresponder]", 0},
		"cleanup.system-logs.var-log-plain": {"system-logs", "/private/var/log/*.log", "[root _mdnsresponder]", 7},
		"cleanup.system-crash-reports":      {"system-crash-reports", "/Library/Logs/DiagnosticReports/*", "[any]", 0},
	}
	got := c.RootEntries()
	// The plug-ins of /Library have no paths: code finds them by its own table.
	got = slices.DeleteFunc(got, func(e Entry) bool {
		if e.ID != "extensions.system-plug-ins" {
			return false
		}
		if e.Source != SourcePlugins || e.Risk != RiskNeverAuto || e.Remove != RemoveTrash || len(e.Paths) > 0 || !e.NoPreselect {
			t.Errorf("%s: %+v", e.ID, e)
		}
		return true
	})
	if len(got) != len(want) {
		t.Fatalf("%d root entries, want %d", len(got), len(want))
	}
	for _, e := range got {
		w, ok := want[e.ID]
		if !ok {
			t.Errorf("unexpected root entry %s", e.ID)
			continue
		}
		var ps []string
		for _, p := range e.Paths {
			ps = append(ps, p.String())
		}
		sort.Strings(ps)
		wp := strings.Fields(w.paths)
		sort.Strings(wp)
		switch {
		case e.Scope != ScopeRoot, e.Module != "cleanup", e.Group != w.group:
			t.Errorf("%s: scope %q module %q group %q", e.ID, e.Scope, e.Module, e.Group)
		case !e.NoPreselect, e.Risk != RiskReview:
			t.Errorf("%s: preselected or risk %q", e.ID, e.Risk)
		case e.Remove != RemoveTrash || e.CanDeletePermanently:
			t.Errorf("%s removes by %s", e.ID, e.Remove)
		case fmt.Sprint(e.ExpectedOwners) != w.owners:
			t.Errorf("%s owners %v, want %s", e.ID, e.ExpectedOwners, w.owners)
		case strings.Join(ps, " ") != strings.Join(wp, " "):
			t.Errorf("%s paths %v", e.ID, ps)
		case e.MinAgeDays != w.minAge:
			t.Errorf("%s min_age_days %d, want %d", e.ID, e.MinAgeDays, w.minAge)
		case e.Title == "":
			t.Errorf("%s has no title", e.ID)
		case w.minAge > 0 && !strings.Contains(e.Title, "left alone"):
			t.Errorf("%s: the title does not say that a log a service is writing is left alone: %q", e.ID, e.Title)
		}
		if _, ok := c.RootEntry(e.ID); !ok {
			t.Errorf("RootEntry does not find %s", e.ID)
		}
	}
}

// The person's side of the built-in catalogue holds no system entry: no accessor
// returns a root entry, no claim is made for a path below the home, and the
// groups only the root engine fills are not in the module list.
func TestBuiltinPersonAccessorsNeverReturnTheSystemEntries(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Entries() {
		if e.Scope != ScopePerson || len(e.ExpectedOwners) != 0 {
			t.Errorf("%s: scope %q, expected owners %v", e.ID, e.Scope, e.ExpectedOwners)
		}
		for _, p := range e.Paths {
			if p.Absolute() {
				t.Errorf("%s: %s is absolute", e.ID, p)
			}
		}
		if strings.HasPrefix(e.ID, "cleanup.system-") {
			t.Errorf("Entries returned %s", e.ID)
		}
	}
	for _, e := range c.Module("cleanup") {
		if e.Scope == ScopeRoot {
			t.Errorf("Module returned %s", e.ID)
		}
	}
	for _, id := range []string{"cleanup.system-caches", "cleanup.system-logs.library", "cleanup.system-logs.var-log", "cleanup.system-logs.var-log-plain", "cleanup.system-crash-reports"} {
		if _, ok := c.Entry(id); ok {
			t.Errorf("Entry found %s", id)
		}
	}
	// A path below the home with the same names is the person's, not root's.
	for _, rel := range [][]string{{"Library", "Caches", "x"}, {"Library", "Logs", "x"}, {"Library", "Logs", "DiagnosticReports", "x"}} {
		if e, ok := c.Claim(rel); ok && e.Scope == ScopeRoot {
			t.Errorf("%v claimed by %s", rel, e.ID)
		}
	}
	for _, m := range c.AllModules() {
		for _, g := range m.Groups {
			if strings.HasPrefix(g.ID, "system-") {
				t.Errorf("module %s lists the root group %s", m.ID, g.ID)
			}
			if _, ok := c.Group(g.ID); !ok {
				t.Errorf("group %s not found", g.ID)
			}
		}
	}
	for _, id := range []string{"system-caches", "system-logs", "system-crash-reports"} {
		if _, ok := c.Group(id); ok {
			t.Errorf("Group found the root group %s", id)
		}
	}
	rg := c.RootGroups()
	if len(rg) != 3 || rg[0].ID != "system-caches" || rg[1].ID != "system-logs" || rg[2].ID != "system-crash-reports" {
		t.Errorf("root groups %+v", rg)
	}
}

// A matching and a non-matching tree on a fake system root: each entry takes
// the items directly inside its place, in the form it names, and nothing else.
func TestSystemEntriesMatchTheirTrees(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	trees := map[string]struct{ match, other []string }{
		"cleanup.system-caches": {
			match: []string{"/Library/Caches/com.vendor.App", "/Library/Caches/Adobe", "/Library/Caches/x.db"},
			other: []string{"/Library/Caches", "/Library/Caches/com.vendor.App/Data", "/Library/Logs/a", "/Library/Preferences/a", "/Library/Cache/a"},
		},
		"cleanup.system-logs.library": {
			match: []string{"/Library/Logs/Setup.log", "/Library/Logs/Vendor", "/Library/Logs/old.txt"},
			other: []string{"/Library/Logs", "/Library/Logs/Vendor/a.log", "/Library/Caches/a.log", "/Library/Logs/DiagnosticReports/a.ips"},
		},
		"cleanup.system-logs.var-log": {
			match: []string{"/private/var/log/system.log.0", "/private/var/log/system.log.0.gz", "/private/var/log/wifi.log.1", "/private/var/log/old.gz", "/private/var/log/old.bz2"},
			other: []string{"/private/var/log", "/private/var/log/system.log", "/private/var/log/asl/x.log", "/private/var/log/DiagnosticMessages/x.gz", "/private/var/log/notes.txt", "/private/var/db/x.log", "/private/var/folders/x.log", "/private/var/log/a/b.log"},
		},
		"cleanup.system-logs.var-log-plain": {
			match: []string{"/private/var/log/system.log", "/private/var/log/wifi.log", "/private/var/log/install.log"},
			other: []string{"/private/var/log", "/private/var/log/system.log.0", "/private/var/log/old.gz", "/private/var/log/asl/x.log", "/private/var/log/a/b.log", "/private/var/db/x.log"},
		},
		"cleanup.system-crash-reports": {
			match: []string{"/Library/Logs/DiagnosticReports/app.ips", "/Library/Logs/DiagnosticReports/Retired"},
			other: []string{"/Library/Logs/DiagnosticReports", "/Library/Logs/DiagnosticReports/Retired/a.ips", "/Library/Logs/other.ips", "/Library/Caches/DiagnosticReports/a"},
		},
	}
	for id, tr := range trees {
		e, ok := c.RootEntry(id)
		if !ok {
			t.Fatalf("no entry %s", id)
		}
		hit := func(path string) bool {
			for _, p := range e.Paths {
				if p.Match(splitAbs(path)) {
					return true
				}
			}
			return false
		}
		for _, p := range tr.match {
			if !hit(p) {
				t.Errorf("%s does not match %s", id, p)
			}
		}
		for _, p := range tr.other {
			if hit(p) {
				t.Errorf("%s matches %s", id, p)
			}
		}
	}
}

// The built-in entries of the applications module of scope root are exactly the
// nine below: each held to the load checks of its tie, none ticked
// in advance, none removed but by the Trash, and none seen by a generic reader.
func TestBuiltinCatalogueHasExactlyTheTiedRootEntries(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		group, paths, owners, risk string
		tie                        Tie
	}
	want := map[string]row{
		"apps.system-bundle":           {"installed-apps", "/Applications/*.app /Applications/*/*.app", "[any]", "review", TieAppBundle},
		"apps.system-part.daemon":      {"installed-apps", "/Library/LaunchDaemons/*.plist", "[root]", "review", TieAppID},
		"apps.system-part.agent":       {"installed-apps", "/Library/LaunchAgents/*.plist", "[root]", "review", TieAppID},
		"apps.system-part.helper":      {"installed-apps", "/Library/PrivilegedHelperTools/*", "[root]", "review", TieAppID},
		"apps.system-part.support":     {"installed-apps", "/Library/Application Support/*", "[any]", "review", TieAppID},
		"apps.system-leftover.daemon":  {"leftovers", "/Library/LaunchDaemons/*.plist", "[root]", "never-auto", TieGoneID},
		"apps.system-leftover.agent":   {"leftovers", "/Library/LaunchAgents/*.plist", "[root]", "never-auto", TieGoneID},
		"apps.system-leftover.helper":  {"leftovers", "/Library/PrivilegedHelperTools/*", "[root]", "never-auto", TieGoneID},
		"apps.system-leftover.support": {"leftovers", "/Library/Application Support/*", "[any]", "never-auto", TieGoneID},
	}
	got := c.TiedRootEntries()
	if len(got) != len(want) {
		t.Fatalf("%d tied root entries, want %d", len(got), len(want))
	}
	for _, e := range got {
		w, ok := want[e.ID]
		if !ok {
			t.Errorf("unexpected tied entry %s", e.ID)
			continue
		}
		var ps []string
		for _, p := range e.Paths {
			ps = append(ps, p.String())
		}
		switch {
		case e.Scope != ScopeRoot, e.Module != "applications", e.Group != w.group, e.Tie != w.tie:
			t.Errorf("%s: scope %q module %q group %q tie %q", e.ID, e.Scope, e.Module, e.Group, e.Tie)
		case !e.NoPreselect, string(e.Risk) != w.risk, e.Risk == RiskSafe:
			t.Errorf("%s: preselected or risk %q", e.ID, e.Risk)
		case e.Remove != RemoveTrash || e.CanDeletePermanently:
			t.Errorf("%s removes by %s", e.ID, e.Remove)
		case fmt.Sprint(e.ExpectedOwners) != w.owners:
			t.Errorf("%s owners %v, want %s", e.ID, e.ExpectedOwners, w.owners)
		case strings.Join(ps, " ") != w.paths:
			t.Errorf("%s paths %v", e.ID, ps)
		case e.Title == "" || e.MinAgeDays != 0 || len(e.Excludes) != 0:
			t.Errorf("%s: title %q min age %d excludes %v", e.ID, e.Title, e.MinAgeDays, e.Excludes)
		}
		if _, ok := c.RootEntry(e.ID); !ok {
			t.Errorf("RootEntry does not find %s", e.ID)
		}
		if _, ok := c.Entry(e.ID); ok {
			t.Errorf("Entry finds %s", e.ID)
		}
	}
	// The generic reader never sees an entry that needs a tie.
	for _, e := range c.RootEntries() {
		if e.Tie != "" || e.Module == "applications" {
			t.Errorf("RootEntries returned %s", e.ID)
		}
	}
	for _, e := range c.Entries() {
		if e.Module == "applications" {
			t.Errorf("Entries returned %s", e.ID)
		}
	}
	// The groups of the applications module stay in the person's list, and the
	// groups that only root fills are the three of Cleanup still.
	for _, m := range c.AllModules() {
		if m.ID != "applications" {
			continue
		}
		var ids []string
		for _, g := range m.Groups {
			ids = append(ids, g.ID)
		}
		if strings.Join(ids, " ") != "installed-apps leftovers" {
			t.Errorf("groups of the applications module: %v", ids)
		}
	}
	if rg := c.RootGroups(); len(rg) != 3 {
		t.Errorf("root groups %+v", rg)
	}
}

// A matching and a non-matching tree for each tied entry: the pattern names the
// place and the form only; the tie rules decide which of these items is offered.
func TestTiedEntriesMatchTheirTrees(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	launch := func(dir string) struct{ match, other []string } {
		return struct{ match, other []string }{
			match: []string{dir + "/com.vendor.d.plist", dir + "/Vendor.helper.plist"},
			other: []string{dir, dir + "/notaplist.txt", dir + "/sub/x.plist", dir + "/x.plist.bak", "/Library/Caches/com.vendor.d.plist", "/private" + dir + "/x.plist"},
		}
	}
	tools := func(dir string) struct{ match, other []string } {
		return struct{ match, other []string }{
			match: []string{dir + "/com.vendor.helper", dir + "/com.vendor.app"},
			other: []string{dir, dir + "/com.vendor.app/inner", "/Library/Caches/com.vendor.app"},
		}
	}
	trees := map[string]struct{ match, other []string }{
		"apps.system-bundle": {
			match: []string{"/Applications/Foo.app", "/Applications/Suite/Bar.app"},
			other: []string{"/Applications", "/Applications/Foo.txt", "/Applications/Suite/Deep/Baz.app", "/Applications/Suite", "/Library/Applications/Foo.app", "/System/Applications/Foo.app"},
		},
		"apps.system-part.daemon":      launch("/Library/LaunchDaemons"),
		"apps.system-leftover.daemon":  launch("/Library/LaunchDaemons"),
		"apps.system-part.agent":       launch("/Library/LaunchAgents"),
		"apps.system-leftover.agent":   launch("/Library/LaunchAgents"),
		"apps.system-part.helper":      tools("/Library/PrivilegedHelperTools"),
		"apps.system-leftover.helper":  tools("/Library/PrivilegedHelperTools"),
		"apps.system-part.support":     tools("/Library/Application Support"),
		"apps.system-leftover.support": tools("/Library/Application Support"),
	}
	if len(trees) != len(c.TiedRootEntries()) {
		t.Fatalf("%d trees for %d entries", len(trees), len(c.TiedRootEntries()))
	}
	for id, tr := range trees {
		e, ok := c.RootEntry(id)
		if !ok {
			t.Fatalf("no entry %s", id)
		}
		hit := func(path string) bool {
			for _, p := range e.Paths {
				if p.Match(splitAbs(path)) {
					return true
				}
			}
			return false
		}
		for _, p := range tr.match {
			if !hit(p) {
				t.Errorf("%s does not match %s", id, p)
			}
		}
		for _, p := range tr.other {
			if hit(p) {
				t.Errorf("%s matches %s", id, p)
			}
		}
	}
}
