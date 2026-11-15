package overview

import (
	"fmt"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/scanner"
)

func appsOf(items ...scanner.Item) Apps {
	return summarizeApps(Input{Items: items, Now: now, Protected: func(id string) bool { return id == "com.vault.pw" }})
}

func TestAppsRules(t *testing.T) {
	// A bundle of 49,999,999 and of 50,000,000 bytes; shared parts and the
	// leftover are not counted into any app.
	few := bundle("Few", "com.few", 49_999_999, old, nil)
	exact := bundle("Exact", "com.exact", 50_000_000, old, nil)
	withPart := bundle("WithPart", "com.part", 30*mb, old, nil)
	shared := part(withPart, 40*mb, func(i *scanner.Item) { i.AppKey, i.AppKeys = "", []string{withPart.AppKey, "other"} })
	own := part(withPart, 20*mb, nil)
	system := part(withPart, 900*mb, func(i *scanner.Item) { i.Part = scanner.PartSystem })
	left := item("applications", scanner.GroupLeftovers, 7*mb, func(i *scanner.Item) { i.Risk = catalogue.RiskReview; i.Preselected = false })
	left2 := left
	left2.ID = "l2"
	a := appsOf(few, exact, withPart, shared, own, system, left, left2)
	if a.UnusedCount != 2 || a.UnusedSize != 50*mb+50_000_000-0 {
		t.Errorf("unused %d %d", a.UnusedCount, a.UnusedSize)
	}
	// withPart is 30 MB + its own part 20 MB = 50 MB: shared and system parts do not count.
	if len(a.Unused) != 2 || a.Unused[0].Name != "Exact" || a.Unused[1].Name != "WithPart" || a.Unused[1].Size != 50*mb {
		t.Errorf("shown %+v", a.Unused)
	}
	if a.Leftovers != (Count{2, 14 * mb}) || a.Installed != 3 {
		t.Errorf("leftovers %+v installed %d", a.Leftovers, a.Installed)
	}
}

func TestAppsExclusions(t *testing.T) {
	big := 80 * mb
	cases := []struct {
		name string
		it   scanner.Item
		want bool
	}{
		{"plain", bundle("P", "com.p", big, old, nil), true},
		{"via finder", bundle("V", "com.v", big, old, func(i *scanner.Item) { i.ViaFinder = true }), true},
		{"recent", bundle("R", "com.r", big, now.AddDate(0, -5, 0), nil), false},
		{"no date", bundle("N", "com.n", big, time.Time{}, nil), false},
		{"running", bundle("U", "com.u", big, old, func(i *scanner.Item) { i.Blocked = scanner.BlockedOwnerRunning }), false},
		{"unknown state", bundle("W", "com.w", big, old, func(i *scanner.Item) { i.Blocked = scanner.BlockedOwnerUnknown }), false},
		{"needs admin", bundle("A", "com.a", big, old, func(i *scanner.Item) { i.Blocked = scanner.BlockedNeedsAdmin }), false},
		{"system extension", bundle("S", "com.s", big, old, func(i *scanner.Item) { i.Blocked = scanner.BlockedSystemExtension }), false},
		{"no id", bundle("I", "", big, old, func(i *scanner.Item) { i.Blocked = scanner.BlockedNoID }), false},
		{"other device", bundle("D", "com.d", big, old, func(i *scanner.Item) { i.Blocked = scanner.BlockedOtherDevice }), false},
		{"apple", bundle("Ap", "com.apple.Pages", big, old, nil), false},
		{"preen", bundle("Pr", "dev.koushamad.preen", big, old, func(i *scanner.Item) { i.Blocked = scanner.BlockedProtected }), false},
		{"protected kind", bundle("Pw", "com.vault.pw", big, old, nil), false},
		{"never-auto", bundle("Na", "com.na", big, old, func(i *scanner.Item) { i.Risk = catalogue.RiskNeverAuto }), false},
	}
	for _, c := range cases {
		a := appsOf(c.it)
		if got := a.UnusedCount == 1; got != c.want {
			t.Errorf("%s: suggested %v, want %v", c.name, got, c.want)
		}
	}
	// A via-finder bundle says so.
	if a := appsOf(cases[1].it); !a.Unused[0].ViaFinder {
		t.Error("via-finder lost")
	}
	// The unknown date counts only apps that would otherwise qualify.
	a := appsOf(cases[3].it, bundle("Tiny", "com.t", mb, time.Time{}, nil), bundle("Run", "com.r2", big, time.Time{}, func(i *scanner.Item) { i.Blocked = scanner.BlockedOwnerRunning }))
	if a.NoDateCount != 1 {
		t.Errorf("no date %d", a.NoDateCount)
	}
}

func TestAppsShownTenInOrder(t *testing.T) {
	var items []scanner.Item
	for i := 0; i < 12; i++ {
		size := (100 + int64(i/2)) * mb // pairs of equal size
		items = append(items, bundle(fmt.Sprintf("App%02d", 11-i), fmt.Sprintf("com.a%d", i), size, old, nil))
	}
	a := appsOf(items...)
	if a.UnusedCount != 12 || len(a.Unused) != AppsShown {
		t.Fatalf("count %d shown %d", a.UnusedCount, len(a.Unused))
	}
	for i := 1; i < len(a.Unused); i++ {
		p, c := a.Unused[i-1], a.Unused[i]
		if p.Size < c.Size || (p.Size == c.Size && p.Name > c.Name) {
			t.Errorf("order broken at %d: %+v then %+v", i, p, c)
		}
	}
	var total int64
	for _, it := range items {
		total += it.SizeOnDisk
	}
	if a.UnusedSize != total {
		t.Errorf("headline size covers all qualifying apps: %d vs %d", a.UnusedSize, total)
	}
}

func TestAppsIndexNoteAndState(t *testing.T) {
	in := Input{Notes: []scanner.RuleNote{{RuleID: "apps.leftover", Reason: scanner.ReasonIndexIncomplete, Detail: "two folders unreadable"}},
		Steps: []scanner.StepRecord{{ID: "applications", State: scanner.StepTimedOut}}}
	a := summarizeApps(in)
	if a.IndexIncomplete != "two folders unreadable" || a.State != scanner.StepTimedOut {
		t.Errorf("%+v", a)
	}
}
