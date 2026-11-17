package scanner

import (
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
)

// The system root is "/" in a release build and a folder below a temporary one
// in a test build. These tests run the path logic with both, on strings only:
// no file is read. They exist because every fixture lives below a temporary
// root, which once hid the mistake of cutting "//" from a path.
func TestCutRootWithTheRealAndAFakeRoot(t *testing.T) {
	for _, c := range []struct {
		root, phys string
		want       []string
		ok         bool
	}{
		{"/", "/Applications/Foo.app", []string{"Applications", "Foo.app"}, true},
		{"/", "/Applications/Suite/Bar.app", []string{"Applications", "Suite", "Bar.app"}, true},
		{"/", "/", nil, false},
		{"/", "relative/path", nil, false},
		{"/tmp/x", "/tmp/x/Applications/Foo.app", []string{"Applications", "Foo.app"}, true},
		{"/tmp/x", "/tmp/x", nil, false},
		{"/tmp/x", "/tmp/xy/Applications/Foo.app", nil, false},
		{"/tmp/x", "/Applications/Foo.app", nil, false},
	} {
		got, ok := cutRoot(c.root, c.phys)
		if ok != c.ok || len(got) != len(c.want) {
			t.Errorf("cutRoot(%q, %q) = %v, %v", c.root, c.phys, got, ok)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("cutRoot(%q, %q) = %v", c.root, c.phys, got)
			}
		}
	}
}

func bundleEntry(t *testing.T) catalogue.Entry {
	t.Helper()
	var ps []catalogue.Pattern
	for _, s := range []string{"/Applications/*.app", "/Applications/*/*.app"} {
		p, err := catalogue.ParseRoot(s)
		if err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
	return catalogue.Entry{ID: "apps.system-bundle", Tie: catalogue.TieAppBundle, Paths: ps}
}

// With the root "/", an app of /Applications is found by its place, one or two
// levels down, and nothing else is.
func TestBundleCompsWithTheRealRoot(t *testing.T) {
	e := bundleEntry(t)
	for _, root := range []string{"/", "/tmp/x"} {
		r := &rootRun{root: root}
		pre := ""
		if root != "/" {
			pre = root
		}
		ok := func(a apps.App) bool { _, ok := r.bundleComps(a, e); return ok }
		app := func(rootName, rel string) apps.App {
			return apps.App{RootName: rootName, Path: pre + rel}
		}
		if !ok(app(apps.RootApplications, "/Applications/Foo.app")) {
			t.Errorf("%q: /Applications/Foo.app is refused", root)
		}
		if !ok(app(apps.RootApplications, "/Applications/Suite/Bar.app")) {
			t.Errorf("%q: /Applications/Suite/Bar.app is refused", root)
		}
		if !ok(app(apps.RootUtilities, "/Applications/Utilities/Tool.app")) {
			t.Errorf("%q: /Applications/Utilities/Tool.app is refused", root)
		}
		if ok(app(apps.RootApplications, "/Applications/Suite/Deep/Baz.app")) {
			t.Errorf("%q: three levels down is accepted", root)
		}
		if ok(app(apps.RootHomeApplications, "/Users/p/Applications/Home.app")) {
			t.Errorf("%q: an app of the home is accepted", root)
		}
		sys := app(apps.RootSystemApps, "/System/Applications/Calc.app")
		sys.System = true
		if ok(sys) {
			t.Errorf("%q: a system app is accepted", root)
		}
		link := apps.App{RootName: apps.RootApplications, FromLink: true, LinkPath: pre + "/Applications/Safari.app",
			Path: pre + "/System/Cryptexes/App/System/Applications/Safari.app"}
		if comps, ok := r.bundleComps(link, e); !ok || comps[len(comps)-1] != "Safari.app" {
			t.Errorf("%q: a link is listed by its own name: %v %v", root, comps, ok)
		}
	}
}

func TestMatchBundleDepthAndForm(t *testing.T) {
	e := bundleEntry(t)
	for comps, want := range map[string]bool{
		"Applications/Foo.app":          true,
		"Applications/Suite/Bar.app":    true,
		"Applications/Foo.txt":          false,
		"Applications/Suite/Deep/B.app": false,
		"Applications":                  false,
		"Library/Foo.app":               false,
	} {
		var parts []string
		start := 0
		for i := 0; i <= len(comps); i++ {
			if i == len(comps) || comps[i] == '/' {
				parts = append(parts, comps[start:i])
				start = i + 1
			}
		}
		if _, ok := matchBundle(parts, e); ok != want {
			t.Errorf("%s: %v, want %v", comps, ok, want)
		}
	}
}
