//go:build preentest

package catalogue

import (
	"testing"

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
		if m.Ready || c.ModuleReady("applications") {
			t.Error("applications is ready")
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
	for _, m := range c.Modules() {
		if m.ID == "applications" {
			t.Error("applications is offered")
		}
	}
	locs := c.AppLocations()
	if len(locs) != 9 {
		t.Fatalf("got %d locations", len(locs))
	}
	for _, l := range locs {
		if l.Part == "preferences" || l.Location == "~/Library/Preferences" {
			t.Errorf("Preferences is in the table: %+v", l)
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
