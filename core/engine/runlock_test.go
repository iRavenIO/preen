//go:build preentest

package engine

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/runlock"
)

// A clean is refused while an app is being updated, and nothing of it moves; a
// dry run is not held back.
func TestNoCleanDuringAnUpdate(t *testing.T) {
	t.Cleanup(SetAllowNotReadyForTest(true))
	noSpotlight(t)
	home := fakeHome(t)
	file := filepath.Join(home, "Movies", "a.mov")
	bigFile(t, file)
	e := newFilesEngine(t)
	sess, items := scanFilesItems(t, e)
	plans := func() string {
		p, err := e.Plan(plan.Request{Session: sess.ID(), Items: []string{items["a.mov"].ID}})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	update, err := e.Hold(true)
	if err != nil {
		t.Fatal(err)
	}
	defer update()
	if _, err := e.Execute(context.Background(), plans(), false, nil); !errors.Is(err, runlock.ErrHeld) {
		t.Fatal(err)
	}
	if !exists(file) {
		t.Fatal("moved during an update")
	}
	if _, err := e.Execute(context.Background(), plans(), true, nil); err != nil {
		t.Fatal(err)
	}
}

// The Overview's clean is refused too, before its plan is taken.
func TestNoOverviewCleanDuringAnUpdate(t *testing.T) {
	o := newOvEnv(t, nil)
	p := o.rowsAndStoragePlan(o.mustRun())
	update, err := o.e.Hold(true)
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	run := func() error {
		_, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
			func(StartupOutcome) { rows++ })
		return err
	}
	if err := run(); !errors.Is(err, runlock.ErrHeld) || rows != 0 {
		t.Fatal(err, rows)
	}
	update()
	// The plan was not spent.
	if err := run(); err != nil {
		t.Fatal(err)
	}
}
