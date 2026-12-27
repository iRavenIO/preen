//go:build preentest

package plan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/scanner"
)

// goldenPlan is what a plan decided, written with the fields the plan had
// before quit_apps and settings_apps existed. The home folder and the ids that
// change from run to run are replaced, so that the file is the same on every
// machine.
type goldenPlan struct {
	Removal  Removal
	Accepted []goldenAccepted
	Rejected []Rejected
}

type goldenAccepted struct {
	ID, Path, RuleID, Module, AppKey string
	Action                           Action
}

func goldenOf(home string, pl *Plan) goldenPlan {
	fix := func(s string) string { return strings.ReplaceAll(s, home, "$HOME") }
	g := goldenPlan{Removal: pl.Removal}
	for _, a := range pl.Accepted {
		g.Accepted = append(g.Accepted, goldenAccepted{ID: a.Item.ID, Path: fix(a.Item.Path), RuleID: a.Item.RuleID,
			Module: a.Item.Module, AppKey: a.Item.AppKey, Action: a.Action})
	}
	for _, r := range pl.Rejected {
		r.Path, r.Detail = fix(r.Path), fix(r.Detail)
		g.Rejected = append(g.Rejected, r)
	}
	return g
}

// goldenScenario makes one Trash plan and one permanent plan over a mix of
// items: an app that runs (a refused part, so a dropped bundle), an app that
// does not, a shared part, a leftover and an id the scan never had.
func goldenScenario(t *testing.T, request func(r *Request)) []goldenPlan {
	t.Helper()
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.one")
	a.part("p2", "k1", "com.acme.one")
	a.bundle("b1", "k1", "com.acme.one")
	a.part("p3", "k2", "com.acme.two")
	a.bundle("b2", "k2", "com.acme.two")
	a.shared("s1", "com.acme.shared", "k2", "k3")
	a.bundle("b3", "k3", "com.acme.three")
	a.leftover("l1", "com.gone.app")
	a.inside = func(dir string) (string, bool, error) {
		return "OneHelper", strings.HasSuffix(dir, "/p2"), nil
	}
	a.p.d.Removable = func(scanner.Item) error { return nil }
	var out []goldenPlan
	for _, removal := range []Removal{"", RemovalDeletePermanently} {
		req := Request{Session: "s", Removal: removal,
			Items: []string{"p1", "p2", "b1", "p3", "b2", "s1", "b3", "l1", "nope"}}
		if request != nil {
			request(&req)
		}
		pl, err := a.p.Make(req)
		if err != nil {
			t.Fatal(err)
		}
		// A request without quit_apps and settings_apps leaves their fields empty.
		if pl.QuitApps != nil || pl.SettingsApps != nil || pl.Quits != nil || pl.Settings != nil {
			t.Errorf("quit or settings fields are set: %+v", pl)
		}
		for _, x := range pl.Accepted {
			if x.NeedsQuit {
				t.Errorf("%s is marked needs_quit", x.Item.ID)
			}
		}
		out = append(out, goldenOf(a.home, pl))
	}
	return out
}

// A plan made without quit_apps and settings_apps gives the items, actions, order
// and reasons of the golden file, and leaves the quit and settings fields empty.
func TestPlanWithoutQuitFieldsMatchesTheGoldenFile(t *testing.T) {
	got, err := json.MarshalIndent(goldenScenario(t, nil), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("testdata", "plan_without_quit.golden.json")
	if os.Getenv("PREEN_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the plan changed:\n--- got\n%s\n--- want\n%s", got, want)
	}
}
