//go:build preentest

package root

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/records"
)

// uw is the world of the uninstall tests: the world of the mover (fake system
// root, the person's Trash, the log of root), a fake launchd, the rows of the
// two system folders given by the test, a fake signer, and the person.
type uw struct {
	*mworld
	f *fakeLaunchd
	p Person
	m *Mover

	mu     sync.Mutex
	rows   []StartupRow
	agents []string
	agentX int
	signer *fakeBundleSigner
}

// fakeBundleSigner answers the facts of a bundle by its path, and what the check
// of a restored bundle says by path too.
type fakeBundleSigner struct {
	mu     sync.Mutex
	facts  map[string]codesig.Facts
	verify map[string]codesig.Facts
	asked  []string
}

func (s *fakeBundleSigner) Bundle(path string) (codesig.Facts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, "bundle "+path)
	if f, ok := s.facts[path]; ok {
		return f, nil
	}
	return codesig.Facts{Kind: codesig.Unknown}, nil
}

func (s *fakeBundleSigner) VerifyBundle(path string) (codesig.Facts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, "verify "+path)
	if f, ok := s.verify[path]; ok {
		return f, nil
	}
	return codesig.Facts{Kind: codesig.Unknown}, nil
}

func newUW(t *testing.T) *uw {
	t.Helper()
	w := newWorld(t)
	f := newFake(t, w)
	mw := mworldOf(t, w)
	p := personOf(t)
	m, err := NewMoverFor(mw.store, p)
	if err != nil {
		t.Fatal(err)
	}
	u := &uw{mworld: mw, f: f, p: p, m: m, signer: &fakeBundleSigner{facts: map[string]codesig.Facts{}, verify: map[string]codesig.Facts{}}}
	prev := readSystemRows
	readSystemRows = u.read
	t.Cleanup(func() { readSystemRows = prev })
	prevLoaded := agentLoadedNow
	agentLoadedNow = func(ctx context.Context, p Person, label string) string {
		u.mu.Lock()
		defer u.mu.Unlock()
		for _, r := range u.rows {
			if r.Kind == rowAgent && r.Label == label {
				return r.Loaded
			}
		}
		return "unknown"
	}
	t.Cleanup(func() { agentLoadedNow = prevLoaded })
	t.Cleanup(SetAgentBootoutForTest(func(ctx context.Context, uid uint32, label string) (int, string, error) {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.agents = append(u.agents, fmt.Sprintf("%d %s", uid, label))
		if u.agentX == 0 {
			// launchd took the request: the agent is gone from its list.
			for i := range u.rows {
				if u.rows[i].Kind == rowAgent && u.rows[i].Label == label {
					u.rows[i].Loaded = "no"
				}
			}
		}
		return u.agentX, "", nil
	}))
	t.Cleanup(SetBundleSignerForTest(u.signer))
	return u
}

func (u *uw) read(ctx context.Context, p Person) (startupList, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out startupList
	for _, r := range u.rows {
		out.rows = append(out.rows, rowFacts{row: r})
	}
	return out, nil
}

// app makes a bundle of an app in /Applications with some bytes in it.
func (u *uw) app(name, id string) string {
	u.t.Helper()
	u.install(name, id)
	p := filepath.Join(u.sys, "Applications", name+".app")
	u.write(filepath.Join(p, "Contents", "MacOS", name), strings.Repeat("x", 3000))
	return p
}

// jobRow is a row of the two system folders tied to an app by its id.
func jobRow(label, app, kind string) StartupRow {
	r := StartupRow{ID: "d1", Kind: kind, Scope: "system", Label: label, State: rowOK, App: app, Match: "id",
		Enabled: "on", Loaded: "yes", Running: "yes", Change: "administrator"}
	if kind == rowDaemon {
		r.Plist, r.Domain = "/Library/LaunchDaemons/"+label+".plist", domainSystem
	} else {
		r.Plist, r.Domain = "/Library/LaunchAgents/"+label+".plist", "gui"
	}
	return r
}

func (u *uw) setRows(rows ...StartupRow) {
	u.mu.Lock()
	u.rows = rows
	u.mu.Unlock()
}

// run begins a root run and returns its context: the requests of a run carry it.
func (u *uw) run() context.Context {
	u.t.Helper()
	ctx, end, err := u.m.Begin(context.Background())
	if err != nil {
		u.t.Fatal(err)
	}
	u.t.Cleanup(end)
	return ctx
}

func identOf(t *testing.T, p string) Identity {
	t.Helper()
	st := statOf(t, p)
	return identityOfStat(&st)
}

func (u *uw) bundleReq(p, id string) BundleRequest {
	u.t.Helper()
	return BundleRequest{Path: u.logical(p), Identity: identOf(u.t, p), App: id, AppIdentity: identOf(u.t, p),
		ExpectedOwners: []string{"any"}, NeedRestore: true}
}

func wantMoveErr(t *testing.T, err error, state, reason string) *MoveError {
	t.Helper()
	return wantMoveError(t, err, state, reason)
}

// ---- step 4: the stops ----

// Mutation caught: a stop is run on the word of the plan, or in another domain,
// or for another user.
func TestStopJobsStopsWhatAFreshReadTiesAndNothingElse(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	u.daemon("us.zoom.ZoomDaemon.plist", "us.zoom.ZoomDaemon")
	u.loaded["us.zoom.ZoomDaemon"] = true
	u.write(u.lib("LaunchAgents", "us.zoom.agent.plist"), plistXML("Label", "us.zoom.agent"))
	other := jobRow("com.other.thing", "com.other.app", rowDaemon) // another app's job: not stopped
	u.setRows(jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon), jobRow("us.zoom.agent", "us.zoom.xos", rowAgent), other)
	res, err := u.m.StopJobs(context.Background(), StopRequest{App: "us.zoom.xos", AppPath: u.logical(bundle),
		Labels: []string{"us.zoom.agent", "us.zoom.ZoomDaemon"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stopped) != 2 || res.Stopped[0] != "us.zoom.ZoomDaemon" || res.Stopped[1] != "us.zoom.agent" {
		t.Errorf("stopped %v", res.Stopped)
	}
	if got := strings.Join(u.f.changes(), " | "); got != "bootout system/us.zoom.ZoomDaemon" {
		t.Errorf("launchctl %s", got)
	}
	if want := fmt.Sprintf("%d us.zoom.agent", u.p.UID()); len(u.agents) != 1 || u.agents[0] != want {
		t.Errorf("agent stops %v, want %q", u.agents, want)
	}
	u.wantLines("stop-daemon:asked:", "stop-daemon:done:", "stop-agent:asked:", "stop-agent:done:")
}

// Mutation caught: the labels of the plan are trusted. Whatever differs from
// the fresh read stops nothing, with the reason; a locked job stops the app.
func TestStopJobsRefusesWhatDiffersFromTheFreshRead(t *testing.T) {
	cases := map[string]struct {
		rows   func(u *uw) []StartupRow
		labels []string
		reason string
	}{
		"the plan names a job that is not tied": {func(u *uw) []StartupRow { return nil }, []string{"us.zoom.ZoomDaemon"}, ReasonChanged},
		"the read ties a job the plan did not name": {func(u *uw) []StartupRow {
			return []StartupRow{jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon)}
		}, nil, ReasonChanged},
		"a job of another app is named": {func(u *uw) []StartupRow {
			return []StartupRow{jobRow("us.zoom.ZoomDaemon", "com.other.app", rowDaemon)}
		}, []string{"us.zoom.ZoomDaemon"}, ReasonChanged},
		"a job of several apps": {func(u *uw) []StartupRow {
			r := jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon)
			r.Apps = []string{"us.zoom.xos", "com.other.app"}
			return []StartupRow{r}
		}, []string{"us.zoom.ZoomDaemon"}, ReasonChanged},
		"tied by name only": {func(u *uw) []StartupRow {
			r := jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon)
			r.Match = "declared"
			return []StartupRow{r}
		}, []string{"us.zoom.ZoomDaemon"}, ReasonChanged},
		"a locked job of the system domain": {func(u *uw) []StartupRow {
			r := jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon)
			r.Locks, r.WhyNot = []string{"this-session"}, "this-session"
			return []StartupRow{r}
		}, []string{"us.zoom.ZoomDaemon"}, ReasonStartupLocked},
		"a job of another app's folder": {func(u *uw) []StartupRow {
			r := jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon)
			r.AppPath = "/Applications/Other.app"
			return []StartupRow{r}
		}, []string{"us.zoom.ZoomDaemon"}, ReasonChanged},
		"a label that cannot be named": {func(u *uw) []StartupRow { return nil }, []string{"../x"}, ReasonBadLabel},
		"a label twice": {func(u *uw) []StartupRow {
			return []StartupRow{jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon)}
		}, []string{"us.zoom.ZoomDaemon", "us.zoom.ZoomDaemon"}, ReasonBadLabel},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUW(t)
			bundle := u.app("Zoom", "us.zoom.xos")
			u.daemon("us.zoom.ZoomDaemon.plist", "us.zoom.ZoomDaemon")
			u.loaded["us.zoom.ZoomDaemon"] = true
			u.setRows(c.rows(u)...)
			_, err := u.m.StopJobs(context.Background(), StopRequest{App: "us.zoom.xos", AppPath: u.logical(bundle), Labels: c.labels})
			wantMoveErr(t, err, StateRefused, c.reason)
			if u.f.changesAny() || len(u.agents) != 0 || len(u.lines()) != 0 {
				t.Errorf("something was stopped or written: %v %v", u.f.changes(), u.lines())
			}
		})
	}
}

// Mutation caught: a failed stop does not end the request, or its line that
// cannot be written does not.
func TestStopJobsAFailedStopOrALogThatFailsEndsIt(t *testing.T) {
	setup := func(t *testing.T) (*uw, StopRequest) {
		u := newUW(t)
		bundle := u.app("Zoom", "us.zoom.xos")
		u.daemon("us.zoom.ZoomDaemon.plist", "us.zoom.ZoomDaemon")
		u.daemon("us.zoom.Second.plist", "us.zoom.Second")
		u.loaded["us.zoom.ZoomDaemon"], u.loaded["us.zoom.Second"] = true, true
		u.setRows(jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon), jobRow("us.zoom.Second", "us.zoom.xos", rowDaemon))
		return u, StopRequest{App: "us.zoom.xos", AppPath: u.logical(bundle), Labels: []string{"us.zoom.Second", "us.zoom.ZoomDaemon"}}
	}
	t.Run("a stop fails", func(t *testing.T) {
		u, req := setup(t)
		u.f.fail["bootout"] = 5
		res, err := u.m.StopJobs(context.Background(), req)
		wantMoveErr(t, err, StateFailed, ReasonStopFailed)
		if len(res.Stopped) != 0 || strings.Count(strings.Join(u.f.changes(), "|"), "bootout") != 1 {
			t.Errorf("the second stop was tried: %v", u.f.changes())
		}
	})
	t.Run("the line of a stop cannot be written", func(t *testing.T) {
		u, req := setup(t)
		u.store.failState = records.RootDone
		res, err := u.m.StopJobs(context.Background(), req)
		wantMoveErr(t, err, StateFailed, ReasonLogFailed)
		if len(res.Stopped) != 1 || strings.Count(strings.Join(u.f.changes(), "|"), "bootout") != 1 {
			t.Errorf("stopped %v, launchctl %v", res.Stopped, u.f.changes())
		}
	})
	t.Run("an agent stop fails", func(t *testing.T) {
		u, _ := setup(t)
		bundle := filepath.Join(u.sys, "Applications", "Zoom.app")
		u.write(u.lib("LaunchAgents", "us.zoom.agent.plist"), plistXML("Label", "us.zoom.agent"))
		u.setRows(jobRow("us.zoom.agent", "us.zoom.xos", rowAgent))
		u.agentX = 3
		_, err := u.m.StopJobs(context.Background(), StopRequest{App: "us.zoom.xos", AppPath: u.logical(bundle), Labels: []string{"us.zoom.agent"}})
		wantMoveErr(t, err, StateFailed, ReasonStopFailed)
	})
}

// A dry run says what it would stop and stops nothing, writes nothing, and a job
// that is not loaded needs no stop.
func TestStopJobsDryRunAndAJobThatIsNotLoaded(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	u.daemon("us.zoom.ZoomDaemon.plist", "us.zoom.ZoomDaemon")
	u.loaded["us.zoom.ZoomDaemon"] = true
	idle := jobRow("us.zoom.idle", "us.zoom.xos", rowDaemon)
	idle.Loaded = "no"
	u.write(u.lib("LaunchAgents", "us.zoom.agent.plist"), plistXML("Label", "us.zoom.agent"))
	u.setRows(jobRow("us.zoom.ZoomDaemon", "us.zoom.xos", rowDaemon), idle, jobRow("us.zoom.agent", "us.zoom.xos", rowAgent))
	req := StopRequest{App: "us.zoom.xos", AppPath: u.logical(bundle), Labels: []string{"us.zoom.ZoomDaemon", "us.zoom.agent", "us.zoom.idle"}, DryRun: true}
	res, err := u.m.StopJobs(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(res.Steps, "\n")
	for _, want := range []string{"bootout system/us.zoom.ZoomDaemon", fmt.Sprintf("bootout gui/%d/us.zoom.agent", u.p.UID()), "keeps running for other users", "us.zoom.idle is not loaded"} {
		if !strings.Contains(text, want) {
			t.Errorf("steps lack %q:\n%s", want, text)
		}
	}
	if u.f.changesAny() || len(u.agents) != 0 || len(u.lines()) != 0 {
		t.Error("a dry run changed or wrote something")
	}
	req.DryRun = false
	res, err = u.m.StopJobs(context.Background(), req)
	if err != nil || len(res.NotLoaded) != 1 || res.NotLoaded[0] != "us.zoom.idle" || len(res.Stopped) != 2 {
		t.Errorf("%+v %v", res, err)
	}
}

// ---- step 5: the bundle ----

func readPre(t *testing.T, u *uw, id string) preRecord {
	t.Helper()
	data, err := u.store.GetRestore(id, "pre")
	if err != nil {
		t.Fatal(err)
	}
	var pre preRecord
	if err := json.Unmarshal(data, &pre); err != nil {
		t.Fatal(err)
	}
	return pre
}

// Mutation caught: the signing facts are not in the record, or the team id gets
// out of root's record.
func TestMoveBundleKeepsTheSigningInTheRecordAndTheTeamOnlyThere(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	const team = "ZQTEAM7777"
	f := codesig.FactsForTest(codesig.DeveloperID, "us.zoom.xos", "ab12cd", "Zoom Video Communications", team)
	u.signer.facts[bundle] = f
	u.signer.verify[bundle] = f
	res, err := u.m.MoveBundle(context.Background(), u.bundleReq(bundle, "us.zoom.xos"))
	if err != nil {
		t.Fatal(err)
	}
	if exists(bundle) || len(u.trashNames()) != 1 || res.ID == "" || !res.Restorable {
		t.Fatalf("result %+v", res)
	}
	pre := readPre(t, u, res.ID)
	if pre.Signing == nil || pre.Signing.Kind != "developer-id" || pre.Signing.Identifier != "us.zoom.xos" || pre.Signing.CDHash != "ab12cd" ||
		pre.Signing.SignedBy != "Zoom Video Communications" || !pre.Signing.Valid {
		t.Errorf("the record has %+v", pre.Signing)
	}
	// The team id has one place: root's record. It is in the bytes of the record
	// and in no result, line, restore answer or error.
	if pre.Signing.Team != team {
		t.Errorf("the record does not hold the team id")
	}
	data, _ := u.store.GetRestore(res.ID, "pre")
	if !strings.Contains(string(data), team) {
		t.Error("the bytes of the record do not hold the team id")
	}
	rr, rerr := u.m.Restore(context.Background(), res.ID, Options{})
	if rerr != nil {
		t.Fatal(rerr)
	}
	everything := fmt.Sprintf("%+v %+v %v", res, rr, rerr)
	for _, l := range readRoot(t, u.mworld) {
		everything += fmt.Sprintf(" %+v", l)
	}
	// An error path of the same bundle: the system refuses the rename.
	again := u.app("Zoom", "us.zoom.xos")
	u.signer.facts[again] = f
	prev := renameat
	renameat = func(int, string, int, string, uint32) error { return unix.EPERM }
	_, eerr := u.m.MoveBundle(context.Background(), u.bundleReq(again, "us.zoom.xos"))
	renameat = prev
	if eerr == nil {
		t.Fatal("the refused rename gave no error")
	}
	everything += " " + eerr.Error()
	for _, l := range readRoot(t, u.mworld) {
		everything += fmt.Sprintf(" %+v", l)
	}
	if strings.Contains(everything, team) {
		t.Errorf("the team id is in a result, line or error")
	}
	// A bundle whose signature cannot be read is moved all the same, as unknown.
	other := u.app("Plain", "com.example.plain")
	res, err = u.m.MoveBundle(context.Background(), u.bundleReq(other, "com.example.plain"))
	if err != nil {
		t.Fatal(err)
	}
	if pre := readPre(t, u, res.ID); pre.Signing == nil || pre.Signing.Kind != "unknown" || pre.Signing.Team != "" {
		t.Errorf("unknown signing %+v", pre.Signing)
	}
}

// Mutation caught: any one of the checks of part 4 section 6 is not made again
// by the root engine.
func TestMoveBundleChecksEverythingAgain(t *testing.T) {
	type tc struct {
		setup  func(u *uw, p string) BundleRequest
		reason string
	}
	cases := map[string]tc{
		"the id read again is another": {func(u *uw, p string) BundleRequest {
			r := u.bundleReq(p, "us.zoom.xos")
			r.App = "us.zoom.other"
			return r
		}, ReasonChanged},
		"the bundle has no id": {func(u *uw, p string) BundleRequest {
			os.Remove(filepath.Join(p, "Contents", "Info.plist"))
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonNoID},
		"the identity is not the plan's": {func(u *uw, p string) BundleRequest {
			r := u.bundleReq(p, "us.zoom.xos")
			r.Identity.Ino++
			return r
		}, ReasonChanged},
		"the bundle was swapped": {func(u *uw, p string) BundleRequest {
			r := u.bundleReq(p, "us.zoom.xos")
			os.Rename(p, p+".old")
			u.install("Zoom", "us.zoom.xos")
			return r
		}, ReasonChanged},
		"Apple's": {func(u *uw, p string) BundleRequest {
			u.install("Zoom", "com.apple.thing")
			return u.bundleReq(p, "com.apple.thing")
		}, ReasonApple},
		"Preen": {func(u *uw, p string) BundleRequest {
			u.install("Zoom", apps.PreenID)
			return u.bundleReq(p, apps.PreenID)
		}, ReasonPreen},
		"it holds the running engine": {func(u *uw, p string) BundleRequest {
			t := u.t
			t.Cleanup(SetSelfExeForTest(filepath.Join(p, "Contents", "MacOS", "Zoom")))
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonPreen},
		"it holds a system extension": {func(u *uw, p string) BundleRequest {
			u.write(filepath.Join(p, "Contents", "Library", "SystemExtensions", "x.systemextension", "Contents", "Info.plist"), "x")
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonSystemExtension},
		"macOS keeps it": {func(u *uw, p string) BundleRequest {
			u.t.Cleanup(apps.SetFileFlagsForTest(func(path string) (uint32, error) {
				if path == p || strings.HasSuffix(path, "/Zoom.app") {
					return apps.RestrictedFlagForTest, nil
				}
				return 0, nil
			}))
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonMacOS},
		"it is on a volume macOS keeps": {func(u *uw, p string) BundleRequest {
			u.t.Cleanup(apps.SetVolumeForTest(func(path string) (apps.VolumeInfo, error) {
				return apps.VolumeInfo{ID: "system", Mount: "/"}, nil
			}))
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonMacOS},
		"it is below /System": {func(u *uw, p string) BundleRequest {
			r := u.bundleReq(p, "us.zoom.xos")
			r.Path = "/System/Applications/Zoom.app"
			return r
		}, ReasonBadPath},
		"it is not below /Applications": {func(u *uw, p string) BundleRequest {
			r := u.bundleReq(p, "us.zoom.xos")
			r.Path = "/Applications/Zoom.app/Contents/Frameworks/X.app/../../.."
			return r
		}, ReasonBadPath},
		"a program of it runs": {func(u *uw, p string) BundleRequest {
			u.exes = []string{"/Applications/Zoom.app/Contents/MacOS/Zoom"}
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonAppRunning},
		"a process cannot be inspected": {func(u *uw, p string) BundleRequest {
			u.unreadable = 1
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonAppRunning},
		"the processes cannot be listed": {func(u *uw, p string) BundleRequest {
			u.procErr = os.ErrPermission
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonAppRunning},
		"a hard link inside": {func(u *uw, p string) BundleRequest {
			os.Link(filepath.Join(p, "Contents", "MacOS", "Zoom"), filepath.Join(u.sys, "second"))
			return u.bundleReq(p, "us.zoom.xos")
		}, ReasonHardLinks},
		"a link instead of the bundle": {func(u *uw, p string) BundleRequest {
			r := u.bundleReq(p, "us.zoom.xos")
			os.Rename(p, p+".real")
			os.Symlink(p+".real", p)
			return r
		}, ReasonUnreadable},
		"the id is not one the entry expects as owner": {func(u *uw, p string) BundleRequest {
			r := u.bundleReq(p, "us.zoom.xos")
			r.ExpectedOwners = []string{"_nobody"}
			return r
		}, ReasonOwnerUnexpected},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUW(t)
			p := u.app("Zoom", "us.zoom.xos")
			req := c.setup(u, p)
			before := sysTree(u)
			_, err := u.m.MoveBundle(context.Background(), req)
			var me *MoveError
			if !errors.As(err, &me) || me.Reason != c.reason {
				t.Fatalf("error %v, want reason %s", err, c.reason)
			}
			if me.State != StateRefused && me.State != StateFailed {
				t.Errorf("state %s", me.State)
			}
			if len(u.trashNames()) != 0 {
				t.Errorf("something is in the Trash: %v", u.trashNames())
			}
			if strings.Join(before, "\n") != strings.Join(sysTree(u), "\n") && name != "a link instead of the bundle" && name != "the bundle was swapped" {
				t.Error("the tree changed")
			}
		})
	}
}

// sysTree lists the fake system root with kinds and sizes: what a refusal must
// not change (root's log is elsewhere).
func sysTree(u *uw) []string {
	var out []string
	filepath.WalkDir(u.sys, func(p string, d os.DirEntry, err error) error {
		if fi, e := os.Lstat(p); err == nil && e == nil {
			out = append(out, fmt.Sprintf("%s %s %d", p, fi.Mode(), fi.Size()))
		}
		return nil
	})
	return out
}

// Another person's bundle is refused, and so is a dry run of any of these
// without a line.
func TestMoveBundleRefusesAnotherPersonsAppAndTheDryRunWritesNothing(t *testing.T) {
	u := newUW(t)
	p := u.app("Zoom", "us.zoom.xos")
	other, err := NewPersonForTest(u.p.UID()+1, u.p.GID(), "other", personHome)
	if err != nil {
		t.Fatal(err)
	}
	om, err := NewMoverFor(u.store, other)
	if err != nil {
		t.Fatal(err)
	}
	_, err = om.MoveBundle(context.Background(), u.bundleReq(p, "us.zoom.xos"))
	wantMoveErr(t, err, StateRefused, ReasonOtherPerson)
	lines := u.lines()
	if len(lines) != 1 || lines[0] != "uninstall-bundle:refused:other-person" {
		t.Errorf("lines %v", lines)
	}
	// A dry run of a good bundle writes and moves nothing, and says what it would do.
	r := u.bundleReq(p, "us.zoom.xos")
	r.DryRun = true
	res, err := u.m.MoveBundle(context.Background(), r)
	if err != nil || len(res.Steps) == 0 || !res.Restorable || !exists(p) || len(u.lines()) != 1 {
		t.Errorf("dry run %+v %v lines %v", res, err, u.lines())
	}
	// A dry run that is refused writes no line either.
	r.App = "other.id"
	if _, err := u.m.MoveBundle(context.Background(), r); err == nil || len(u.lines()) != 1 {
		t.Errorf("refused dry run: %v lines %v", err, u.lines())
	}
}

// Mutation caught: a rename that the system refuses is reported as an ordinary
// failure, or as App Management when Preen has no Full Disk Access.
func TestAnAppManagementRefusalIsToldAsOneOnlyWithFullDiskAccess(t *testing.T) {
	for _, fda := range []bool{true, false} {
		t.Run(fmt.Sprintf("full disk access %v", fda), func(t *testing.T) {
			u := newUW(t)
			p := u.app("Zoom", "us.zoom.xos")
			t.Cleanup(SetFullDiskAccessForTest(fda))
			prev := renameat
			renameat = func(int, string, int, string, uint32) error { return unix.EPERM }
			defer func() { renameat = prev }()
			_, err := u.m.MoveBundle(context.Background(), u.bundleReq(p, "us.zoom.xos"))
			if fda {
				me := wantMoveErr(t, err, StateFailed, ReasonAppManagement)
				if me.Detail != AppManagementText || !strings.Contains(me.Detail, "Privacy and Security, App Management") {
					t.Errorf("detail %q", me.Detail)
				}
			} else {
				wantMoveErr(t, err, StateFailed, ReasonMoveDenied)
			}
			if !exists(p) || len(u.trashNames()) != 0 {
				t.Error("something moved")
			}
		})
	}
}

// ---- Restore of a bundle ----

// Mutation caught: the check after a Restore says the wrong thing, or the team
// id reaches the sentence.
func TestRestoreOfABundleChecksTheSignature(t *testing.T) {
	cases := map[string]struct {
		was    codesig.Facts
		after  codesig.Facts
		want   string
		wantID string
	}{
		"it checks out": {
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.xos", CDHash: "ab12", Valid: true},
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.xos", CDHash: "ab12", Valid: true},
			SignatureOK, "ok"},
		"another hash": {
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.xos", CDHash: "ab12", Valid: true},
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.xos", CDHash: "ffff", Valid: true},
			SignatureMismatch, "mismatch"},
		"another identifier": {
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.xos", CDHash: "ab12", Valid: true},
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.other", CDHash: "ab12", Valid: true},
			SignatureMismatch, "mismatch"},
		"it does not verify": {
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.xos", CDHash: "ab12", Valid: true},
			codesig.Facts{Kind: codesig.Broken, Identifier: "us.zoom.xos", CDHash: "ab12", Valid: false},
			SignatureMismatch, "mismatch"},
		"the check cannot say": {
			codesig.Facts{Kind: codesig.DeveloperID, Identifier: "us.zoom.xos", CDHash: "ab12", Valid: true},
			codesig.Facts{Kind: codesig.Unknown},
			SignatureMismatch, "mismatch"},
		"it was not signed": {
			codesig.Facts{Kind: codesig.Unsigned},
			codesig.Facts{Kind: codesig.Unsigned},
			signatureNone, "unsigned"},
		"it could not be read when it was moved": {
			codesig.Facts{Kind: codesig.Unknown},
			codesig.Facts{Kind: codesig.Unknown},
			SignatureUnread, "unknown"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUW(t)
			p := u.app("Zoom", "us.zoom.xos")
			u.signer.facts[p] = c.was
			u.signer.verify[p] = c.after
			res, err := u.m.MoveBundle(context.Background(), u.bundleReq(p, "us.zoom.xos"))
			if err != nil {
				t.Fatal(err)
			}
			rr, err := u.m.Restore(context.Background(), res.ID, Options{})
			if err != nil || rr.State != StateDone {
				t.Fatalf("restore %+v %v", rr, err)
			}
			if !exists(p) || rr.Signature != c.wantID || !strings.Contains(rr.Detail, c.want) {
				t.Errorf("signature %q detail %q", rr.Signature, rr.Detail)
			}
			// The restored bundle was the one that was verified.
			if c.wantID != "unsigned" && c.wantID != "unknown" && !strings.Contains(strings.Join(u.signer.asked, "|"), "verify "+p) {
				t.Errorf("signer asked %v", u.signer.asked)
			}
		})
	}
}

// The dry run says that a bundle with extended attributes may not check out after
// a Restore, and that Restore is not available above the bounds and why.
func TestTheDryRunOfABundleSaysWhatRestoreCannotDo(t *testing.T) {
	u := newUW(t)
	p := u.app("Zoom", "us.zoom.xos")
	if err := unix.Setxattr(filepath.Join(p, "Contents", "MacOS", "Zoom"), "com.apple.quarantine", []byte("x"), 0); err != nil {
		t.Skipf("extended attributes are not available here: %v", err)
	}
	r := u.bundleReq(p, "us.zoom.xos")
	r.DryRun = true
	res, err := u.m.MoveBundle(context.Background(), r)
	if err != nil || !res.Attributes || !strings.Contains(res.Detail, "a restored copy may not check out") {
		t.Errorf("attributes: %+v %v", res, err)
	}
	// Above the entry bound, Restore is not available and the dry run says why.
	prev := maxRecordEntries
	maxRecordEntries = 2
	defer func() { maxRecordEntries = prev }()
	res, err = u.m.MoveBundle(context.Background(), r)
	if err != nil || res.Restorable || !strings.Contains(res.Detail, "Restore would not be available") || res.Why == "" {
		t.Errorf("over the bound: %+v %v", res, err)
	}
	// With NeedRestore the real move then refuses, and moves nothing.
	r.DryRun = false
	_, err = u.m.MoveBundle(context.Background(), r)
	wantMoveErr(t, err, StateRefused, ReasonChanged)
	if !exists(p) {
		t.Error("the bundle moved")
	}
}

// The set-id bits of a bundle's own program are put back after the last rename:
// not on the copy that is built, and again on the restored one.
func TestRestorePutsSetIDBitsBackOnlyAfterTheLastRename(t *testing.T) {
	u := newUW(t)
	p := u.app("Zoom", "us.zoom.xos")
	tool := filepath.Join(p, "Contents", "MacOS", "helper")
	u.write(tool, "tool")
	if err := os.Chmod(tool, os.ModeSetuid|0o755); err != nil {
		t.Fatal(err)
	}
	// The files are the person's own for the survey (a set-id program that is not
	// the person's is refused).
	prevUID := entryUID
	entryUID = func(*unix.Stat_t) uint32 { return uint32(os.Getuid()) }
	defer func() { entryUID = prevUID }()
	res, err := u.m.MoveBundle(context.Background(), u.bundleReq(p, "us.zoom.xos"))
	if err != nil {
		t.Fatal(err)
	}
	// The hand-over cleared the bit in the Trash.
	if st := statOf(t, filepath.Join(u.trashPath("Zoom.app"), "Contents", "MacOS", "helper")); st.Mode&unix.S_ISUID != 0 {
		t.Error("the set-id bit was still set in the Trash")
	}
	var atRename os.FileMode
	var seen, found bool
	u.hookStep(t, func(stage string) {
		if stage != "rename" {
			return
		}
		seen = true
		// Right before the last rename the copy in the staging folder has no set-id
		// bit anywhere.
		filepath.WalkDir(u.sys, func(path string, d os.DirEntry, err error) error {
			if err == nil && filepath.Base(path) == "helper" && strings.Contains(path, "/restoring/") {
				if fi, e := os.Lstat(path); e == nil {
					atRename, found = fi.Mode(), true
				}
			}
			return nil
		})
	})
	rr, err := u.m.Restore(context.Background(), res.ID, Options{})
	if err != nil || rr.State != StateDone {
		t.Fatalf("restore %+v %v", rr, err)
	}
	if !seen || !found {
		t.Fatalf("the moment before the rename was not seen (seen %v, found the copy %v)", seen, found)
	}
	if atRename&os.ModeSetuid != 0 {
		t.Error("the copy had the set-id bit before the last rename")
	}
	if st := statOf(t, tool); st.Mode&unix.S_ISUID == 0 {
		t.Errorf("the set-id bit was not put back: %o (%s)", st.Mode, rr.Detail)
	}
}

// hookStep sets the hook of the moments of a Restore.
func (u *uw) hookStep(t *testing.T, f func(stage string)) {
	t.Helper()
	seamMu.Lock()
	prev := stepHook
	stepHook = f
	seamMu.Unlock()
	t.Cleanup(func() { seamMu.Lock(); stepHook = prev; seamMu.Unlock() })
}

// ---- step 6: the files under /Library ----

func (u *uw) partReq(path, id, app string) PartRequest {
	u.t.Helper()
	return PartRequest{Path: u.logical(path), Identity: identOf(u.t, path), ID: id, App: app, ExpectedOwners: []string{"any"}, NeedRestore: true}
}

// A file of an app is moved only once the app is gone, with the evidence of
// part 5 read fresh; the helper tool goes after the plist that names it.
func TestMovePartAfterTheBundleWithTheEvidenceOfPart5(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	helper := u.lib("PrivilegedHelperTools", "us.zoom.xos.helper")
	u.write(helper, "#!/bin/sh\n")
	plist := u.lib("LaunchDaemons", "us.zoom.xos.helper.plist")
	u.write(plist, daemonXML("us.zoom.xos.helper", `<key>ProgramArguments</key><array><string>/Library/PrivilegedHelperTools/us.zoom.xos.helper</string></array>`))
	support := u.lib("Application Support", "us.zoom.xos")
	u.write(filepath.Join(support, "data"), "d") // changed just now: no rule about recent changes for an app's own folder
	siblings := []string{u.logical(plist), u.logical(helper), u.logical(support)}
	idle := jobRow("us.zoom.xos.helper", "us.zoom.xos", rowDaemon)
	idle.Loaded = "no"
	u.setRows(idle)
	ctx := u.run()
	pr := func(path, id string) PartRequest {
		r := u.partReq(path, id, "us.zoom.xos")
		r.Siblings, r.AppPath = siblings, u.logical(bundle)
		return r
	}
	// While the bundle is there the app is not gone: refused, and a dry run (made
	// before the bundle moves) passes.
	if _, err := u.m.MovePart(ctx, pr(plist, "us.zoom.xos.helper")); err == nil {
		t.Fatal("a plist moved while the app was installed")
	} else {
		wantMoveErr(t, err, StateRefused, ReasonBundleNotMoved)
	}
	for _, c := range []struct{ path, id string }{{plist, "us.zoom.xos.helper"}, {helper, "us.zoom.xos"}, {support, "us.zoom.xos"}} {
		r := pr(c.path, c.id)
		r.DryRun = true
		res, err := u.m.MovePart(ctx, r)
		if err != nil || !res.Restorable || len(res.Steps) == 0 {
			t.Errorf("dry run of %s: %+v %v", c.path, res, err)
		}
	}
	// The bundle moves; the files follow, the plist first.
	if _, err := u.m.MoveBundle(ctx, u.bundleReq(bundle, "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, id string }{{plist, "us.zoom.xos.helper"}, {helper, "us.zoom.xos"}, {support, "us.zoom.xos"}} {
		res, err := u.m.MovePart(ctx, pr(c.path, c.id))
		if err != nil || res.ID == "" || !res.Restorable || exists(c.path) {
			t.Fatalf("%s: %+v %v", c.path, res, err)
		}
	}
	if n := len(u.trashNames()); n != 4 {
		t.Errorf("the Trash holds %v", u.trashNames())
	}
}

// Mutation caught: the evidence of part 5 is dropped for a file of an app.
func TestMovePartRefusals(t *testing.T) {
	type tc struct {
		setup  func(u *uw) (path, id string, req func(*PartRequest))
		reason string
	}
	gone := func(u *uw) {}
	cases := map[string]tc{
		"the id is Apple's": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			p := u.lib("Application Support", "com.apple.thing")
			u.write(filepath.Join(p, "x"), "x")
			return p, "com.apple.thing", nil
		}, ReasonApple},
		"the name is not named by the id": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			p := u.lib("Application Support", "us.zoom.xos.other")
			u.write(filepath.Join(p, "x"), "x")
			return p, "us.zoom.xos", nil
		}, ReasonWrongName},
		"the app is installed": {func(u *uw) (string, string, func(*PartRequest)) {
			u.install("Zoom copy", "us.zoom.xos")
			p := u.lib("Application Support", "us.zoom.xos")
			u.write(filepath.Join(p, "x"), "x")
			return p, "us.zoom.xos", nil
		}, ReasonInstalled},
		"a daemon whose program is still there": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			u.write(filepath.Join(u.sys, "usr/local/bin/zoomd"), "x")
			p := u.lib("LaunchDaemons", "us.zoom.xos.plist")
			u.write(p, daemonXML("us.zoom.xos", programKeys("/usr/local/bin/zoomd")))
			return p, "us.zoom.xos", nil
		}, ReasonProgramPresent},
		"a helper tool that another daemon names": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			p := u.lib("PrivilegedHelperTools", "us.zoom.xos")
			u.write(p, "x")
			u.write(u.lib("LaunchDaemons", "com.other.daemon.plist"), daemonXML("com.other.daemon", programKeys("/Library/PrivilegedHelperTools/us.zoom.xos")))
			return p, "us.zoom.xos", nil
		}, ReasonHelperInUse},
		"a helper tool that runs": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			p := u.lib("PrivilegedHelperTools", "us.zoom.xos")
			u.write(p, "x")
			u.exes = []string{"/Library/PrivilegedHelperTools/us.zoom.xos"}
			return p, "us.zoom.xos", nil
		}, ReasonHelperRunning},
		"the file is not the one the plan saw": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			p := u.lib("Application Support", "us.zoom.xos")
			u.write(filepath.Join(p, "x"), "x")
			return p, "us.zoom.xos", func(r *PartRequest) { r.Identity.Ino++ }
		}, ReasonChanged},
		"the id of the app is installed under another name": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			u.install("Other", "us.zoom.xos.client")
			p := u.lib("Application Support", "us.zoom.xos")
			u.write(filepath.Join(p, "x"), "x")
			return p, "us.zoom.xos", nil
		}, ReasonInstalled},
		"the app named by the plan is not the one this run moved": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			u.install("Zoom2", "us.zoom.app2")
			p := u.lib("Application Support", "us.zoom.xos")
			u.write(filepath.Join(p, "x"), "x")
			return p, "us.zoom.xos", func(r *PartRequest) { r.App = "us.zoom.app2" }
		}, ReasonBundleNotMoved},
		"a link": {func(u *uw) (string, string, func(*PartRequest)) {
			gone(u)
			u.write(filepath.Join(u.sys, "opt", "x"), "x")
			p := u.lib("Application Support", "us.zoom.xos")
			os.Symlink(filepath.Join(u.sys, "opt", "x"), p)
			return p, "us.zoom.xos", func(r *PartRequest) { r.Identity = Identity{Dev: 1, Ino: 1} }
		}, ReasonLink},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUW(t)
			bundle := u.app("Zoom", "us.zoom.xos")
			ctx := u.run()
			// This run moved the bundle, so the app is gone unless the case says
			// that something else carries its id.
			if _, err := u.m.MoveBundle(ctx, u.bundleReq(bundle, "us.zoom.xos")); err != nil {
				t.Fatal(err)
			}
			path, id, mod := c.setup(u)
			req := u.partReq(path, id, "us.zoom.xos")
			if mod != nil {
				mod(&req)
			}
			_, err := u.m.MovePart(ctx, req)
			var me *MoveError
			if !errors.As(err, &me) || me.Reason != c.reason {
				t.Fatalf("error %v, want reason %s", err, c.reason)
			}
			if n := len(u.trashNames()); n != 1 {
				t.Errorf("something moved besides the bundle: %v", u.trashNames())
			}
		})
	}
}

// A leftover stands alone and keeps every rule of part 5, the one about recent
// changes included.
func TestMovePartOfALeftoverKeepsPart5WholeAndNeedsNoApp(t *testing.T) {
	u := newUW(t)
	p := u.lib("Application Support", "com.gone.app")
	u.write(filepath.Join(p, "x"), "x")
	r := u.partReq(p, "com.gone.app", "")
	r.Leftover = true
	// Changed lately: refused.
	if _, err := u.m.MovePart(context.Background(), r); err == nil {
		t.Fatal("a recent folder moved")
	} else {
		wantMoveErr(t, err, StateRefused, ReasonTooRecent)
	}
	u.ageSupport()
	r = u.partReq(p, "com.gone.app", "") // ageing the times moves the birth time too: the scan would have seen this
	r.Leftover = true
	res, err := u.m.MovePart(context.Background(), r)
	if err != nil || res.ID == "" || exists(p) {
		t.Errorf("%+v %v", res, err)
	}
	// An installed app's id is not a leftover.
	q := u.lib("Application Support", "com.here.app")
	u.write(filepath.Join(q, "x"), "x")
	u.install("Here", "com.here.app")
	u.ageSupport()
	r2 := u.partReq(q, "com.here.app", "")
	r2.Leftover = true
	if _, err := u.m.MovePart(context.Background(), r2); err == nil {
		t.Error("the files of an installed app moved as a leftover")
	}
	// Neither id nor app: refused before anything is read.
	if _, err := u.m.MovePart(context.Background(), PartRequest{Path: "/Library/x"}); err == nil {
		t.Error("a part with no id")
	}
}

// A bundle and a support folder go to the Trash with their bytes. The whole chain
// is walked by TestTheWholeUninstallOnlyEverRenames; the source side of the claim is
// TestTheNewActionsNeverUnlinkAnItemInTheSource.
func TestTheNewActionsNeverUnlinkAnItem(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	u.write(u.lib("Application Support", "us.zoom.xos", "data"), "keep")
	ctx := u.run()
	if _, err := u.m.MoveBundle(ctx, u.bundleReq(bundle, "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	if _, err := u.m.MovePart(ctx, u.partReq(u.lib("Application Support", "us.zoom.xos"), "us.zoom.xos", "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	filepath.WalkDir(filepath.Join(u.home, ".Trash"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			found[filepath.Base(p)] = string(b)
		}
		return nil
	})
	if found["data"] != "keep" || len(found["Zoom"]) != 3000 {
		t.Errorf("what is in the Trash: %v", found)
	}
}

var _ = time.Second
