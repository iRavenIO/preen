package catalogue

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const foundHead = `- id: x.found
  module: dev
  group: g
  title: T
`

func loadFound(t *testing.T, body string) (*Catalogue, error) {
	t.Helper()
	return loadWith(foundHead+body, readFile(t, "good-tools.yaml"))
}

func TestFoundEntryLoads(t *testing.T) {
	c, err := loadFound(t, `  found_in_roots:
    names: [node_modules, .Cache]
    beside: [package.json, "*.xcodeproj"]
  risk: safe
  remove: delete
`)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := c.Entry("x.found")
	if e.Found == nil || len(e.Paths) != 0 || e.List != nil {
		t.Fatalf("entry %+v", e)
	}
	if !e.Found.MatchName("node_modules") || e.Found.MatchName("NODE_MODULES") || e.Found.MatchName("Node_Modules") || e.Found.MatchName("node_modules2") {
		t.Error("MatchName")
	}
	if !e.Found.MatchMarker("App.xcodeproj") || !e.Found.MatchMarker("Package.json") ||
		e.Found.MatchMarker(".xcodeproj") || e.Found.MatchMarker("x.xcodeproj.bak") {
		t.Error("MatchMarker")
	}
	// The copy handed out does not share the lists.
	e.Found.Names[0] = "changed"
	if e2, _ := c.Entry("x.found"); e2.Found.Names[0] != "node_modules" {
		t.Error("Entry shares the Found lists")
	}
	if got := c.Entries()[0].Found.Beside; !reflect.DeepEqual(got, []string{"package.json", "*.xcodeproj"}) {
		t.Errorf("beside %v", got)
	}
}

func TestFoundInsideLoads(t *testing.T) {
	c, err := loadFound(t, `  found_in_roots:
    names: [.venv, venv]
    inside: pyvenv.cfg
  risk: safe
  remove: delete
`)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Entry("x.found"); e.Found.Inside != "pyvenv.cfg" || len(e.Found.Beside) != 0 {
		t.Errorf("entry %+v", e.Found)
	}
}

func TestFoundRefusals(t *testing.T) {
	good := "  risk: safe\n  remove: delete\n"
	cases := map[string]string{
		"no names":           "  found_in_roots:\n    names: []\n    beside: [a]\n" + good,
		"slash in name":      "  found_in_roots:\n    names: [a/b]\n    beside: [a]\n" + good,
		"star in name":       "  found_in_roots:\n    names: [\"a*\"]\n    beside: [a]\n" + good,
		"dot name":           "  found_in_roots:\n    names: [\"..\"]\n    beside: [a]\n" + good,
		"empty name":         "  found_in_roots:\n    names: [\"\"]\n    beside: [a]\n" + good,
		"space in name":      "  found_in_roots:\n    names: [\"a b\"]\n    beside: [a]\n" + good,
		"duplicate name":     "  found_in_roots:\n    names: [a, A]\n    beside: [a]\n" + good,
		"no marker":          "  found_in_roots:\n    names: [a]\n" + good,
		"both markers":       "  found_in_roots:\n    names: [a]\n    beside: [b]\n    inside: c\n" + good,
		"marker slash":       "  found_in_roots:\n    names: [a]\n    beside: [b/c]\n" + good,
		"marker mid star":    "  found_in_roots:\n    names: [a]\n    beside: [\"b*.x\"]\n" + good,
		"marker two stars":   "  found_in_roots:\n    names: [a]\n    beside: [\"*.x*\"]\n" + good,
		"marker bare star":   "  found_in_roots:\n    names: [a]\n    beside: [\"*\"]\n" + good,
		"marker star no dot": "  found_in_roots:\n    names: [a]\n    beside: [\"*xcodeproj\"]\n" + good,
		"marker duplicate":   "  found_in_roots:\n    names: [a]\n    beside: [b, B]\n" + good,
		"inside star":        "  found_in_roots:\n    names: [a]\n    inside: \"*.cfg\"\n" + good,
		"inside slash":       "  found_in_roots:\n    names: [a]\n    inside: b/c\n" + good,
		"review risk":        "  found_in_roots:\n    names: [a]\n    beside: [b]\n  risk: review\n  remove: delete\n",
		"trash":              "  found_in_roots:\n    names: [a]\n    beside: [b]\n  risk: safe\n  remove: trash\n",
		"with paths":         "  paths: [\"~/x/y\"]\n  found_in_roots:\n    names: [a]\n    beside: [b]\n" + good,
		"with owners":        "  owners: [com.example.app]\n  found_in_roots:\n    names: [a]\n    beside: [b]\n" + good,
		"with min age":       "  min_age_days: 3\n  found_in_roots:\n    names: [a]\n    beside: [b]\n" + good,
		"with preselect":     "  preselect: false\n  found_in_roots:\n    names: [a]\n    beside: [b]\n" + good,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			c, err := loadFound(t, body)
			if c != nil || !errors.Is(err, ErrField) {
				t.Fatalf("got %v, %v; want ErrField and no catalogue", c, err)
			}
			if !strings.Contains(err.Error(), "x.found") {
				t.Errorf("error %v does not name the entry", err)
			}
		})
	}
	// An entry with no source at all is still refused.
	if c, err := loadFound(t, good); c != nil || !errors.Is(err, ErrField) {
		t.Errorf("no source: %v, %v", c, err)
	}
	// A command entry may not carry found_in_roots.
	if c, err := loadFound(t, "  found_in_roots:\n    names: [a]\n    beside: [b]\n  risk: safe\n  remove: command\n  tool: t\n  args: [clean]\n"); c != nil || !errors.Is(err, ErrField) {
		t.Errorf("command: %v, %v", c, err)
	}
}

func TestBuiltinBuildFolders(t *testing.T) {
	c := builtin(t)
	want := map[string]struct {
		names  []string
		beside []string
		inside string
	}{
		"developer.build.node-modules": {[]string{"node_modules"}, []string{"package.json"}, ""},
		"developer.build.cargo-target": {[]string{"target"}, []string{"Cargo.toml"}, ""},
		"developer.build.python-venv":  {[]string{".venv", "venv"}, nil, "pyvenv.cfg"},
		"developer.build.swift-build":  {[]string{".build"}, []string{"Package.swift"}, ""},
		"developer.build.gradle":       {[]string{"build", ".gradle"}, []string{"build.gradle", "build.gradle.kts"}, ""},
		"developer.build.web-caches":   {[]string{".next", ".nuxt", ".turbo", ".parcel-cache"}, []string{"package.json"}, ""},
		"developer.build.derived-data": {[]string{"DerivedData"}, []string{"*.xcodeproj", "*.xcworkspace"}, ""},
	}
	n := 0
	for _, e := range c.Module("developer") {
		if e.Group != "project-build-folders" {
			if e.Found != nil {
				t.Errorf("%s: found_in_roots outside the build folder group", e.ID)
			}
			continue
		}
		n++
		w, ok := want[e.ID]
		if !ok {
			t.Errorf("unexpected entry %s", e.ID)
			continue
		}
		if e.Found == nil || !reflect.DeepEqual(e.Found.Names, w.names) || !reflect.DeepEqual(e.Found.Beside, w.beside) || e.Found.Inside != w.inside {
			t.Errorf("%s: %+v", e.ID, e.Found)
		}
		if e.Risk != RiskSafe || e.Remove != RemoveDelete || len(e.Paths) != 0 || e.List != nil {
			t.Errorf("%s: %+v", e.ID, e)
		}
	}
	if n != len(want) {
		t.Errorf("%d entries, want %d", n, len(want))
	}
	if g, ok := c.Group("project-build-folders"); !ok || g.Module != "developer" || g.Title == "" {
		t.Errorf("group %+v, %v", g, ok)
	}
}

func TestFoundPathOK(t *testing.T) {
	ok := [][]string{
		{"Sites", "web", "node_modules"},
		{"node_modules"},
		{"Documents", "p", "target"},
		{"Sites", "x", ".venv"},
		{"Sites", "build", "build"},
	}
	for _, p := range ok {
		if !FoundPathOK(p) {
			t.Errorf("%v refused", p)
		}
	}
	bad := [][]string{
		nil,
		{},
		{"Library", "x", "node_modules"},
		{"library", "x", "node_modules"},
		{"Applications", "x", "node_modules"},
		{".nvm", "versions", "node_modules"},
		{"Applications", "Ed.app", "Contents", "Resources", "app", "node_modules"},
		{"Sites", "Ed.APP", "Contents", "node_modules"},
		{"Sites", "x.framework", "node_modules"},
		{"Sites", "x.bundle", "build"},
		{"Sites", "x.plugin", "build"},
		{"Sites", "x.appex", "build"},
		{"Sites", "x.xpc", "build"},
		{"Sites", "x.kext", "build"},
		{"Sites", "x.prefPane", "build"},
		{"Sites", "lib", "node_modules", "npm", "node_modules"},
		{"Sites", "Node_Modules", "a", "target"},
		{"Sites", "..", "Library", "x"},
		{"Sites", ".", "x"},
		{"Sites", "", "x"},
		{"Sites", "a/b", "x"},
	}
	for _, p := range bad {
		if FoundPathOK(p) {
			t.Errorf("%v accepted", p)
		}
	}
}

func TestFoundModules(t *testing.T) {
	got := FoundModules()
	if !got["developer"] || got["cleanup"] || len(got) != 1 {
		t.Errorf("found modules = %v", got)
	}
	got["cleanup"] = true // a copy
	if FoundModules()["cleanup"] {
		t.Error("FoundModules hands out its own map")
	}
}

func TestFoundRootOK(t *testing.T) {
	if !FoundRootOK([]string{"Sites"}) || !FoundRootOK([]string{"Sites", "web"}) {
		t.Error("a plain folder refused")
	}
	for _, p := range [][]string{nil, {"Sites", "node_modules"}, {"Sites", "Node_Modules"}, {"Library"}, {".nvm"}, {"Applications"}, {"a.app"}} {
		if FoundRootOK(p) {
			t.Errorf("%v accepted", p)
		}
	}
}
