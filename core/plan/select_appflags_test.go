//go:build preentest

package plan

import (
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/scanner"
)

func plistFor(id, name string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
		`<key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleName</key><string>` + name + `</string></dict></plist>`
}

func idsOf(its ...scanner.Item) map[string]bool {
	m := map[string]bool{}
	for _, it := range its {
		m[it.ID] = true
	}
	return m
}

func sameSet(got []string, want map[string]bool) bool {
	if len(got) != len(want) {
		return false
	}
	for _, g := range got {
		if !want[g] {
			return false
		}
	}
	return true
}

// Point 2: --app takes the bundle and the default parts of one app, --reset the
// same without the bundle, by name, by id, by file name and by bundle path.
func TestAppAndResetSelectTheDefaultItems(t *testing.T) {
	sess, byRel := selApps(t)
	part := byRel["Library/Application Support/com.acme.foo"]
	var bundle scanner.Item
	for _, it := range sess.Items() {
		if IsBundle(it) {
			bundle = it
		}
	}
	if part.AppKey == "" || bundle.AppKey != part.AppKey || !part.AppDefault {
		t.Fatalf("fixture: part %+v bundle %+v", part, bundle)
	}
	for _, arg := range []string{"Acme Foo", "acme foo", "com.acme.foo", "COM.ACME.FOO", bundle.Path} {
		res := SelectResult(sess, Selection{Apps: []string{arg}})
		if !sameSet(res.IDs, idsOf(part, bundle)) || len(res.Unmatched)+len(res.Ambiguous)+len(res.Refused) != 0 {
			t.Errorf("--app %q: %+v", arg, res)
		}
		res = SelectResult(sess, Selection{Resets: []string{arg}})
		if !sameSet(res.IDs, idsOf(part)) || len(res.Unmatched)+len(res.Ambiguous)+len(res.Refused) != 0 {
			t.Errorf("--reset %q: %+v", arg, res)
		}
	}
	// Both flags, and the except flags, work together.
	res := SelectResult(sess, Selection{Apps: []string{"Acme Foo"}, ExceptNamed: []string{part.ID}})
	if !sameSet(res.IDs, idsOf(bundle)) {
		t.Errorf("except-item: %v", res.IDs)
	}
}

// Point 2: no prefix or contains matching, and a name that fits no app is unmatched.
func TestAppNamesAreExact(t *testing.T) {
	sess, _ := selApps(t)
	for _, arg := range []string{"Acme", "Foo", "com.acme", "com.acme.fo", "Acme Foo.app ", "/Applications/Acme Foo.app", "nothing"} {
		for _, flag := range []string{"app", "reset"} {
			sel := Selection{Apps: []string{arg}}
			if flag == "reset" {
				sel = Selection{Resets: []string{arg}}
			}
			res := SelectResult(sess, sel)
			if len(res.IDs) != 0 || len(res.Unmatched) != 1 || res.Unmatched[0].Kind != flag || res.Unmatched[0].Name != arg {
				t.Errorf("--%s %q: %+v", flag, arg, res)
			}
		}
	}
}

// Point 2: a name or id that fits two bundles selects nothing and lists both
// with their paths; a bundle path names one of them.
func TestAmbiguousAppSelectsNothing(t *testing.T) {
	sess, _ := selAppsWith(t, func(root, home string, write func(string, string)) {
		write(filepath.Join(root, "Sub", "Acme Foo.app", "Contents", "Info.plist"), plistFor("com.acme.foo", "Acme Foo"))
	})
	var bundles []scanner.Item
	for _, it := range sess.Items() {
		if IsBundle(it) {
			bundles = append(bundles, it)
		}
	}
	if len(bundles) != 2 || bundles[0].AppKey == bundles[1].AppKey {
		t.Fatalf("fixture: %d bundles", len(bundles))
	}
	for _, arg := range []string{"Acme Foo", "com.acme.foo"} {
		res := SelectResult(sess, Selection{Apps: []string{arg}})
		if len(res.IDs) != 0 || len(res.Ambiguous) != 1 || len(res.Ambiguous[0].Candidates) != 2 || len(res.Unmatched) != 0 {
			t.Fatalf("--app %q: %+v", arg, res)
		}
		a := res.Ambiguous[0]
		if a.Flag != "app" || a.Name != arg {
			t.Errorf("ambiguity %+v", a)
		}
		var seen []string
		for _, c := range a.Candidates {
			if !strings.HasSuffix(c.Path, "Acme Foo.app") || c.ID != "com.acme.foo" || c.Name != "Acme Foo" {
				t.Errorf("candidate %+v", c)
			}
			seen = append(seen, c.Path)
		}
		if seen[0] == seen[1] {
			t.Errorf("paths %v", seen)
		}
		// A caller that knows only Select still stops.
		if ids, un := Select(sess, Selection{Resets: []string{arg}}); len(ids) != 0 || len(un) != 1 || un[0].Kind != "reset" {
			t.Errorf("Select: %v %v", ids, un)
		}
	}
	// A path names one bundle.
	res := SelectResult(sess, Selection{Resets: []string{bundles[1].Path}})
	if len(res.Ambiguous) != 0 || len(res.Unmatched) != 0 {
		t.Fatalf("by path: %+v", res)
	}
	for _, id := range res.IDs {
		it, _ := sess.Item(id)
		if it.AppKey != bundles[1].AppKey {
			t.Errorf("the path of one bundle took %s of another app", it.Path)
		}
	}
}

// Point 3: the rule of the bundles is refused like the rule of the parts, and
// the leftovers group still takes only the review leftovers.
func TestBundleRuleIsRefused(t *testing.T) {
	sess, _ := selApps(t)
	for _, rule := range []string{RuleBundle, scanner.RulePart} {
		res := SelectResult(sess, Selection{Rules: []string{rule}})
		if len(res.IDs) != 0 || len(res.Refused) != 1 || res.Refused[0].Kind != "rule" || res.Refused[0].Name != rule {
			t.Errorf("--rule %s: %+v", rule, res)
		}
	}
	if _, un := Select(sess, Selection{Rules: []string{RuleBundle}}); len(un) != 1 || un[0].Kind != "rule" {
		t.Errorf("Select: %v", un)
	}
}

// M1: the bundle of an app of a protected kind is never taken by --app, and
// nothing of the app is taken, so the caller can say so. Without the review
// check in appDefault the bundle would be taken.
func TestAppNeverTakesANeverAutoBundle(t *testing.T) {
	sess, _ := selAppsWith(t, func(root, home string, write func(string, string)) {
		write(filepath.Join(root, "Vault.app", "Contents", "Info.plist"), plistFor("com.1password.1password", "Vault"))
	})
	var vault scanner.Item
	for _, it := range sess.Items() {
		if IsBundle(it) && it.App == "com.1password.1password" {
			vault = it
		}
	}
	if vault.ID == "" || vault.Risk != "never-auto" {
		t.Fatalf("fixture: %+v", vault)
	}
	for _, flag := range []string{"app", "reset"} {
		sel := Selection{Apps: []string{"Vault"}}
		if flag == "reset" {
			sel = Selection{Resets: []string{"Vault"}}
		}
		res := SelectResult(sess, sel)
		if len(res.IDs) != 0 || len(res.Uninstalls) != 0 || len(res.ProtectedApps) != 1 || res.ProtectedApps[0] != "Vault" {
			t.Errorf("--%s: %+v", flag, res)
		}
	}
	// It is still named one item at a time.
	if res := SelectResult(sess, Selection{Named: []string{vault.ID}}); len(res.IDs) != 1 {
		t.Errorf("--item: %v", res.IDs)
	}
}

// Only the default items of an app are taken: its bundle (for --app), and its
// parts that are marked as defaults. A part that matches by name only is not.
func TestOnlyDefaultPartsAreTaken(t *testing.T) {
	sess, _ := selAppsWith(t, func(root, home string, write func(string, string)) {
		write(filepath.Join(home, "Library/Caches/com.acme.foo/c"), "cache")
		write(filepath.Join(home, "Library/Application Support/Acme Foo/n"), "by name")
	})
	var nameParts, defParts, bundles int
	for _, it := range sess.Items() {
		if it.AppKey == "" {
			continue
		}
		switch {
		case IsBundle(it):
			bundles++
		case it.Match == "name":
			nameParts++
		case it.AppDefault:
			defParts++
		}
	}
	if nameParts != 1 || defParts != 2 || bundles != 1 {
		t.Fatalf("fixture: name %d default %d bundles %d", nameParts, defParts, bundles)
	}
	for _, sel := range []Selection{{Apps: []string{"Acme Foo"}}, {Resets: []string{"Acme Foo"}}} {
		res := SelectResult(sess, sel)
		want := defParts
		if len(sel.Apps) > 0 {
			want++
		}
		if len(res.IDs) != want {
			t.Errorf("%+v took %d items, want %d", sel, len(res.IDs), want)
		}
		for _, id := range res.IDs {
			it, _ := sess.Item(id)
			if it.Match == "name" || (!IsBundle(it) && !it.AppDefault) || (IsBundle(it) && len(sel.Resets) > 0) {
				t.Errorf("%+v took %s (%s, match %q, default %v)", sel, it.Path, it.Part, it.Match, it.AppDefault)
			}
		}
		if len(sel.Apps) > 0 && len(res.Uninstalls) != 1 {
			t.Errorf("uninstalls %v", res.Uninstalls)
		}
	}
}

// F2a: --app on a bundle the scan shows blocked selects nothing of the app and
// says why; --reset still takes its default data.
func TestAppRefusesABlockedBundle(t *testing.T) {
	sess, _ := selAppsWith(t, func(root, home string, write func(string, string)) {
		write(filepath.Join(root, "Acme Foo.app", "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
	})
	res := SelectResult(sess, Selection{Apps: []string{"Acme Foo"}})
	if len(res.IDs) != 0 || len(res.BlockedApps) != 1 || res.BlockedApps[0].Blocked != scanner.BlockedNeedsAdmin ||
		res.BlockedApps[0].Name != "Acme Foo" || res.BlockedApps[0].Arg != "Acme Foo" {
		t.Fatalf("--app: %+v", res)
	}
	if ids, un := Select(sess, Selection{Apps: []string{"Acme Foo"}}); len(ids) != 0 || len(un) != 1 {
		t.Errorf("Select: %v %v", ids, un)
	}
	res = SelectResult(sess, Selection{Resets: []string{"Acme Foo"}})
	if len(res.IDs) != 1 || len(res.BlockedApps) != 0 {
		t.Errorf("--reset: %+v", res)
	}
}

// F6: one app named by both selectors selects nothing and is reported.
func TestAppAndResetOfOneAppConflict(t *testing.T) {
	sess, _ := selApps(t)
	res := SelectResult(sess, Selection{Apps: []string{"Acme Foo"}, Resets: []string{"com.acme.foo"}})
	if len(res.IDs) != 0 || len(res.Conflicts) != 1 || res.Conflicts[0] != "Acme Foo" {
		t.Errorf("%+v", res)
	}
	if _, un := Select(sess, Selection{Apps: []string{"Acme Foo"}, Resets: []string{"com.acme.foo"}}); len(un) != 1 {
		t.Errorf("Select: %v", un)
	}
}

// F3: an app of the index that is not offered still counts as a fit, whatever
// name of it matches (file name, bundle name, display name or id).
func TestAmbiguityCountsTheWholeIndex(t *testing.T) {
	sess, _ := selAppsWith(t, func(root, home string, write func(string, string)) {
		write(filepath.Join(root, "Bad\x01Name.app", "Contents", "Info.plist"), plistFor("com.acme.other", "Acme Foo"))
	})
	res := SelectResult(sess, Selection{Apps: []string{"acme foo"}})
	if len(res.IDs) != 0 || len(res.Ambiguous) != 1 || len(res.Ambiguous[0].Candidates) != 2 {
		t.Fatalf("%+v", res)
	}
	var offered, not int
	for _, c := range res.Ambiguous[0].Candidates {
		if c.Offered {
			offered++
		} else if c.Why != "" && c.Path != "" {
			not++
		}
	}
	if offered != 1 || not != 1 {
		t.Errorf("candidates %+v", res.Ambiguous[0].Candidates)
	}
	// One fit that is not offered selects nothing and says why.
	res = SelectResult(sess, Selection{Resets: []string{"COM.ACME.OTHER"}})
	if len(res.IDs) != 0 || len(res.NotOffered) != 1 || res.NotOffered[0].App.Why == "" || res.NotOffered[0].Flag != "reset" {
		t.Errorf("%+v", res)
	}
	// The offered app is still chosen by its id, which only it carries.
	if res = SelectResult(sess, Selection{Resets: []string{"com.acme.foo"}}); len(res.IDs) == 0 || len(res.Ambiguous) != 0 {
		t.Errorf("%+v", res)
	}
}

// --app on a bundle that only the Finder can move selects it with its default
// data. It is not blocked; the plan then asks for its own yes.
func TestAppSelectsABundleThatGoesThroughTheFinder(t *testing.T) {
	sess, _ := selAppsWith(t, func(root, home string, write func(string, string)) {
		t.Cleanup(apps.SetWritableForTest(func(string) bool { return false }))
	})
	res := SelectResult(sess, Selection{Apps: []string{"Acme Foo"}})
	if len(res.BlockedApps) != 0 || len(res.Uninstalls) != 1 {
		t.Fatalf("--app: %+v", res)
	}
	var bundle scanner.Item
	for _, id := range res.IDs {
		if it, _ := sess.Item(id); IsBundle(it) {
			bundle = it
		}
	}
	if !bundle.ViaFinder || bundle.AppDefault || bundle.Blocked != "" {
		t.Errorf("bundle %+v", bundle)
	}
	// A whole-group selector never ticks it: it is not a default of anything.
	if res := SelectResult(sess, Selection{None: true}); len(res.IDs) != 0 {
		t.Errorf("nothing asked for, got %v", res.IDs)
	}
}
