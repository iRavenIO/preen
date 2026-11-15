package overview

import (
	"errors"
	"testing"

	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/scanner"
)

const gb = uint64(1_000_000_000)

func TestMemoryThresholds(t *testing.T) {
	inst := 100 * gb
	snap := memSnap(inst, "warn", 0,
		row("a", "Ten", 10*gb, true),       // exactly 10%: counts
		row("b", "Under", 10*gb-1, true),   // just under: not
		row("c", "Heavy", 20*gb, true),     // exactly 20%: not heavy
		row("d", "Heavier", 20*gb+1, true), // above 20%: heavy
		row("e", "System", 40*gb, false),   // not quittable
	)
	m := summarizeMemory(Input{Memory: snap})
	if m.Over != 3 || len(m.Apps) != 3 {
		t.Fatalf("over %d apps %+v", m.Over, m.Apps)
	}
	if m.Apps[0].Name != "Heavier" || !m.Apps[0].Heavy || m.Apps[1].Name != "Heavy" || m.Apps[1].Heavy || m.Apps[2].Name != "Ten" {
		t.Errorf("apps %+v", m.Apps)
	}
	if m.Estimate != 20*gb+1+20*gb+10*gb || m.Fine {
		t.Errorf("estimate %d fine %v", m.Estimate, m.Fine)
	}
}

func TestMemoryFiveShownAndSorted(t *testing.T) {
	var rows []memory.Row
	for i := 0; i < 8; i++ {
		rows = append(rows, row(string(rune('a'+i)), string(rune('A'+i)), uint64(11+i)*gb, true))
	}
	m := summarizeMemory(Input{Memory: memSnap(100*gb, "normal", 0, rows...)})
	if len(m.Apps) != MemoryShown || m.Over != 8 {
		t.Fatalf("apps %d over %d", len(m.Apps), m.Over)
	}
	var want uint64
	for i := 0; i < 5; i++ {
		want += uint64(18-i) * gb
	}
	if m.Apps[0].Footprint != 18*gb || m.Estimate != want {
		t.Errorf("order or estimate: %+v %d", m.Apps[0], m.Estimate)
	}
	if !m.Fine {
		t.Error("normal pressure and no swap is fine")
	}
}

func TestMemoryFineNeedsNoSwap(t *testing.T) {
	if m := summarizeMemory(Input{Memory: memSnap(100*gb, "normal", 1)}); m.Fine {
		t.Error("swap in use is not fine")
	}
}

func TestMemoryNoApp(t *testing.T) {
	m := summarizeMemory(Input{Memory: memSnap(100*gb, "normal", 0, row("a", "Small", gb, true))})
	if len(m.Apps) != 0 || m.Estimate != 0 || m.Over != 0 {
		t.Errorf("%+v", m)
	}
}

func TestMemoryFailedAndUnread(t *testing.T) {
	m := summarizeMemory(Input{MemoryErr: errors.New("no kernel")})
	if m.State != scanner.StepFailed || m.Error != "no kernel" || m.Estimate != 0 || len(m.Apps) != 0 {
		t.Errorf("%+v", m)
	}
	snap := memSnap(100*gb, "normal", 0)
	snap.Unread = 7
	if m := summarizeMemory(Input{Memory: snap}); m.Unread != 7 || m.State != scanner.StepDone {
		t.Errorf("%+v", m)
	}
	// A zero installed size is never divided by.
	z := memSnap(0, "normal", 0, row("a", "A", gb, true))
	if m := summarizeMemory(Input{Memory: z}); len(m.Apps) != 0 {
		t.Errorf("%+v", m)
	}
	// A skipped step keeps its state.
	if m := summarizeMemory(Input{Steps: []scanner.StepRecord{{ID: "memory", State: scanner.StepSkipped}}}); m.State != scanner.StepSkipped {
		t.Errorf("%+v", m)
	}
}
