//go:build preentest

package catalogue

import (
	"errors"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/paths"
)

func TestDefaultLoadsAppTables(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, m := range c.AllModules() {
		if m.ID != "applications" {
			continue
		}
		found = true
		if !m.Ready || !c.ModuleReady("applications") {
			t.Error("applications is not ready")
		}
		if len(m.Groups) != 2 || m.Groups[0].ID != "installed-apps" || m.Groups[1].ID != "leftovers" {
			t.Errorf("groups %+v", m.Groups)
		}
		if m.Title == "" || m.Summary == "" {
			t.Error("applications has no title or summary")
		}
	}
	if !found {
		t.Fatal("applications is not described")
	}
	offered := false
	for _, m := range c.Modules() {
		offered = offered || m.ID == "applications"
	}
	if !offered {
		t.Error("applications is not offered")
	}
	locs := c.AppLocations()
	if len(locs) != 10 {
		t.Fatalf("got %d locations", len(locs))
	}
	for _, l := range locs {
		// Preferences is the one protected folder in the table, and only as the
		// preferences part.
		if (l.Part == "preferences") != (l.Location == "~/Library/Preferences") {
			t.Errorf("the preferences part and folder do not go together: %+v", l)
		}
		// Caches and Logs stay with Cleanup.
		if (l.Part == "caches" || l.Part == "logs" || l.Part == "launch-agent") == l.Leftovers {
			t.Errorf("leftovers flag of %s is %v", l.Location, l.Leftovers)
		}
	}
	if !c.NeverLeftover("com.apple.Safari") || c.NeverLeftover("com.example.app") {
		t.Error("never-leftover list")
	}
	if c.NeverLeftover("org.swift.swiftpm") != true || !c.GenericID("com.github.Electron") || !c.GenericID("com.example.Foo") || c.GenericID("com.apple.Safari") {
		t.Error("generic list or swift prefix")
	}
	if k, ok := c.ProtectedApp("com.1password.1password"); !ok || k != "password-manager" {
		t.Errorf("1password: %q %v", k, ok)
	}
	if _, ok := c.ProtectedApp("com.apple.Safari"); ok {
		t.Error("Safari is protected")
	}
	// Tailscale's installed app carries io.tailscale.ipn.macos; the older id
	// stays listed.
	for _, id := range []string{"io.tailscale.ipn.macos", "com.tailscale.ipn.macos", "io.tailscale.ipn.macsys", "IO.Tailscale.IPN.macOS"} {
		if k, ok := c.ProtectedApp(id); !ok || k != "vpn" {
			t.Errorf("%s: %q %v", id, k, ok)
		}
	}
}

func TestHoldsNeverAutoBuiltIn(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		"~/Library/Containers/com.docker.docker":      "Docker Desktop disk (all images, containers and volumes)",
		"~/Library/Containers/com.utmapp.UTM":         "UTM virtual machines",
		"~/Library/Containers/com.liuliu.draw-things": "Draw Things models",
	} {
		found := false
		for _, title := range c.HoldsNeverAuto(rel) {
			found = found || title == want
		}
		if !found {
			t.Errorf("HoldsNeverAuto(%q) = %v, want it to hold %q", rel, c.HoldsNeverAuto(rel), want)
		}
	}
	for _, rel := range []string{
		"~/Library/Containers/com.apple.Notes",
		"~/Library/Application Support/Foo",
		"~/Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw", // the item itself
	} {
		if got := c.HoldsNeverAuto(rel); len(got) != 0 {
			t.Errorf("HoldsNeverAuto(%q) = %v, want none", rel, got)
		}
	}
}

// The built-in table has the preferences row, loaded against the real
// protected-path rules, which refuse that folder for everything else.
func TestDefaultHasThePreferencesRow(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range c.AppLocations() {
		if l.Location == PreferencesLocation {
			found = true
			if l.Part != PartPreferences || !l.Leftovers || len(l.Forms) != 1 ||
				l.Forms[0] != (AppForm{Kind: FormIDSuffix, Suffix: ".plist"}) {
				t.Errorf("row: %+v", l)
			}
		}
	}
	if !found {
		t.Error("no preferences row")
	}
	// The general check still refuses the folder and everything in it.
	home, _ := paths.Expand("~")
	for _, p := range []string{home + "/Library/Preferences", home + "/Library/Preferences/com.example.app.plist"} {
		if paths.Check(p).Allowed || paths.CheckResolved(p).Allowed {
			t.Errorf("the general check allows %s", p)
		}
	}
}

// No pattern of an ordinary entry may reach into ~/Library/Preferences: the
// load checks refuse it, however it is written.
func TestNoEntryMayReachIntoPreferences(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	for _, pat := range []string{
		"~/Library/Preferences/*",
		"~/Library/Preferences/com.example.app.plist",
		"~/Library/Preferences/ByHost/*",
		"~/Library/Preferences",
		"~/Library/Pref*/*",
		"~/Library/*/com.example.app.plist",
		"~/Library/Preferences/*.plist",
	} {
		entry := "- id: bad.prefs\n  module: cleanup\n  group: g\n  title: Bad\n  paths: [\"" + pat + "\"]\n  risk: safe\n  remove: delete\n"
		c, err := loadDefault(cattest.FS(entry))
		if c != nil || err == nil {
			t.Errorf("%s: loaded (%v)", pat, err)
			continue
		}
		if !errors.Is(err, ErrProtected) {
			t.Errorf("%s: refused with %v, want ErrProtected", pat, err)
		}
	}
}
