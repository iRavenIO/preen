//go:build preentest

package perms

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
)

func toolMap(m map[string]string) func(string) string {
	return func(p string) string {
		if v, ok := m[p]; ok {
			return v
		}
		return ToolUnknown
	}
}

func find(t *testing.T, s *Snapshot, source, service, client string) Row {
	t.Helper()
	for _, r := range s.Rows {
		if r.Source == source && r.Service == service && r.Client == client && r.Role != RoleControlledBy {
			return r
		}
	}
	t.Fatalf("no row %s %s %s", source, service, client)
	return Row{}
}

func bucketOf(s *Snapshot) map[string]string {
	out := map[string]string{}
	for _, r := range s.Rows {
		if r.Bucket != BucketNone {
			out[r.Client] = r.Bucket
		}
	}
	return out
}

func leftoverInputs(ix AppIndex) Inputs {
	in := quietInputs(ix)
	in.Tool = toolMap(map[string]string{
		"/opt/example/present": ToolPresent,
		"/opt/example/gone":    ToolMissing,
		"/opt/example/odd":     ToolUnknown,
	})
	in.Person = tccOK(PersonDB,
		TCCRow{Service: "kTCCServiceCamera", Client: "com.example.removed", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceMicrophone", Client: "com.example.removed", Kind: KindBundle, State: AuthDenied},
		TCCRow{Service: "kTCCServiceCamera", Client: "com.apple.gone", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceAccessibility", Client: "/opt/example/present", Kind: KindPath, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceAccessibility", Client: "/opt/example/gone", Kind: KindPath, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceAccessibility", Client: "/opt/example/odd", Kind: KindPath, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceAppleEvents", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed, Target: "com.example.removed2"},
	)
	return in
}

func TestLeftoverRules(t *testing.T) {
	s := take(t, leftoverInputs(testIndex()))
	if s.LeftoversWhy != "" {
		t.Fatalf("why %q", s.LeftoversWhy)
	}
	b := bucketOf(s)
	if b["com.example.removed"] != BucketLeftover {
		t.Errorf("a gone app is not a leftover: %v", b)
	}
	if b["/opt/example/gone"] != BucketLeftover {
		t.Errorf("a missing tool is not a leftover: %v", b)
	}
	if b["/opt/example/present"] != BucketTool {
		t.Errorf("a present tool outside every app is not a command line tool: %v", b)
	}
	for _, c := range []string{"com.apple.gone", "com.example.alpha", "/opt/example/odd"} {
		if b[c] != "" {
			t.Errorf("%s is in %s", c, b[c])
		}
	}
	// A denied row of a gone app is a leftover too.
	var denied bool
	for _, r := range s.Rows {
		if r.Client == "com.example.removed" && r.State == AuthDenied && r.Bucket == BucketLeftover {
			denied = true
		}
	}
	if !denied {
		t.Error("the denied row of a gone app is not a leftover")
	}
	// Apple's id in section gone (the tie says apple) is untied, never a leftover.
	if a := find(t, s, SourcePersonTCC, "kTCCServiceCamera", "com.apple.gone"); a.Section == SectionGone || a.Bucket != BucketNone {
		t.Errorf("apple: %+v", a)
	}
	// A tool inside an installed app is not listed apart.
	in := leftoverInputs(testIndex())
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: "/Applications/Alpha.app/Contents/MacOS/Alpha", Kind: KindPath, State: AuthAllowed})
	in.Tool = toolMap(map[string]string{"/Applications/Alpha.app/Contents/MacOS/Alpha": ToolPresent})
	if b := bucketOf(take(t, in)); len(b) != 0 {
		t.Errorf("a tool of an installed app: %v", b)
	}
}

func TestLeftoverOfOtherSources(t *testing.T) {
	in := leftoverInputs(testIndex())
	in.Person = tccOK(PersonDB)
	in.Location = listOK(SourceLocation, ListedApp{BundleID: "com.example.removed", State: AuthAllowed})
	in.SysExt = listOK(SourceSystemExtensions, ListedApp{BundleID: "com.example.removed.ext", State: StateHasSettings}, ListedApp{BundleID: "com.example.alpha", State: StateHasSettings})
	in.VPN = listOK(SourceVPN, ListedApp{BundleID: "com.example.removed.vpn", State: StateHasSettings}, ListedApp{BundleID: "com.apple.vpn", State: StateHasSettings})
	b := bucketOf(take(t, in))
	for _, c := range []string{"com.example.removed", "com.example.removed.ext", "com.example.removed.vpn"} {
		if b[c] != BucketLeftover {
			t.Errorf("%s: %q", c, b[c])
		}
	}
	for _, c := range []string{"com.example.alpha", "com.apple.vpn"} {
		if b[c] != "" {
			t.Errorf("%s: %q", c, b[c])
		}
	}
}

func TestIncompleteIndexGivesTheReasonAndNoLeftovers(t *testing.T) {
	ix := testIndex()
	ix.incomplete = []string{"a folder could not be read"}
	s := take(t, leftoverInputs(ix))
	if s.LeftoversWhy != WhyIndexIncomplete {
		t.Fatalf("why %q", s.LeftoversWhy)
	}
	for _, r := range s.Rows {
		if r.Bucket == BucketLeftover {
			t.Errorf("leftover with an incomplete index: %+v", r)
		}
	}
	// The gone app is not called gone either.
	if r := find(t, s, SourcePersonTCC, "kTCCServiceCamera", "com.example.removed"); r.Section == SectionGone {
		t.Errorf("%+v", r)
	}
}

func TestGrantFields(t *testing.T) {
	s := take(t, leftoverInputs(testIndex()))
	r := find(t, s, SourcePersonTCC, "kTCCServiceCamera", "com.example.alpha")
	g := r.Grant()
	if g.Service != "kTCCServiceCamera" || g.ServiceKey != "Camera" || g.Name != "Camera" || g.ClientKind != KindBundle ||
		g.Tool != "" || g.DB != DBPerson || g.ReadBy != ReadByPerson || g.Remove != RemoveTccutil || g.Section != SectionApp {
		t.Errorf("%+v", g)
	}
	p := find(t, s, SourcePersonTCC, "kTCCServiceAccessibility", "/opt/example/gone").Grant()
	if p.ClientKind != KindPath || p.Tool != ToolMissing || p.Remove != RemoveSettings || p.Pane != "accessibility" {
		t.Errorf("path: %+v", p)
	}
	odd := find(t, s, SourcePersonTCC, "kTCCServiceAccessibility", "/opt/example/odd").Grant()
	if odd.Tool != ToolUnknown {
		t.Errorf("unknown tool: %+v", odd)
	}
	// A service that is not on Apple's list has no service key.
	in := quietInputs(testIndex())
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceMadeUp", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed})
	if g := find(t, take(t, in), SourcePersonTCC, "kTCCServiceMadeUp", "com.example.alpha").Grant(); g.ServiceKey != "" {
		t.Errorf("service key %q", g.ServiceKey)
	}
}

func TestGrantOfTCCAndListed(t *testing.T) {
	when := time.Unix(1700000000, 0).UTC()
	g := GrantOfTCC(SourceSystemTCC, TCCRow{Service: "kTCCServiceScreenCapture", Client: "/x/y", Kind: KindPath, State: AuthDenied,
		Reason: 4, Indirect: "UNUSED", Changed: when}, toolMap(map[string]string{"/x/y": ToolMissing}))
	if g.DB != DBSystem || g.ReadBy != ReadByPerson || g.Tool != ToolMissing || g.ServiceKey != "ScreenCapture" || !g.Changed.Equal(when) {
		t.Errorf("%+v", g)
	}
	for src, want := range map[string]string{SourceLocation: DBLocation, SourceNotifications: DBNotifications, SourceSystemExtensions: DBExtensions, SourceVPN: DBVPN} {
		l := GrantOfListed(src, ListedApp{BundleID: "com.example.a", State: StateHasSettings})
		if l.DB != want || l.ClientKind != KindBundle || l.Tool != "" || l.ServiceKey != "" || l.ReadBy != ReadByPerson {
			t.Errorf("%s: %+v", src, l)
		}
	}
	// The grant has no field for what the design never carries.
	for _, f := range reflect.VisibleFields(reflect.TypeOf(g)) {
		switch strings.ToLower(f.Name) {
		case "csreq", "pid", "bootuuid", "policyid", "indirect", "codeidentity", "reason":
			t.Errorf("the grant carries %s", f.Name)
		}
	}
}

func TestAutomationRowCarriesTarget(t *testing.T) {
	s := take(t, leftoverInputs(testIndex()))
	r := find(t, s, SourcePersonTCC, "kTCCServiceAppleEvents", "com.example.alpha")
	if r.Target != "com.example.removed2" || r.Role != RoleControls || r.Grant().Target != "com.example.removed2" {
		t.Errorf("%+v", r)
	}
	// The controlled side has no removal of its own, with a reason.
	var cb *Row
	for i := range s.Rows {
		if s.Rows[i].Role == RoleControlledBy {
			cb = &s.Rows[i]
		}
	}
	if cb == nil || cb.Remove != RemoveNone || cb.RemoveWhy == "" || cb.Bucket != BucketNone {
		t.Errorf("controlled-by: %+v", cb)
	}
}

func TestUnknownSourceShowsItsReasonNeverNothing(t *testing.T) {
	in := leftoverInputs(testIndex())
	in.Person = tccUnknown(PersonDB, ReasonVault)
	in.Notifications = func(context.Context) ListResult {
		return ListResult{Source: unknownSource(SourceNotifications, ReasonMoved)}
	}
	s := take(t, in)
	p := sourceNamed(t, s, SourcePersonTCC)
	if p.State != StateUnknown || p.Reason != ReasonVault || p.Detail != ReasonText(ReasonVault) {
		t.Errorf("%+v", p)
	}
	n := sourceNamed(t, s, SourceNotifications)
	if n.State != StateUnknown || n.Reason != ReasonMoved || n.Detail == "" {
		t.Errorf("%+v", n)
	}
	if len(rowsOf(s, SourcePersonTCC)) != 0 {
		t.Error("rows from an unknown source")
	}
}

func TestSourceCarriesThePlace(t *testing.T) {
	r := TCCResult{Which: PersonDB, State: StateOK, Place: PlaceContainer}
	if r.Source().Place != PlaceContainer {
		t.Error("place lost")
	}
	if (TCCResult{Which: SystemDB, State: StateOK}).Source().Place != "" {
		t.Error("the system database has a place")
	}
}

func TestAppManagementPane(t *testing.T) {
	s, ok := ServiceByKey("kTCCServiceSystemPolicyAppBundles")
	if !ok || s.PaneKey() != "app-management" {
		t.Errorf("%+v", s)
	}
}

// The prefix rule of part 5 (core/root/ids.go, over apps.Index.HasPrefixOwner and
// IsPrefixOfInstalled), mirrored through the AppIndex. Two copies of the rule
// exist: apps/apps.go (the index methods) and here, in the fake of the test.
func TestPrefixRuleOfInstalledIDs(t *testing.T) {
	ix := &fakeIndex{list: []apps.App{
		app("/Applications/Bar.app", "com.foo.bar"),
		app("/Applications/Long.app", "com.foo.long.name"),
		app("/Applications/Cased.app", "Com.Cased.App"),
	}}
	cases := []struct {
		name, id string
		section  string
		why      string
		match    string
		leftover bool
	}{
		{"helper of an installed app", "com.foo.bar.helper", SectionApp, "", MatchPrefix, false},
		{"deeper helper", "com.foo.bar.helper.tool", SectionApp, "", MatchPrefix, false},
		{"longer id of a gone app", "com.foo.baz.helper", SectionGone, "", "", true},
		{"dot boundary: barista is not owned by bar", "com.foo.barista", SectionGone, "", "", true},
		{"letter case of the owner", "COM.CASED.APP.helper", SectionApp, "", MatchPrefix, false},
		{"letter case of the helper", "com.foo.BAR.Helper", SectionApp, "", MatchPrefix, false},
		{"start of an installed id", "com.foo.long", SectionUntie, WhyBelongsToInstalled, "", false},
		{"start of an installed id, no dot boundary", "com.foo.lon", SectionGone, "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := quietInputs(ix)
			in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: c.id, Kind: KindBundle, State: AuthAllowed})
			r := find(t, take(t, in), SourcePersonTCC, "kTCCServiceCamera", c.id)
			if r.Section != c.section || r.Why != c.why || r.Match != c.match || (r.Bucket == BucketLeftover) != c.leftover {
				t.Errorf("%+v", r)
			}
			if r.Section == SectionApp && r.Remove == RemoveTccutil {
				t.Error("a helper id is reset by tccutil")
			}
		})
	}
	// Two apps carry the owning id: the helper is tied to neither.
	two := &fakeIndex{list: []apps.App{app("/Applications/A.app", "com.two.x"), app("/Users/t/Applications/A.app", "com.two.x")}}
	in := quietInputs(two)
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: "com.two.x.helper", Kind: KindBundle, State: AuthAllowed})
	if r := find(t, take(t, in), SourcePersonTCC, "kTCCServiceCamera", "com.two.x.helper"); r.Section != SectionUntie || r.Why != WhyBelongsToInstalled {
		t.Errorf("%+v", r)
	}
	// With an incomplete index a prefix tie is not trusted.
	ix2 := &fakeIndex{list: ix.list, incomplete: []string{"x"}}
	in = quietInputs(ix2)
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: "com.foo.bar.helper", Kind: KindBundle, State: AuthAllowed})
	if r := find(t, take(t, in), SourcePersonTCC, "kTCCServiceCamera", "com.foo.bar.helper"); r.Section == SectionApp || r.Bucket != BucketNone {
		t.Errorf("%+v", r)
	}
}

func TestToolInsideAnUnindexedAppIsNotACommandLineTool(t *testing.T) {
	in := quietInputs(testIndex())
	in.Person = tccOK(PersonDB,
		TCCRow{Service: "kTCCServiceCamera", Client: "/Applications/Unlisted.app/Contents/MacOS/Unlisted", Kind: KindPath, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "/usr/local/bin/free", Kind: KindPath, State: AuthAllowed})
	in.Tool = toolMap(map[string]string{"/Applications/Unlisted.app/Contents/MacOS/Unlisted": ToolPresent, "/usr/local/bin/free": ToolPresent})
	s := take(t, in)
	r := find(t, s, SourcePersonTCC, "kTCCServiceCamera", "/Applications/Unlisted.app/Contents/MacOS/Unlisted")
	if r.Why != WhyBundleNotFound || r.Bucket != BucketNone {
		t.Errorf("%+v", r)
	}
	if f := find(t, s, SourcePersonTCC, "kTCCServiceCamera", "/usr/local/bin/free"); f.Bucket != BucketTool {
		t.Errorf("%+v", f)
	}
}

func TestPreenIDsAreNeverLeftovers(t *testing.T) {
	in := quietInputs(testIndex())
	in.Person = tccOK(PersonDB,
		TCCRow{Service: "kTCCServiceCamera", Client: "dev.koushamad.preen", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "dev.koushamad.preen.helper", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "/opt/dev.koushamad.preen", Kind: KindPath, State: AuthAllowed})
	in.Tool = toolMap(map[string]string{"/opt/dev.koushamad.preen": ToolMissing})
	for _, r := range take(t, in).Rows {
		if r.Bucket != BucketNone && r.ClientKind == KindBundle {
			t.Errorf("%+v", r)
		}
	}
}

func TestRemoveWhyIsFilled(t *testing.T) {
	s := take(t, leftoverInputs(testIndex()))
	for _, r := range s.Rows {
		if r.Remove == RemoveNone && r.RemoveWhy == "" {
			t.Errorf("no reason: %+v", r)
		}
		if (r.Source == SourcePersonTCC || r.Source == SourceSystemTCC) && r.Remove != RemoveTccutil && r.RemoveWhy == "" {
			t.Errorf("a decision that is not reset gives no reason: %+v", r)
		}
		if r.Remove == RemoveTccutil && r.RemoveWhy != "" {
			t.Errorf("a reset row with a reason: %+v", r)
		}
	}
	if p := find(t, s, SourcePersonTCC, "kTCCServiceAccessibility", "/opt/example/gone"); p.RemoveWhy != "not-a-bundle-id" {
		t.Errorf("%+v", p)
	}
	if g := find(t, s, SourcePersonTCC, "kTCCServiceCamera", "com.example.removed"); g.RemoveWhy != "app-not-tied" {
		t.Errorf("%+v", g)
	}
}
