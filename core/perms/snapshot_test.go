//go:build preentest

package perms

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/startup"
)

func tccOK(w Which, rows ...TCCRow) func(context.Context) TCCResult {
	return func(context.Context) TCCResult { return TCCResult{Which: w, State: StateOK, Version: 37, Rows: rows} }
}

func tccUnknown(w Which, reason string) func(context.Context) TCCResult {
	return func(context.Context) TCCResult { return unknown(w, reason) }
}

func listOK(name string, apps ...ListedApp) func(context.Context) ListResult {
	return func(context.Context) ListResult { return ListResult{Source: okSource(name), Apps: apps} }
}

func quietInputs(ix AppIndex) Inputs {
	return Inputs{
		Index:         ix,
		Person:        tccOK(PersonDB),
		System:        tccOK(SystemDB),
		Location:      listOK(SourceLocation),
		Notifications: listOK(SourceNotifications),
		SysExt:        listOK(SourceSystemExtensions),
		VPN:           listOK(SourceVPN),
		Profiles:      func(context.Context) ProfilesResult { return ProfilesResult{Source: okSource(SourceProfiles)} },
		Startup:       func(context.Context) (*startup.Snapshot, error) { return &startup.Snapshot{}, nil },
	}
}

func take(t *testing.T, in Inputs) *Snapshot {
	t.Helper()
	ForgetSnapshotsForTest()
	s, err := TakeWith(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func rowsOf(s *Snapshot, source string) []Row {
	var out []Row
	for _, r := range s.Rows {
		if r.Source == source {
			out = append(out, r)
		}
	}
	return out
}

func sourceNamed(t *testing.T, s *Snapshot, name string) Source {
	t.Helper()
	for _, src := range s.Sources {
		if src.Name == name {
			return src
		}
	}
	t.Fatalf("no source %s", name)
	return Source{}
}

func TestSnapshotPrivacyRows(t *testing.T) {
	in := quietInputs(testIndex())
	in.Person = tccOK(PersonDB,
		TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "com.example.removed", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "/opt/example/tool", Kind: KindPath, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "x", Kind: KindUnknown, State: AuthUnknown},
		TCCRow{Service: "kTCCServiceMadeUp", Client: "com.example.beta", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServicePhotos", Client: "com.example.shared.helper", Kind: KindBundle, State: AuthLimited},
	)
	in.System = tccOK(SystemDB,
		TCCRow{Service: "kTCCServiceScreenCapture", Client: "com.example.beta", Kind: KindBundle, State: AuthDenied},
		TCCRow{Service: "kTCCServiceSystemPolicyAppBundles", Client: "com.example.beta", Kind: KindBundle, State: AuthAllowed},
	)
	s := take(t, in)
	byClient := func(source, service, client string) Row {
		for _, r := range rowsOf(s, source) {
			if r.Service == service && r.Client == client {
				return r
			}
		}
		t.Fatalf("no row %s %s %s", source, service, client)
		return Row{}
	}
	cam := byClient(SourcePersonTCC, "kTCCServiceCamera", "com.example.alpha")
	if cam.Section != SectionApp || cam.App != "Alpha" || cam.Plain != "Camera" || cam.Remove != RemoveTccutil ||
		cam.Pane != "camera" || cam.State != AuthAllowed || cam.Match != MatchID {
		t.Errorf("camera: %+v", cam)
	}
	if g := byClient(SourcePersonTCC, "kTCCServiceCamera", "com.example.removed"); g.Section != SectionGone || g.Remove != RemoveSettings || g.AppID != "com.example.removed" {
		t.Errorf("gone: %+v", g)
	}
	if p := byClient(SourcePersonTCC, "kTCCServiceCamera", "/opt/example/tool"); p.Section != SectionUntie || p.Why != WhyNoBundle || p.Remove != RemoveSettings {
		t.Errorf("path client: %+v", p)
	}
	if k := byClient(SourcePersonTCC, "kTCCServiceCamera", "x"); k.Why != WhyUnknownKind || k.Remove != RemoveSettings {
		t.Errorf("unknown kind: %+v", k)
	}
	if m := byClient(SourcePersonTCC, "kTCCServiceMadeUp", "com.example.beta"); m.Remove != RemoveSettings || m.Detail != "not-described" || m.Pane != PanePrivacy {
		t.Errorf("not described: %+v", m)
	}
	if sh := byClient(SourcePersonTCC, "kTCCServicePhotos", "com.example.shared.helper"); sh.Section != SectionUntie || sh.Why != WhySharedNested || sh.State != AuthLimited {
		t.Errorf("shared nested: %+v", sh)
	}
	scr := byClient(SourceSystemTCC, "kTCCServiceScreenCapture", "com.example.beta")
	if scr.Source != SourceSystemTCC || scr.Group != "Screen and system audio recording" || scr.State != AuthDenied || scr.Remove != RemoveTccutil || scr.Pane != "screen-recording" {
		t.Errorf("screen: %+v", scr)
	}
	if ab := byClient(SourceSystemTCC, "kTCCServiceSystemPolicyAppBundles", "com.example.beta"); ab.Remove != RemoveTccutil {
		t.Errorf("app management: %+v", ab)
	}
	if s.Rows[0].ID != "r1" || s.Rows[len(s.Rows)-1].ID != "r"+itoa(len(s.Rows)) {
		t.Errorf("ids: %s %s", s.Rows[0].ID, s.Rows[len(s.Rows)-1].ID)
	}
}

func TestSnapshotAutomationGivesTwoRows(t *testing.T) {
	in := quietInputs(testIndex())
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceAppleEvents", Client: "com.example.alpha", Kind: KindBundle,
		State: AuthAllowed, Indirect: "com.example.beta", Target: "com.example.beta", Changed: time.Unix(1700000000, 0)})
	s := take(t, in)
	if len(s.Rows) != 2 {
		t.Fatalf("%d rows", len(s.Rows))
	}
	var controls, controlled Row
	for _, r := range s.Rows {
		switch r.Role {
		case RoleControls:
			controls = r
		case RoleControlledBy:
			controlled = r
		}
	}
	if controls.App != "Alpha" || controls.Target != "com.example.beta" || controls.Remove != RemoveTccutil {
		t.Errorf("controls: %+v", controls)
	}
	if controlled.App != "Beta" || controlled.Target != "com.example.alpha" || controlled.Remove != RemoveNone || controlled.State != AuthAllowed ||
		controlled.Changed.IsZero() {
		t.Errorf("controlled: %+v", controlled)
	}
}

func TestSnapshotUnknownSourcesAreNeverNone(t *testing.T) {
	in := quietInputs(testIndex())
	in.Person = tccUnknown(PersonDB, ReasonNoAccess)
	in.System = tccUnknown(SystemDB, ReasonUntestedVersion)
	in.Location = func(context.Context) ListResult {
		return ListResult{Source: unknownSource(SourceLocation, ReasonMalformed)}
	}
	in.SysExt = func(context.Context) ListResult {
		return ListResult{Source: unknownSource(SourceSystemExtensions, ReasonRunFailed)}
	}
	in.Startup = func(context.Context) (*startup.Snapshot, error) { return nil, errors.New("no list") }
	s := take(t, in)
	if len(s.Rows) != 0 {
		t.Fatalf("rows: %+v", s.Rows)
	}
	for _, c := range []struct{ name, reason string }{
		{SourcePersonTCC, ReasonNoAccess}, {SourceSystemTCC, ReasonUntestedVersion}, {SourceLocation, ReasonMalformed},
		{SourceSystemExtensions, ReasonRunFailed}, {SourceStartup, ReasonReadFailed},
	} {
		src := sourceNamed(t, s, c.name)
		if src.State != StateUnknown || src.Reason != c.reason || src.Detail != ReasonText(c.reason) {
			t.Errorf("%s: %+v", c.name, src)
		}
	}
	for _, name := range []string{SourceNotifications, SourceVPN, SourceProfiles} {
		if sourceNamed(t, s, name).State != StateOK {
			t.Errorf("%s must be ok", name)
		}
	}
}

func TestSnapshotListSources(t *testing.T) {
	in := quietInputs(testIndex())
	in.Location = listOK(SourceLocation, ListedApp{BundleID: "com.example.alpha", State: AuthAllowed})
	in.Notifications = listOK(SourceNotifications, ListedApp{BundleID: "com.example.beta", State: StateHasSettings})
	in.SysExt = listOK(SourceSystemExtensions, ListedApp{BundleID: "com.example.alpha.helper", State: StateHasSettings, Detail: "endpoint_security"})
	in.VPN = listOK(SourceVPN, ListedApp{BundleID: "com.example.removed", State: StateHasSettings})
	s := take(t, in)
	if r := rowsOf(s, SourceLocation); len(r) != 1 || r[0].Pane != PaneLocation || r[0].Remove != RemoveSettings || r[0].App != "Alpha" || r[0].State != AuthAllowed {
		t.Errorf("location: %+v", r)
	}
	if r := rowsOf(s, SourceNotifications); len(r) != 1 || r[0].Pane != PaneNotifications || r[0].State != StateHasSettings || r[0].App != "Beta" {
		t.Errorf("notifications: %+v", r)
	}
	if r := rowsOf(s, SourceSystemExtensions); len(r) != 1 || r[0].Detail != "endpoint_security" || r[0].Match != MatchNested || r[0].Pane != PaneExtensions {
		t.Errorf("extensions: %+v", r)
	}
	if r := rowsOf(s, SourceVPN); len(r) != 1 || r[0].Section != SectionGone || r[0].Pane != PaneVPN {
		t.Errorf("vpn: %+v", r)
	}
}

func TestSnapshotStartupRows(t *testing.T) {
	in := quietInputs(testIndex())
	in.Startup = func(context.Context) (*startup.Snapshot, error) {
		return &startup.Snapshot{Rows: []startup.Row{
			{Kind: startup.KindAgent, Scope: startup.ScopeUser, Label: "com.example.alpha.agent", App: "com.example.alpha", AppPath: "/Applications/Alpha.app", Change: startup.ChangeWithApp},
			{Kind: startup.KindAgent, Scope: startup.ScopeAllUsers, Label: "com.example.beta.agent", App: "com.example.beta", AppPath: "/Applications/Beta.app", Change: startup.ChangeAdministrator},
			{Kind: startup.KindAppService, Scope: startup.ScopeUser, Label: "com.example.alpha.svc", App: "com.example.alpha", AppPath: "/Applications/Alpha.app", Change: startup.ChangeSystemSettings},
			{Kind: startup.KindLoginHelper, Scope: startup.ScopeUser, Label: "com.example.beta.helper", App: "com.example.beta", Change: startup.ChangeSystemSettings},
			{Kind: startup.KindDaemon, Scope: startup.ScopeSystem, Label: "com.example.alpha.daemon", App: "com.example.alpha", AppPath: "/Applications/Alpha.app", Change: startup.ChangeAdministrator},
			{Kind: startup.KindAgent, Scope: startup.ScopeUser, Label: "com.example.old.agent", GoneApp: "com.example.old"},
			{Kind: startup.KindAgent, Scope: startup.ScopeUser, Label: "com.example.many.agent", Apps: []string{"com.example.alpha", "com.example.beta"}},
			{Kind: startup.KindAgent, Scope: startup.ScopeUser, Label: "com.example.nobody.agent"},
		}}, nil
	}
	s := take(t, in)
	rows := rowsOf(s, SourceStartup)
	if len(rows) != 7 {
		t.Fatalf("%d startup rows (a row tied to no app is not a permission)", len(rows))
	}
	by := map[string]Row{}
	for _, r := range rows {
		by[r.Detail] = r
	}
	check := func(label, remove, pane, section string) {
		r, ok := by[label]
		if !ok || r.Remove != remove || r.Pane != pane || r.Section != section || r.State != StateHasSettings {
			t.Errorf("%s: %+v", label, r)
		}
	}
	check("com.example.alpha.agent", RemoveWithApp, "", SectionApp)
	check("com.example.beta.agent", RemoveSettings, PaneLoginItems, SectionApp)
	check("com.example.alpha.svc", RemoveSettings, PaneLoginItems, SectionApp)
	check("com.example.beta.helper", RemoveSettings, PaneLoginItems, SectionApp)
	check("com.example.alpha.daemon", RemoveNeedsAdmin, "", SectionApp)
	check("com.example.old.agent", RemoveSettings, PaneLoginItems, SectionGone)
	check("com.example.many.agent", RemoveSettings, PaneLoginItems, SectionUntie)
	if by["com.example.alpha.agent"].Match != MatchStartup || by["com.example.alpha.agent"].AppKey != "a1" {
		t.Errorf("tie: %+v", by["com.example.alpha.agent"])
	}
}

func TestSnapshotGoneNeedsACompleteIndex(t *testing.T) {
	ix := testIndex()
	in := quietInputs(ix)
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: "com.example.removed", Kind: KindBundle, State: AuthAllowed})
	if s := take(t, in); s.Rows[0].Section != SectionGone || len(s.IndexIncomplete) != 0 {
		t.Fatalf("complete: %+v", s.Rows[0])
	}
	ix.incomplete = []string{"Launch Services failed"}
	s := take(t, in)
	if s.Rows[0].Section != SectionUntie || s.Rows[0].Why != WhyIndexIncomplete || !reflect.DeepEqual(s.IndexIncomplete, []string{"Launch Services failed"}) {
		t.Fatalf("incomplete: %+v %v", s.Rows[0], s.IndexIncomplete)
	}
}

func TestSnapshotOrderIsStable(t *testing.T) {
	in := quietInputs(testIndex())
	in.Person = tccOK(PersonDB,
		TCCRow{Service: "kTCCServiceMicrophone", Client: "com.example.beta", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "com.example.removed", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "com.example.beta", Kind: KindBundle, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "/opt/x", Kind: KindPath, State: AuthAllowed},
		TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed},
	)
	a := take(t, in)
	var order []string
	for _, r := range a.Rows {
		order = append(order, r.Section+"/"+r.Client+"/"+r.Service)
	}
	want := []string{
		"app/com.example.alpha/kTCCServiceCamera", "app/com.example.beta/kTCCServiceCamera", "app/com.example.beta/kTCCServiceMicrophone",
		"gone/com.example.removed/kTCCServiceCamera", "untied//opt/x/kTCCServiceCamera",
	}
	// "untied/" + client with a slash: build the expectation the same way.
	want[4] = "untied//opt/x/kTCCServiceCamera"
	if !reflect.DeepEqual(order, want) {
		t.Errorf("%v", order)
	}
	b := take(t, in)
	for i := range a.Rows {
		a.Rows[i].ID, b.Rows[i].ID = "", ""
	}
	if !reflect.DeepEqual(a.Rows, b.Rows) {
		t.Error("two snapshots of the same input differ")
	}
}

func TestSnapshotNotesAndProfiles(t *testing.T) {
	in := quietInputs(testIndex())
	in.Profiles = func(context.Context) ProfilesResult {
		return ProfilesResult{Source: Source{Name: SourceProfiles, State: StateOK, Note: "1 configuration profile is installed; profiles are not tied to apps"}, Count: 1}
	}
	s := take(t, in)
	has := func(sub string) bool {
		for _, n := range s.Notes {
			if len(n) >= len(sub) && n[:len(sub)] == sub {
				return true
			}
		}
		return false
	}
	for _, sub := range []string{"1 configuration profile", "Local Network", "Open at Login", "Kernel extensions"} {
		if !has(sub) {
			t.Errorf("no note %q in %v", sub, s.Notes)
		}
	}
}

func TestSnapshotKeepsEightForFifteenMinutes(t *testing.T) {
	ForgetSnapshotsForTest()
	now := time.Unix(1_800_000_000, 0)
	defer SetKeepClockForTest(func() time.Time { return now })()
	var ids []string
	for i := 0; i < 10; i++ {
		s, err := TakeWith(context.Background(), quietInputs(testIndex()))
		if err != nil {
			t.Fatal(err)
		}
		if s.ID == "" || !s.Taken.Equal(now) {
			t.Fatalf("%+v", s)
		}
		ids = append(ids, s.ID)
	}
	for i, id := range ids {
		_, ok := Find(id)
		if want := i >= 2; ok != want {
			t.Errorf("snapshot %d: found %v, want %v", i, ok, want)
		}
	}
	now = now.Add(14 * time.Minute)
	if _, ok := Find(ids[9]); !ok {
		t.Error("dropped before 15 minutes")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := Find(ids[9]); ok {
		t.Error("kept after 15 minutes")
	}
	if _, ok := Find(""); ok {
		t.Error("an empty id found something")
	}
	if _, ok := Find("nothing"); ok {
		t.Error("an unknown id found something")
	}
}

func TestFindReturnsACopy(t *testing.T) {
	in := quietInputs(testIndex())
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed})
	s := take(t, in)
	c, ok := Find(s.ID)
	if !ok {
		t.Fatal("not kept")
	}
	c.Rows[0].Plain = "Changed"
	c.Sources[0].Name = "Changed"
	c.Notes[0] = "Changed"
	again, _ := Find(s.ID)
	if again.Rows[0].Plain == "Changed" || again.Sources[0].Name == "Changed" || again.Notes[0] == "Changed" {
		t.Error("a caller changed the kept snapshot")
	}
	s.Rows[0].Plain = "Changed"
	again, _ = Find(s.ID)
	if again.Rows[0].Plain == "Changed" {
		t.Error("the returned snapshot shares rows with the kept one")
	}
}

func TestSnapshotCancelledAndNoIndex(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s, err := TakeWith(ctx, quietInputs(testIndex())); err == nil || s != nil {
		t.Error("a cancelled context gave a snapshot")
	}
	ForgetSnapshotsForTest()
	ctx, cancel = context.WithCancel(context.Background())
	in := quietInputs(testIndex())
	in.Notifications = func(context.Context) ListResult { cancel(); return ListResult{Source: okSource(SourceNotifications)} }
	if s, err := TakeWith(ctx, in); err == nil || s != nil {
		t.Error("a context cancelled during the reading gave a snapshot")
	}
	// The real index cannot be built in a test build without a fake root.
	if _, err := Take(context.Background()); err == nil {
		t.Error("Take built an index without a root")
	}
}

func TestSnapshotRowsCarryNoDatabaseContentBeyondTheFields(t *testing.T) {
	// A Row has no field for csreq, pid or the other columns: the type is the
	// proof, and this test keeps it so.
	typ := reflect.TypeOf(Row{})
	for i := 0; i < typ.NumField(); i++ {
		switch typ.Field(i).Name {
		case "csreq", "CSReq", "PID", "BootUUID", "Flags", "Code":
			t.Errorf("Row has the field %s", typ.Field(i).Name)
		}
	}
	typ = reflect.TypeOf(TCCRow{})
	for i := 0; i < typ.NumField(); i++ {
		switch typ.Field(i).Name {
		case "CSReq", "PID", "BootUUID", "Flags", "Code":
			t.Errorf("TCCRow has the field %s", typ.Field(i).Name)
		}
	}
}

func resetIndex() *fakeIndex {
	ix := testIndex()
	ix.list = append(ix.list, app("/Applications/Safari.app", "com.apple.Safari"))
	return ix
}

func resetRow(client, kind string) TCCRow {
	return TCCRow{Service: "kTCCServiceCamera", Client: client, Kind: kind, State: AuthAllowed}
}

func oneRow(t *testing.T, ix *fakeIndex, r TCCRow) Row {
	t.Helper()
	in := quietInputs(ix)
	in.Person = tccOK(PersonDB, r)
	s := take(t, in)
	if len(s.Rows) != 1 {
		t.Fatalf("%d rows", len(s.Rows))
	}
	return s.Rows[0]
}

func TestResetIsOfferedOnlyForAnInstalledAppsOwnID(t *testing.T) {
	got := oneRow(t, resetIndex(), resetRow("com.example.alpha", KindBundle))
	if got.Remove != RemoveTccutil || got.Match != MatchID {
		t.Errorf("alpha: %+v", got)
	}
	// The id handed on is the row's own spelling.
	if r := oneRow(t, resetIndex(), resetRow("COM.Example.ALPHA", KindBundle)); r.Remove != RemoveTccutil || r.Client != "COM.Example.ALPHA" || r.AppID != "com.example.alpha" {
		t.Errorf("case: %+v", r)
	}
	if r := oneRow(t, resetIndex(), resetRow("com.example.alpha.helper", KindBundle)); r.Remove != RemoveTccutil || r.Match != MatchNested {
		t.Errorf("nested: %+v", r)
	}
}

func TestResetIsNeverOfferedForTheseRows(t *testing.T) {
	incomplete := resetIndex()
	incomplete.incomplete = []string{"x"}
	cases := map[string]struct {
		ix  *fakeIndex
		row TCCRow
	}{
		"apple app":         {resetIndex(), resetRow("com.apple.Safari", KindBundle)},
		"apple not there":   {resetIndex(), resetRow("com.apple.Notes", KindBundle)},
		"option look-alike": {resetIndex(), resetRow("-h", KindBundle)},
		"several apps":      {resetIndex(), resetRow("com.example.twin", KindBundle)},
		"shared nested":     {resetIndex(), resetRow("com.example.shared.helper", KindBundle)},
		"index incomplete":  {incomplete, resetRow("com.example.alpha.helper", KindBundle)},
		"incomplete gone":   {incomplete, resetRow("com.example.removed", KindBundle)},
		"gone":              {resetIndex(), resetRow("com.example.removed", KindBundle)},
		"elsewhere":         {resetIndex(), resetRow("com.example.elsewhere", KindBundle)},
		"path client":       {resetIndex(), resetRow("/Applications/Alpha.app/Contents/MacOS/a", KindPath)},
		"unknown kind":      {resetIndex(), resetRow("com.example.alpha", KindUnknown)},
		"bidi override":     {resetIndex(), resetRow("com.example.\u202ealpha", KindBundle)},
		"nul":               {resetIndex(), resetRow("com.example.alpha\x00", KindBundle)},
		"bad utf8":          {resetIndex(), resetRow("com.example.\xffalpha", KindBundle)},
		"space":             {resetIndex(), resetRow("com.example.al pha", KindBundle)},
		"not described":     {resetIndex(), TCCRow{Service: "kTCCServiceMadeUp", Client: "com.example.alpha", Kind: KindBundle}},
		"not documented":    {resetIndex(), TCCRow{Service: "kTCCServiceWillow", Client: "com.example.alpha", Kind: KindBundle}},
	}
	for name, c := range cases {
		if r := oneRow(t, c.ix, c.row); r.Remove == RemoveTccutil {
			t.Errorf("%s: offered a reset: %+v", name, r)
		}
	}
}

func TestOddTextIsEscapedForDisplay(t *testing.T) {
	r := oneRow(t, resetIndex(), resetRow("com.example.\u202ealpha\x00\xff", KindBundle))
	if !r.Odd || r.Remove == RemoveTccutil {
		t.Fatalf("%+v", r)
	}
	if r.Shown != "com.example.\\u{202E}alpha\\u{0}\\xFF" {
		t.Errorf("shown: %q", r.Shown)
	}
	if !cleanText(r.Shown) {
		t.Error("the shown form still holds odd text")
	}
	if r.Section == SectionApp {
		t.Errorf("an odd id was tied: %+v", r)
	}
	if ok := oneRow(t, resetIndex(), resetRow("com.example.alpha", KindBundle)); ok.Odd || ok.Shown != "com.example.alpha" {
		t.Errorf("clean row: %+v", ok)
	}
}

func TestOddTextInAListedAppIsMarked(t *testing.T) {
	in := quietInputs(resetIndex())
	in.Location = listOK(SourceLocation, ListedApp{BundleID: "com.example.\u202ealpha", State: AuthAllowed})
	s := take(t, in)
	if len(s.Rows) != 1 || !s.Rows[0].Odd || s.Rows[0].Shown == s.Rows[0].Client || s.Rows[0].Remove == RemoveTccutil {
		t.Fatalf("%+v", s.Rows)
	}
}

func TestNoAppleAppIsGoneInTheSnapshot(t *testing.T) {
	r := oneRow(t, resetIndex(), resetRow("com.apple.Notes", KindBundle))
	if r.Section != SectionUntie || r.Why != WhyApple {
		t.Errorf("%+v", r)
	}
}

func TestEscapeAndCleanText(t *testing.T) {
	for _, s := range []string{"com.example.app", "/Applications/Caf\u00e9.app", "日本語"} {
		if !cleanText(s) || escapeText(s) != s {
			t.Errorf("%q must be clean", s)
		}
	}
	for _, s := range []string{"a\x00b", "a\u202eb", "a\xffb", "a\u200db", "a\nb", "a\u2066b"} {
		if cleanText(s) || !cleanText(escapeText(s)) || escapeText(s) == s {
			t.Errorf("%q must be escaped to %q", s, escapeText(s))
		}
	}
}
