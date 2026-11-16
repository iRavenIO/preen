//go:build preentest

package engine

import (
	"context"
	"errors"
	"testing"

	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/root"
)

func freeLines(t *testing.T, w *rworld) (root []string, persons []uint32, frees int) {
	t.Helper()
	err := w.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Root != nil && e.Root.Action == "free" {
			root = append(root, string(e.Root.State))
			persons = append(persons, e.Root.Person)
		}
		if e.Free != nil {
			frees++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return root, persons, frees
}

// Free through the root engine: for an administrator, with root's own log
// naming the person, under the lock of the one root run.
func TestRootEngineFree(t *testing.T) {
	w := newRWorld(t, rootYAML)
	m := installMemMac(t, true)
	ctx := context.Background()

	res, err := w.e.Free(ctx, w.person, false)
	if err != nil || res.State != root.StateDone || res.Free == nil || res.Free.State != memory.StateDone ||
		res.Free.Before == nil || res.Free.After == nil || res.Person != w.uid || m.purge != 1 {
		t.Fatalf("res %+v err %v purge %d", res, err, m.purge)
	}
	lines, persons, frees := freeLines(t, w)
	if len(lines) != 2 || lines[0] != "asked" || lines[1] != "done" || persons[0] != w.uid || persons[1] != w.uid || frees != 2 {
		t.Errorf("root lines %v persons %v memory lines %d", lines, persons, frees)
	}
}

func TestRootEngineFreeAsksWhoAndWhetherAdmin(t *testing.T) {
	w := newRWorld(t, rootYAML)
	m := installMemMac(t, true)
	ctx := context.Background()
	if _, err := w.e.Free(ctx, root.Person{}, false); !errors.Is(err, root.ErrNoPerson) {
		t.Errorf("a person built by hand: %v", err)
	}
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	if _, err := w.e.Free(ctx, w.person, false); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("a standard user: %v", err)
	}
	if _, err := w.e.Free(ctx, w.person, true); !errors.Is(err, root.ErrNotAdmin) {
		t.Errorf("a standard user, dry: %v", err)
	}
	root.SetAdminForTest(func(uint32) (bool, error) { return true, nil })
	root.SetEffectiveUIDForTest(501)
	if _, err := w.e.Free(ctx, w.person, false); !errors.Is(err, ErrNotRoot) {
		t.Errorf("not root any more: %v", err)
	}
	if lines, _, _ := freeLines(t, w); m.purge != 0 || len(lines) != 0 {
		t.Errorf("purge ran %d times, lines %v", m.purge, lines)
	}
}

// A dry run says what would happen, runs nothing and writes nothing.
func TestRootEngineFreeDryRun(t *testing.T) {
	w := newRWorld(t, rootYAML)
	m := installMemMac(t, true)
	res, err := w.e.Free(context.Background(), w.person, true)
	if err != nil || res.State != root.StateWould || len(res.Steps) == 0 || m.purge != 0 {
		t.Fatalf("res %+v err %v purge %d", res, err, m.purge)
	}
	if lines, _, _ := freeLines(t, w); len(lines) != 0 {
		t.Errorf("lines %v", lines)
	}
}

// While a run, a Restore or a Finish holds the engine, Free is busy and runs
// nothing; afterwards it works again.
func TestRootEngineFreeIsBusyDuringARun(t *testing.T) {
	w := newRWorld(t, rootYAML)
	m := installMemMac(t, true)
	ctx := context.Background()
	release, err := w.e.reserve()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Free(ctx, w.person, false); !errors.Is(err, ErrBusy) {
		t.Errorf("during a run: %v", err)
	}
	if m.purge != 0 {
		t.Error("purge ran while the engine was busy")
	}
	release()
	if res, err := w.e.Free(ctx, w.person, false); err != nil || res.State != root.StateDone || m.purge != 1 {
		t.Errorf("after the run: %+v %v purge %d", res, err, m.purge)
	}
}

// A failing command is a failed result with the exit status, not an error.
func TestRootEngineFreeReportsAFailedCommand(t *testing.T) {
	w := newRWorld(t, rootYAML)
	installMemMac(t, true)
	t.Cleanup(memory.SetPurgeForTest(func(context.Context) (int, string, error) { return 3, "nope", nil }))
	res, err := w.e.Free(context.Background(), w.person, false)
	if err != nil || res.State != root.StateFailed || res.Free == nil || res.Free.Exit != 3 || res.Free.Reason != memory.ReasonExitStatus {
		t.Errorf("res %+v err %v", res, err)
	}
}
