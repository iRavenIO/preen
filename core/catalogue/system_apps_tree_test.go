//go:build preentest

package catalogue

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
)

// On a fake system root: for each tied entry, a tree with items that should be
// offered and items that should not. An item is offered when a pattern of the
// entry matches it and the root checker lets the engine act on it, so the
// protected rows, links, hard links and other forms all stay out. The
// patterns name the place; the ties (code) narrow it further in the scanner.
func TestTiedEntriesOnAFakeSystemRoot(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(paths.SetSystemRootForTest(root))
	mk := func(logical string, dir bool) {
		t.Helper()
		p := filepath.Join(root, logical)
		if dir {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			return
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(logical, target string) {
		t.Helper()
		p := filepath.Join(root, logical)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	hard := func(logical string) {
		t.Helper()
		mk("/elsewhere/target", false)
		p := filepath.Join(root, logical)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(filepath.Join(root, "elsewhere/target"), p); err != nil {
			t.Fatal(err)
		}
	}
	// Applications.
	mk("/Applications/Foo.app/Contents/Info.plist", false)
	mk("/Applications/Suite/Bar.app/Contents/Info.plist", false)
	mk("/Applications/Suite/Deep/Baz.app/Contents/Info.plist", false)
	mk("/Applications/Foo.txt", false)
	mk("/Applications/Preen.app/Contents/Info.plist", false)
	link("/Applications/Linked.app", "Foo.app")
	link("/Applications/Safari.app", "../System/Cryptexes/App/System/Applications/Safari.app")
	// Launch items.
	for _, d := range []string{"LaunchDaemons", "LaunchAgents"} {
		base := "/Library/" + d
		mk(base+"/com.vendor.item.plist", false)
		mk(base+"/com.apple.item.plist", false)
		mk(base+"/notaplist.txt", false)
		mk(base+"/sub/x.plist", false)
		hard(base + "/com.vendor.hard.plist")
		link(base+"/com.vendor.link.plist", "com.vendor.item.plist")
	}
	// Helper tools and support folders.
	for _, d := range []string{"PrivilegedHelperTools", "Application Support"} {
		base := "/Library/" + d
		mk(base+"/com.vendor.item", d == "Application Support")
		mk(base+"/com.apple.item", false)
		mk(base+"/Apple", true)
		mk(base+"/Vendor", true)
		mk(base+"/helper", false)
		if d == "Application Support" {
			mk(base+"/dev.koushamad.preen.thing", false)
		}
		hard(base + "/com.vendor.hard")
		link(base+"/com.vendor.link", "com.vendor.item")
	}
	mk("/Library/Application Support/com.apple.TCC/TCC.db", false)

	checker, err := paths.NewRootCheckerWith(func(string) (bool, error) { return false, nil })
	if err != nil {
		t.Fatal(err)
	}
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"apps.system-bundle":           {"/Applications/Foo.app", "/Applications/Suite/Bar.app"},
		"apps.system-part.daemon":      {"/Library/LaunchDaemons/com.vendor.item.plist"},
		"apps.system-leftover.daemon":  {"/Library/LaunchDaemons/com.vendor.item.plist"},
		"apps.system-part.agent":       {"/Library/LaunchAgents/com.vendor.item.plist"},
		"apps.system-leftover.agent":   {"/Library/LaunchAgents/com.vendor.item.plist"},
		"apps.system-part.helper":      {"/Library/PrivilegedHelperTools/com.vendor.item"},
		"apps.system-leftover.helper":  {"/Library/PrivilegedHelperTools/com.vendor.item"},
		"apps.system-part.support":     {"/Library/Application Support/com.vendor.item"},
		"apps.system-leftover.support": {"/Library/Application Support/com.vendor.item"},
	}
	if len(want) != len(c.TiedRootEntries()) {
		t.Fatalf("%d trees for %d entries", len(want), len(c.TiedRootEntries()))
	}
	for id, w := range want {
		e, ok := c.RootEntry(id)
		if !ok {
			t.Fatalf("no entry %s", id)
		}
		var got []string
		for _, cand := range candidates(t, root, e) {
			hit := false
			for _, p := range e.Paths {
				if p.Match(splitAbs(cand)) {
					hit = true
				}
			}
			if hit && checker.CheckAct(cand).Allowed {
				got = append(got, cand)
			}
		}
		sort.Strings(got)
		if strings.Join(got, "|") != strings.Join(w, "|") {
			t.Errorf("%s offers %v, want %v", id, got, w)
		}
	}
}

// candidates lists what lies one or two levels below the entry's place, as the
// logical paths a scan would meet.
func candidates(t *testing.T, root string, e Entry) []string {
	t.Helper()
	places := map[string]bool{}
	for _, p := range e.Paths {
		comps := splitAbs(p.String())
		places["/"+strings.Join(comps[:len(comps)-1], "/")] = true
		if len(comps) > 2 && comps[0] == "Applications" {
			places["/Applications"] = true
		}
	}
	var out []string
	var list func(dir string, depth int)
	list = func(dir string, depth int) {
		ents, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			return
		}
		for _, d := range ents {
			p := dir + "/" + d.Name()
			out = append(out, p)
			if depth < 2 && d.IsDir() && e.Tie == TieAppBundle && !strings.HasSuffix(d.Name(), ".app") {
				list(p, depth+1)
			}
		}
	}
	for pl := range places {
		if pl == "/Applications/*" {
			continue
		}
		list(pl, 1)
	}
	return out
}
