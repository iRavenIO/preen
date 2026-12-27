package scanner

import "testing"

func quitRun(app func(string) (string, string, bool), who string) *run {
	return &run{ownersOn: true, owners: OwnerCheck{
		Running: func([]string) (bool, string, error) { return true, who, nil },
		Name:    func(o string) string { return "Name of " + o },
		App:     app,
	}}
}

func okApp(o string) (string, string, bool) { return "N", "/Applications/N.app", true }

func blockedItem(r *run) Item {
	it := Item{Owners: []string{"x"}}
	r.markBlocked(&it)
	return it
}

func TestMarkBlockedSetsOwnerAndQuittable(t *testing.T) {
	it := blockedItem(quitRun(okApp, "com.example.App"))
	if it.Blocked != BlockedOwnerRunning || it.BlockedOwner != "com.example.App" || !it.OwnerQuittable || it.BlockedBy != "Name of com.example.App" {
		t.Errorf("%+v", it)
	}
}

func TestMarkBlockedPathOwnerNotQuittable(t *testing.T) {
	it := blockedItem(quitRun(okApp, "/Applications/N.app/Contents/MacOS/N"))
	if it.BlockedOwner == "" || it.OwnerQuittable {
		t.Errorf("%+v", it)
	}
}

func TestMarkBlockedPreenAndFinderNotQuittable(t *testing.T) {
	for _, who := range []string{"dev.koushamad.preen", "dev.koushamad.preen.helper", "DEV.KOUSHAMAD.PREEN", "com.apple.finder", "com.apple.Finder"} {
		if it := blockedItem(quitRun(okApp, who)); it.OwnerQuittable || it.BlockedOwner != who {
			t.Errorf("%s: %+v", who, it)
		}
	}
}

func TestMarkBlockedNoAppNotQuittable(t *testing.T) {
	no := func(string) (string, string, bool) { return "", "", false }
	if it := blockedItem(quitRun(no, "com.example.App")); it.OwnerQuittable {
		t.Errorf("%+v", it)
	}
	if it := blockedItem(quitRun(nil, "com.example.App")); it.OwnerQuittable {
		t.Errorf("nil App: %+v", it)
	}
}

func kindOf(r *run) Item { return blockedItem(r) }

func TestMarkBlockedOwnerKinds(t *testing.T) {
	bg := func(o string) bool { return o == "com.apple.bgd" }
	cases := []struct {
		who, kind string
		quit      bool
	}{
		{"com.example.App", OwnerKindApp, true},
		{"/opt/homebrew/bin/limactl", OwnerKindPath, false},
		{"dev.koushamad.preen", OwnerKindSelf, false},
		{"dev.koushamad.preen.helper", OwnerKindSelf, false},
		{"com.apple.bgd", OwnerKindBackground, false},
		{"com.apple.finder", OwnerKindOther, false},
	}
	for _, c := range cases {
		app := okApp
		if bg(c.who) {
			app = func(string) (string, string, bool) { return "", "", false }
		}
		r := quitRun(app, c.who)
		r.owners.Background = bg
		it := kindOf(r)
		if it.OwnerKind != c.kind || it.OwnerQuittable != c.quit {
			t.Errorf("%s: kind %q quittable %v", c.who, it.OwnerKind, it.OwnerQuittable)
		}
	}
	// An app that is not known stays other.
	no := func(string) (string, string, bool) { return "", "", false }
	if it := kindOf(quitRun(no, "com.example.App")); it.OwnerKind != OwnerKindOther {
		t.Errorf("unknown app: %q", it.OwnerKind)
	}
}

func TestMarkBlockedTwoOwnersOneNotQuittable(t *testing.T) {
	r := &run{ownersOn: true, owners: OwnerCheck{
		Running: func(o []string) (bool, string, error) { return true, o[0], nil },
		App:     okApp,
	}}
	it := Item{Owners: []string{"com.example.App", "/opt/bin/tool"}}
	r.markBlocked(&it)
	if it.OwnerQuittable || it.OwnerKind != OwnerKindPath || it.BlockedOwner != "com.example.App" {
		t.Errorf("%+v", it)
	}
	both := Item{Owners: []string{"com.example.A", "com.example.B"}}
	r.markBlocked(&both)
	if !both.OwnerQuittable || both.OwnerKind != OwnerKindApp {
		t.Errorf("%+v", both)
	}
}
