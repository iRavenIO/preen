//go:build preentest

package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

func sysPathOf(t *testing.T, logical string) string {
	t.Helper()
	p, err := paths.SystemPath(logical)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// system adds the item of a file of an app under /Library, as the scan makes
// it. A leftover has no app key and names its own id.
func (a *appEnv) system(id, logical, app string, leftover bool) scanner.Item {
	it := scanner.Item{
		ID: id, Path: sysPathOf(a.t, logical), Module: "applications",
		RuleID: scanner.RulePart, Group: scanner.GroupInstalledApps,
		Risk: catalogue.RiskNeverAuto, Remove: catalogue.RemoveTrash,
		Owners: []string{app}, App: app, AppName: app, Part: PartSystem, Match: "id",
		Blocked: scanner.BlockedNeedsAdmin, BlockedBy: "a launch daemon", SizeOnDisk: 4096,
	}
	if leftover {
		it.RuleID, it.Group, it.Match = scanner.RuleLeftover, scanner.GroupLeftovers, ""
	} else {
		it.AppKey = "k-" + app
		it.AppName = "Some App"
	}
	a.items[id] = it
	return it
}

func TestSystemItemIsAlwaysRefusedWithTheCommand(t *testing.T) {
	a := newAppEnv(t)
	d := a.system("d", "/Library/LaunchDaemons/com.gone.tool.plist", "com.gone.tool", true)
	s := a.system("s", "/Library/Application Support/com.gone.tool", "com.gone.tool", true)
	pl := a.plan([]string{"d", "s"}, "d", "s")
	if len(pl.Accepted) != 0 || len(pl.Rejected) != 2 {
		t.Fatalf("accepted %v rejected %v", pl.Accepted, pl.Rejected)
	}
	for _, r := range pl.Rejected {
		if r.Reason != ReasonNeedsAdmin {
			t.Errorf("%s: reason %q", r.ItemID, r.Reason)
		}
	}
	got := pl.Rejected[0].Detail
	for _, w := range []string{
		"sudo preen root stop-daemon com.gone.tool com.gone.tool",
		"sudo preen root remove-system-file com.gone.tool " + d.Path,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("detail %q lacks %q", got, w)
		}
	}
	if i, j := strings.Index(got, "stop-daemon"), strings.Index(got, "remove-system-file"); i < 0 || i > j {
		t.Errorf("stop-daemon must come first: %q", got)
	}
	// A path with a space is quoted.
	if want := "sudo preen root remove-system-file com.gone.tool '" + s.Path + "'"; !strings.Contains(pl.Rejected[1].Detail, want) {
		t.Errorf("detail %q lacks %q", pl.Rejected[1].Detail, want)
	}
	if strings.Contains(pl.Rejected[1].Detail, "stop-daemon") {
		t.Errorf("a support folder has no daemon to stop: %q", pl.Rejected[1].Detail)
	}
	if len(a.knownCalls) != 0 || len(a.insideCalls) != 0 {
		t.Errorf("the refusal comes first: AppKnown %v, RunningInside %v", a.knownCalls, a.insideCalls)
	}
}

func TestSystemItemOfAnInstalledAppSaysItGoesAfterUninstall(t *testing.T) {
	a := newAppEnv(t)
	a.system("h", "/Library/PrivilegedHelperTools/com.some.app.helper", "com.some.app", false)
	pl := a.plan([]string{"h"}, "h")
	if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonNeedsAdmin {
		t.Fatalf("plan %+v", pl)
	}
	d := pl.Rejected[0].Detail
	if !strings.Contains(d, "goes after the app is uninstalled") || !strings.Contains(d, "Some App") ||
		!strings.Contains(d, "sudo preen root remove-system-file com.some.app ") {
		t.Errorf("detail %q", d)
	}
}

func TestSystemItemIsRefusedEvenIfOtherwiseAcceptable(t *testing.T) {
	a := newAppEnv(t)
	for _, c := range []struct {
		name string
		edit func(*scanner.Item)
	}{
		{"confirmed and quiet", func(*scanner.Item) {}},
		{"partial", func(it *scanner.Item) { it.Partial = true }},
		{"review risk", func(it *scanner.Item) { it.Risk = catalogue.RiskReview }},
	} {
		it := a.system("x", "/Library/Application Support/com.gone.tool", "com.gone.tool", true)
		c.edit(&it)
		a.put(it)
		pl := a.plan([]string{"x"}, "x")
		if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonNeedsAdmin {
			t.Errorf("%s: %+v", c.name, pl)
		}
	}
}

func TestKindGuardOfTheSystemPart(t *testing.T) {
	a := newAppEnv(t)
	good := a.system("g", "/Library/LaunchAgents/com.gone.tool.plist", "com.gone.tool", true)
	if why := KindGuard(good); why != "" {
		t.Fatalf("a good item is refused: %s", why)
	}
	home := filepath.Join(a.home, "Library", "Application Support", "com.gone.tool")
	cases := []struct {
		name string
		edit func(*scanner.Item)
	}{
		{"another rule", func(it *scanner.Item) { it.RuleID = "t.other" }},
		{"the bundle rule", func(it *scanner.Item) { it.RuleID = RuleBundle }},
		{"another module", func(it *scanner.Item) { it.Module = "cleanup" }},
		{"inside the home", func(it *scanner.Item) { it.Path = home }},
		{"deeper than one entry", func(it *scanner.Item) { it.Path = sysPathOf(t, "/Library/Application Support/com.gone.tool/x") }},
		{"the folder itself", func(it *scanner.Item) { it.Path = sysPathOf(t, "/Library/LaunchAgents") }},
		{"another folder of /Library", func(it *scanner.Item) { it.Path = sysPathOf(t, "/Library/Caches/com.gone.tool") }},
		{"the real folder, not the fake one", func(it *scanner.Item) { it.Path = "/Library/LaunchAgents/com.gone.tool.plist" }},
		{"not clean", func(it *scanner.Item) { it.Path = sysPathOf(t, "/Library/LaunchAgents") + "/../LaunchAgents/x.plist" }},
		{"relative", func(it *scanner.Item) { it.Path = "com.gone.tool.plist" }},
		{"empty", func(it *scanner.Item) { it.Path = "" }},
	}
	for _, c := range cases {
		it := good
		c.edit(&it)
		if KindGuard(it) == "" {
			t.Errorf("%s: not refused by KindGuard", c.name)
		}
		a.put(it)
		pl := a.plan([]string{"g"}, "g")
		if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonPolicy {
			t.Errorf("%s: plan %+v", c.name, pl)
		}
	}
}

// The selectors that take an app, its data or the leftovers never take a
// system file; only its id or its exact path names it, and the plan refuses it.
func TestSelectorsNeverTakeASystemItem(t *testing.T) {
	sess, _ := selAppsWith(t, func(_, _ string, write func(string, string)) {
		write(sysPathOf(t, "/Library/Application Support/com.acme.foo/x"), "data")
		write(sysPathOf(t, "/Library/PrivilegedHelperTools/com.acme.foo.helper"), "bin")
		write(sysPathOf(t, "/Library/Application Support/com.gone.three.app/x"), "data")
		quiet := time.Now().Add(-60 * 24 * time.Hour)
		for _, p := range []string{sysPathOf(t, "/Library/Application Support/com.gone.three.app/x"), sysPathOf(t, "/Library/Application Support/com.gone.three.app")} {
			if err := os.Chtimes(p, quiet, quiet); err != nil {
				t.Fatal(err)
			}
		}
		write(sysPathOf(t, "/Library/LaunchDaemons/com.gone.three.app.plist"),
			`<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>com.gone.three.app</string></dict></plist>`)
	})
	system := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		if it.Part == PartSystem {
			system[it.ID] = it
		}
	}
	if len(system) != 4 {
		t.Fatalf("%d system items", len(system))
	}
	for _, sel := range []Selection{
		{Apps: []string{"Acme Foo"}},
		{Resets: []string{"Acme Foo"}},
		{Apps: []string{"com.acme.foo"}},
		{Groups: []string{scanner.GroupLeftovers}},
		{Rules: []string{scanner.RuleLeftover}},
	} {
		res := SelectResult(sess, sel)
		for _, id := range res.IDs {
			if _, bad := system[id]; bad {
				t.Errorf("%+v took the system item %s", sel, system[id].Path)
			}
		}
	}
	// --app takes the bundle and the default parts, so the selection is not empty.
	if res := SelectResult(sess, Selection{Apps: []string{"Acme Foo"}}); len(res.IDs) < 2 {
		t.Errorf("--app took %v", res.IDs)
	}
	// Named by its id, it is selected and the plan refuses it.
	for id, it := range system {
		res := SelectResult(sess, Selection{Named: []string{id}})
		if len(res.IDs) != 1 || res.IDs[0] != id {
			t.Errorf("--item %s took %v", it.Path, res.IDs)
		}
		if it.AppDefault || it.Preselected {
			t.Errorf("%s: app_default %v preselected %v", it.Path, it.AppDefault, it.Preselected)
		}
	}
}
