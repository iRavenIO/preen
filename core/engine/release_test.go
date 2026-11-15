//go:build !preentest

package engine

import (
	"errors"
	"testing"
	"testing/fstest"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/scanner"
)

const releaseModules = `modules:
  - id: cleanup
    title: Cleanup
    summary: Test module.
  - id: applications
    title: Applications
    summary: Test module that is not ready.
    ready: false
groups:
  - id: caches
    title: Caches
    module: cleanup
  - id: installed-apps
    title: Installed apps
    module: applications
  - id: leftovers
    title: Leftovers
    module: applications
`

// A release build has no way to scan a module that is not ready. The check is
// made against a small catalogue that is read from memory: nothing here looks
// at the home folder.
func TestReleaseRefusesAModuleThatIsNotReady(t *testing.T) {
	if allowNotReady() {
		t.Fatal("a release build allows a module that is not ready")
	}
	cat, err := catalogue.Load(fstest.MapFS{
		"modules.yaml": {Data: []byte(releaseModules)},
		"e.yaml": {Data: []byte("- id: c.caches\n  module: cleanup\n  group: caches\n  title: Caches\n" +
			"  paths: [\"~/Library/Caches/*\"]\n  risk: safe\n  remove: delete\n")},
		"app-locations.yaml": {Data: []byte("locations:\n  - location: ~/Library/Application Support\n" +
			"    part: support\n    forms: [{form: id}]\n    leftovers: true\n")},
	}, catalogue.Options{
		Expand:      func(p string) (string, error) { return "/nowhere" + p[1:], nil },
		CheckItem:   func(string) error { return nil },
		CheckParent: func(string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if cat.ModuleReady("applications") {
		t.Fatal("the test catalogue's module is ready")
	}
	if err := refuseNotReady(cat, "applications"); !errors.Is(err, scanner.ErrUnknownModule) {
		t.Errorf("applications: err = %v, want ErrUnknownModule", err)
	}
	if err := refuseNotReady(cat, "cleanup"); err != nil {
		t.Errorf("a ready module is refused: %v", err)
	}
	// A module nobody describes is left for the scanner to call unknown.
	if err := refuseNotReady(cat, "nosuchmodule"); err != nil {
		t.Errorf("unknown module: %v", err)
	}
}

// A release build does not announce the startup module, with no setting that
// changes it.
func TestReleaseHidesTheStartupModule(t *testing.T) {
	if startupVisible() {
		t.Fatal("a release build announces the startup module")
	}
	e := &Engine{}
	if e.StartupVisible() {
		t.Error("StartupVisible is true in a release build")
	}
}
