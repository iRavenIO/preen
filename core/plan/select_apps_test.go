//go:build preentest

package plan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

const selPlist = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
	`<key>CFBundleIdentifier</key><string>com.acme.foo</string><key>CFBundleName</key><string>Acme Foo</string></dict></plist>`

// selApps scans the applications module of a fake home with a fake system root:
// one installed app with a part, and three leftovers, one of them never-auto
// (a password manager's). Nothing asks the real Launch Services, Spotlight or
// process list.
func selApps(t *testing.T) (*scanner.Session, map[string]scanner.Item) {
	t.Helper()
	return selAppsWith(t, nil)
}

// selAppsWith is selApps with more files made before the scan: extra gets the
// app root, the home and a writer.
func selAppsWith(t *testing.T, extra func(root, home string, write func(path, content string))) (*scanner.Session, map[string]scanner.Item) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	t.Cleanup(apps.SetLaunchServicesForTest(nil))
	t.Cleanup(apps.SetLastOpenedForTest(nil))
	t.Cleanup(apps.SetRunningIDsForTest(nil))
	t.Cleanup(apps.SetWritableForTest(nil))
	rs, err := apps.Roots()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if err := os.MkdirAll(r.Path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := apps.AppRoot()
	if err != nil {
		t.Fatal(err)
	}
	write := func(p, c string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "Acme Foo.app", "Contents", "Info.plist"), selPlist)
	write(filepath.Join(home, "Library/Application Support/com.acme.foo/x"), "data")
	old := time.Now().Add(-60 * 24 * time.Hour)
	for _, id := range []string{"com.gone.one.app", "com.gone.two.app", "com.1password.1password"} {
		write(filepath.Join(home, "Library/Application Support", id, "x"), "data")
		write(filepath.Join(home, "Library/Application Scripts", id, "x"), "data")
		for _, p := range []string{
			filepath.Join(home, "Library/Application Support", id, "x"), filepath.Join(home, "Library/Application Support", id),
			filepath.Join(home, "Library/Application Scripts", id, "x"), filepath.Join(home, "Library/Application Scripts", id),
		} {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if extra != nil {
		extra(root, home, write)
	}
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	sc := &scanner.Scanner{Catalogue: cat, Now: time.Now, Apps: apps.Build,
		Owners: func() (scanner.OwnerCheck, error) {
			return scanner.OwnerCheck{Running: func([]string) (bool, string, error) { return false, "", nil }}, nil
		}}
	sess, err := sc.Scan(context.Background(), []string{"applications"}, nil)
	if err != nil || sess.State() != scanner.Finished {
		t.Fatalf("scan: %v %v", err, sess.State())
	}
	byRel := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		rel, _ := filepath.Rel(home, it.Path)
		byRel[rel] = it
	}
	return sess, byRel
}

// B5: the selectors that would take every installed app take nothing, and are
// reported in a field of their own.
func TestWholeModuleSelectorsTakeNoInstalledApps(t *testing.T) {
	sess, items := selApps(t)
	part := items["Library/Application Support/com.acme.foo"]
	if part.Group != scanner.GroupInstalledApps || part.ID == "" {
		t.Fatalf("fixture: %+v", part)
	}
	for _, sel := range []Selection{
		{All: true},
		{Groups: []string{scanner.GroupInstalledApps}},
		{None: true, Groups: []string{scanner.GroupInstalledApps}},
		{Rules: []string{scanner.RulePart}},
	} {
		res := SelectResult(sess, sel)
		for _, id := range res.IDs {
			if id == part.ID {
				t.Errorf("%+v selected the part of an installed app", sel)
			}
		}
		if len(res.Refused) != 1 || res.Refused[0].Reason != RefusedInstalledApps {
			t.Errorf("%+v: refused %v", sel, res.Refused)
		}
		if len(res.Unmatched) != 0 {
			t.Errorf("%+v: a refused selector is not unmatched: %v", sel, res.Unmatched)
		}
	}
	res := SelectResult(sess, Selection{All: true, Groups: []string{scanner.GroupInstalledApps}, Rules: []string{scanner.RulePart}})
	if len(res.Refused) != 3 {
		t.Errorf("all three refused: %v", res.Refused)
	}
	if res.Refused[0].Kind != "all" || res.Refused[1].Kind != "group" || res.Refused[2].Kind != "rule" {
		t.Errorf("kinds %v", res.Refused)
	}
	// --all takes none of the leftovers either: there is no whole-module selector.
	if len(SelectResult(sess, Selection{All: true}).IDs) != 0 {
		t.Errorf("All selected %v", SelectResult(sess, Selection{All: true}).IDs)
	}
	// The old entry point reports the refusal as unmatched, so its callers stop.
	ids, un := Select(sess, Selection{All: true})
	if len(ids) != 0 || len(un) != 1 || un[0].Kind != "all" {
		t.Errorf("Select: ids %v unmatched %v", ids, un)
	}
	_, un = Select(sess, Selection{Groups: []string{scanner.GroupInstalledApps}})
	if len(un) != 1 || un[0].Kind != "group" || un[0].Name != scanner.GroupInstalledApps {
		t.Errorf("Select group: %v", un)
	}
}

// An excepted group is no refusal, and a group that does not exist is still
// unmatched, not refused.
func TestRefusalsAreNotUnmatchedNames(t *testing.T) {
	sess, _ := selApps(t)
	res := SelectResult(sess, Selection{None: true, ExceptGroups: []string{scanner.GroupInstalledApps}, Groups: []string{"nosuchgroup"}})
	if len(res.Refused) != 0 || len(res.Unmatched) != 1 || res.Unmatched[0].Name != "nosuchgroup" {
		t.Errorf("refused %v unmatched %v", res.Refused, res.Unmatched)
	}
}

// B5: the leftovers group stays selectable, review leftovers only; a never-auto
// leftover is taken by its id or path alone.
func TestLeftoversGroupTakesReviewLeftovers(t *testing.T) {
	sess, items := selApps(t)
	one := items["Library/Application Support/com.gone.one.app"]
	two := items["Library/Application Support/com.gone.two.app"]
	pw := items["Library/Application Support/com.1password.1password"]
	if one.Group != scanner.GroupLeftovers || two.Group != scanner.GroupLeftovers || pw.Risk != catalogue.RiskNeverAuto {
		t.Fatalf("fixture: %+v %+v %+v", one, two, pw)
	}
	res := SelectResult(sess, Selection{None: true, Groups: []string{scanner.GroupLeftovers}})
	if len(res.Refused) != 0 || len(res.Unmatched) != 0 {
		t.Errorf("refused %v unmatched %v", res.Refused, res.Unmatched)
	}
	got := map[string]bool{}
	for _, id := range res.IDs {
		got[id] = true
	}
	for _, it := range sess.Items() {
		want := it.Group == scanner.GroupLeftovers && it.Risk == catalogue.RiskReview
		if got[it.ID] != want {
			t.Errorf("%s (%s, %s): selected %v, want %v", it.Path, it.Group, it.Risk, got[it.ID], want)
		}
	}
	if !got[one.ID] || !got[two.ID] || got[pw.ID] {
		t.Errorf("selected %v", res.IDs)
	}
	// The rule of the leftovers is the same thing.
	res = SelectResult(sess, Selection{None: true, Rules: []string{scanner.RuleLeftover}})
	if len(res.Refused) != 0 || !reflect.DeepEqual(res.IDs, SelectResult(sess, Selection{None: true, Groups: []string{scanner.GroupLeftovers}}).IDs) {
		t.Errorf("rule: ids %v refused %v", res.IDs, res.Refused)
	}
	// Named, by id and by exact path, whatever the risk.
	res = SelectResult(sess, Selection{None: true, Named: []string{pw.ID, one.Path}})
	if !reflect.DeepEqual(res.IDs, []string{one.ID, pw.ID}) && !reflect.DeepEqual(res.IDs, []string{pw.ID, one.ID}) {
		t.Errorf("named: %v", res.IDs)
	}
	// An except wins over the group.
	res = SelectResult(sess, Selection{None: true, Groups: []string{scanner.GroupLeftovers}, ExceptNamed: []string{one.ID}})
	var hasOne, hasTwo bool
	for _, id := range res.IDs {
		hasOne = hasOne || id == one.ID
		hasTwo = hasTwo || id == two.ID
	}
	if hasOne || !hasTwo {
		t.Errorf("except: %v", res.IDs)
	}
}

// B5: one app's parts are selected by id, one by one.
func TestInstalledAppPartsAreSelectedByName(t *testing.T) {
	sess, items := selApps(t)
	part := items["Library/Application Support/com.acme.foo"]
	res := SelectResult(sess, Selection{None: true, Named: []string{part.ID}})
	if !reflect.DeepEqual(res.IDs, []string{part.ID}) || len(res.Refused) != 0 {
		t.Errorf("ids %v refused %v", res.IDs, res.Refused)
	}
	// The default selection takes nothing of the module either.
	res = SelectResult(sess, Selection{})
	if len(res.IDs) != 0 {
		t.Errorf("default selection took %v", res.IDs)
	}
}

// Other modules keep their selection: All still takes them, and a session of
// another module has no refusal.
func TestSelectionOfOtherModulesIsUnchanged(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b"})
	res := SelectResult(e.sess, Selection{All: true})
	if len(res.Refused) != 0 || !reflect.DeepEqual(res.IDs, e.ids("a", "b")) {
		t.Errorf("ids %v refused %v", res.IDs, res.Refused)
	}
}
