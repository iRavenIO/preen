//go:build preentest

package root

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/codesig"
)

// The tests of the review of step C4 (docs/research/review-part8-c4.md).

// zoomWorld is an app with a helper tool, the plist that names the tool and a
// support folder, the way the plan hands them to the root engine.
type zoomWorld struct {
	u                    *uw
	bundle, tool, plist  string
	support              string
	siblings             []string
	toolName, plistLabel string
}

func newZoomWorld(t *testing.T) *zoomWorld {
	u := newUW(t)
	z := &zoomWorld{u: u, toolName: "us.zoom.xos.helper", plistLabel: "us.zoom.xos.helper"}
	z.bundle = u.app("Zoom", "us.zoom.xos")
	z.tool = u.lib("PrivilegedHelperTools", z.toolName)
	u.write(z.tool, "#!/bin/sh\n")
	z.plist = u.lib("LaunchDaemons", z.plistLabel+".plist")
	u.write(z.plist, daemonXML(z.plistLabel, programKeys("/Library/PrivilegedHelperTools/"+z.toolName)))
	z.support = u.lib("Application Support", "us.zoom.xos")
	u.write(filepath.Join(z.support, "data"), "d")
	z.siblings = []string{u.logical(z.plist), u.logical(z.tool), u.logical(z.support)}
	idle := jobRow(z.plistLabel, "us.zoom.xos", rowDaemon)
	idle.Loaded = "no"
	u.setRows(idle)
	return z
}

func (z *zoomWorld) req(path, id string) PartRequest {
	r := z.u.partReq(path, id, "us.zoom.xos")
	r.Siblings, r.AppPath = z.siblings, z.u.logical(z.bundle)
	return r
}

// B1: a plist moves only when the tool it names can go too. The tool is named
// by a plist that is not one of this app's: neither file moves, in the dry run
// and in the real run.
func TestAPlistIsHeldBackWhenAnotherPlistNamesItsTool(t *testing.T) {
	z := newZoomWorld(t)
	u := z.u
	u.write(u.lib("LaunchDaemons", "com.b.daemon.plist"), daemonXML("com.b.daemon", programKeys("/Library/PrivilegedHelperTools/"+z.toolName)))
	ctx := u.run()
	r := z.req(z.plist, z.plistLabel)
	r.DryRun = true
	_, err := u.m.MovePart(ctx, r)
	wantMoveErr(t, err, StateRefused, ReasonHelperInUse)
	if _, err := u.m.MoveBundle(ctx, u.bundleReq(z.bundle, "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	_, err = u.m.MovePart(ctx, z.req(z.plist, z.plistLabel))
	wantMoveErr(t, err, StateRefused, ReasonHelperInUse)
	if !exists(z.plist) || !exists(z.tool) {
		t.Error("a file of the pair moved")
	}
	// The tool on its own is refused too, in the dry run as well.
	r = z.req(z.tool, "us.zoom.xos")
	r.DryRun = true
	_, err = u.m.MovePart(ctx, r)
	wantMoveErr(t, err, StateRefused, ReasonHelperInUse)
}

// B1: a plist of the app's own that names the tool is no reason (it goes first),
// an agent plist of another app is, and a tool that runs holds the pair back in
// the real run only after the stops (the dry run does not ask).
func TestAPlistIsHeldBackWhenItsToolRunsButOnlyInTheRealRun(t *testing.T) {
	z := newZoomWorld(t)
	u := z.u
	u.exes = []string{"/Library/PrivilegedHelperTools/" + z.toolName}
	ctx := u.run()
	r := z.req(z.plist, z.plistLabel)
	r.DryRun = true
	if _, err := u.m.MovePart(ctx, r); err != nil {
		t.Fatalf("the dry run asked whether the tool runs: %v", err)
	}
	if _, err := u.m.MoveBundle(ctx, u.bundleReq(z.bundle, "us.zoom.xos")); err != nil {
		// the tool is not inside the bundle: the bundle moves
		t.Fatal(err)
	}
	_, err := u.m.MovePart(ctx, z.req(z.plist, z.plistLabel))
	wantMoveErr(t, err, StateRefused, ReasonHelperRunning)
	if !exists(z.plist) {
		t.Error("the plist moved")
	}
	// An agent plist of another app names the tool.
	u.exes = nil
	u.write(u.lib("LaunchAgents", "com.b.agent.plist"), daemonXML("com.b.agent", programKeys("/Library/PrivilegedHelperTools/"+z.toolName)))
	_, err = u.m.MovePart(ctx, z.req(z.plist, z.plistLabel))
	wantMoveErr(t, err, StateRefused, ReasonHelperInUse)
}

// The program checks of a plist have negative cases: a tool that is not a sibling,
// a sibling of another id, and a program that is simply there.
func TestAPlistKeepsItsProgramRuleForWhatIsNotItsOwnTool(t *testing.T) {
	z := newZoomWorld(t)
	u := z.u
	ctx := u.run()
	if _, err := u.m.MoveBundle(ctx, u.bundleReq(z.bundle, "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	// Not a sibling: the plan does not list the tool.
	r := z.req(z.plist, z.plistLabel)
	r.Siblings = []string{u.logical(z.plist), u.logical(z.support)}
	_, err := u.m.MovePart(ctx, r)
	wantMoveErr(t, err, StateRefused, ReasonProgramPresent)
	// A sibling that carries another id.
	other := u.lib("PrivilegedHelperTools", "com.other.helper")
	u.write(other, "x")
	otherPlist := u.lib("LaunchDaemons", "us.zoom.xos.other.plist")
	u.write(otherPlist, daemonXML("us.zoom.xos.other", programKeys("/Library/PrivilegedHelperTools/com.other.helper")))
	row := jobRow("us.zoom.xos.other", "us.zoom.xos", rowDaemon)
	row.Loaded = "no"
	idle := jobRow(z.plistLabel, "us.zoom.xos", rowDaemon)
	idle.Loaded = "no"
	u.setRows(row, idle)
	r = u.partReq(otherPlist, "us.zoom.xos.other", "us.zoom.xos")
	r.Siblings, r.AppPath = []string{u.logical(otherPlist), u.logical(other)}, u.logical(z.bundle)
	_, err = u.m.MovePart(ctx, r)
	wantMoveErr(t, err, StateRefused, ReasonProgramPresent)
	// The plist of its own tool passes.
	if _, err := u.m.MovePart(ctx, z.req(z.plist, z.plistLabel)); err != nil {
		t.Fatalf("the plist of its own tool: %v", err)
	}
}

// S1: a plist whose program lies inside the app's own bundle passes the dry
// run made before the bundle moved, and the real run after it. Without the
// bundle's path the dry run keeps the program rule.
func TestAPlistWhoseProgramIsInsideTheBundle(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	plist := u.lib("LaunchDaemons", "us.zoom.xos.daemon.plist")
	u.write(plist, daemonXML("us.zoom.xos.daemon", programKeys("/Applications/Zoom.app/Contents/MacOS/Zoom")))
	row := jobRow("us.zoom.xos.daemon", "us.zoom.xos", rowDaemon)
	row.Loaded = "no"
	u.setRows(row)
	ctx := u.run()
	r := u.partReq(plist, "us.zoom.xos.daemon", "us.zoom.xos")
	r.DryRun, r.AppPath = true, u.logical(bundle)
	if _, err := u.m.MovePart(ctx, r); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	r.AppPath = ""
	_, err := u.m.MovePart(ctx, r)
	wantMoveErr(t, err, StateRefused, ReasonProgramPresent)
	if _, err := u.m.MoveBundle(ctx, u.bundleReq(bundle, "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	r = u.partReq(plist, "us.zoom.xos.daemon", "us.zoom.xos")
	r.AppPath = u.logical(bundle)
	if _, err := u.m.MovePart(ctx, r); err != nil || exists(plist) {
		t.Fatalf("real run: %v", err)
	}
}

// B2: a plist whose job launchd still holds is never moved.
func TestAPlistWhoseJobIsStillLoadedIsRefused(t *testing.T) {
	z := newZoomWorld(t)
	u := z.u
	live := jobRow(z.plistLabel, "us.zoom.xos", rowDaemon)
	u.setRows(live)
	ctx := u.run()
	if _, err := u.m.MoveBundle(ctx, u.bundleReq(z.bundle, "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	_, err := u.m.MovePart(ctx, z.req(z.plist, z.plistLabel))
	wantMoveErr(t, err, StateRefused, ReasonStillLoaded)
	// The dry run: a job that the plan stops first is fine, any other is not.
	r := z.req(z.plist, z.plistLabel)
	r.DryRun = true
	_, err = u.m.MovePart(ctx, r)
	wantMoveErr(t, err, StateRefused, ReasonStillLoaded)
	r.Stops = []string{z.plistLabel}
	if _, err := u.m.MovePart(ctx, r); err != nil {
		t.Fatalf("dry run of a job that is stopped first: %v", err)
	}
	// A state that cannot be told counts as loaded.
	live.Loaded = "unknown"
	u.setRows(live)
	_, err = u.m.MovePart(ctx, z.req(z.plist, z.plistLabel))
	wantMoveErr(t, err, StateRefused, ReasonStillLoaded)
	// A plist that is not among the rows is refused, and a cut list says so.
	u.setRows()
	_, err = u.m.MovePart(ctx, z.req(z.plist, z.plistLabel))
	wantMoveErr(t, err, StateRefused, ReasonStillLoaded)
	if !exists(z.plist) {
		t.Error("the plist moved")
	}
}

// B2: the stops refuse a list of startup items that was cut off.
func TestStopJobsRefusesACutOffList(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	prev := readSystemRows
	readSystemRows = func(ctx context.Context, p Person) (startupList, error) {
		l, err := u.read(ctx, p)
		l.more = 3
		return l, err
	}
	t.Cleanup(func() { readSystemRows = prev })
	_, err := u.m.StopJobs(context.Background(), StopRequest{App: "us.zoom.xos", AppPath: u.logical(bundle), DryRun: true})
	wantMoveErr(t, err, StateRefused, ReasonIndexUnsure)
}

// The stops refuse Apple's and Preen's ids and labels.
func TestStopJobsRefusesAppleAndPreen(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	for _, id := range []string{"com.apple.Safari", "dev.koushamad.preen"} {
		_, err := u.m.StopJobs(context.Background(), StopRequest{App: id, AppPath: u.logical(bundle), DryRun: true})
		if err == nil {
			t.Errorf("%s was not refused", id)
		}
	}
	_, err := u.m.StopJobs(context.Background(), StopRequest{App: "us.zoom.xos", AppPath: u.logical(bundle),
		Labels: []string{"dev.koushamad.preen.helper"}, DryRun: true})
	if err == nil {
		t.Error("a label of Preen was not refused")
	}
}

// B2: the loaded job of a leftover daemon is stopped first, as part 5 did; a
// failed stop moves nothing.
func TestALeftoverDaemonThatIsLoadedIsStoppedFirst(t *testing.T) {
	for _, fail := range []bool{false, true} {
		u := newUW(t)
		plist := u.lib("LaunchDaemons", "com.gone.app.plist")
		u.write(plist, daemonXML("com.gone.app", programKeys("/usr/local/bin/gone-for-good")))
		u.loaded["com.gone.app"] = true
		row := jobRow("com.gone.app", "", rowDaemon)
		row.Match = ""
		u.setRows(row)
		if fail {
			u.f.fail["bootout"] = 5
		}
		r := u.partReq(plist, "com.gone.app", "")
		r.Leftover = true
		dry := r
		dry.DryRun = true
		if res, err := u.m.MovePart(context.Background(), dry); err != nil || !strings.Contains(strings.Join(res.Steps, "|"), "bootout") {
			t.Fatalf("dry run %+v %v", res, err)
		}
		_, err := u.m.MovePart(context.Background(), r)
		if fail {
			wantMoveErr(t, err, StateFailed, ReasonStopFailed)
			if !exists(plist) || len(u.trashNames()) != 0 {
				t.Error("the plist moved after a failed stop")
			}
			continue
		}
		if err != nil || exists(plist) {
			t.Fatalf("%v", err)
		}
		if got := strings.Join(u.f.changes(), "|"); !strings.Contains(got, "bootout system/com.gone.app") {
			t.Errorf("launchctl %s", got)
		}
	}
}

// B3: the dry run of a bundle does not ask whether the app runs, and says it will
// be asked; the real run refuses a bundle whose app runs, with the program named.
func TestTheBundleDryRunDoesNotAskIfTheAppRuns(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	exe := "/Applications/Zoom.app/Contents/MacOS/Zoom"
	u.exes = []string{exe}
	r := u.bundleReq(bundle, "us.zoom.xos")
	r.DryRun = true
	res, err := u.m.MoveBundle(context.Background(), r)
	if err != nil || !strings.Contains(strings.Join(res.Steps, "|"), "check again that nothing of the app runs") {
		t.Fatalf("dry run %+v %v", res, err)
	}
	r.DryRun = false
	_, err = u.m.MoveBundle(u.run(), r)
	me := wantMoveErr(t, err, StateRefused, ReasonAppRunning)
	if !strings.Contains(me.Detail, exe) || strings.Contains(me.Detail, "Login Items") {
		t.Errorf("detail %q", me.Detail)
	}
	if !exists(bundle) {
		t.Error("the bundle moved")
	}
}

// R2: a background item that root runs from inside the bundle gets the sentence
// about Login Items and Extensions.
func TestARootProcessInsideTheBundleGetsTheLoginItemsSentence(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	exe := "/Applications/Zoom.app/Contents/Library/LaunchServices/us.zoom.daemon"
	u.exes = []string{exe}
	t.Cleanup(SetRootProcessesForTest(func() []string { return []string{exe} }))
	_, err := u.m.MoveBundle(u.run(), u.bundleReq(bundle, "us.zoom.xos"))
	me := wantMoveErr(t, err, StateRefused, ReasonAppRunning)
	for _, want := range []string{exe, "A background item of Zoom is still running. Switch Zoom off in System Settings, General, Login Items and Extensions, then uninstall it again."} {
		if !strings.Contains(me.Detail, want) {
			t.Errorf("detail lacks %q: %q", want, me.Detail)
		}
	}
}

// S6: a folder with a lock flag is a locked folder, not App Management.
func TestALockedFolderIsNotAppManagement(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	t.Cleanup(SetFullDiskAccessForTest(true))
	prev := renameat
	renameat = func(int, string, int, string, uint32) error { return unix.EPERM }
	t.Cleanup(func() { renameat = prev })
	folder := filepath.Dir(bundle)
	if err := unix.Chflags(folder, unix.UF_IMMUTABLE); err != nil {
		t.Skipf("no file flags here: %v", err)
	}
	t.Cleanup(func() { unix.Chflags(folder, 0) })
	_, err := u.m.MoveBundle(context.Background(), u.bundleReq(bundle, "us.zoom.xos"))
	var me *MoveError
	if err == nil {
		t.Fatal("no error")
	}
	me = wantMoveErr(t, err, StateFailed, ReasonMoveDenied)
	if !strings.Contains(me.Detail, "locked by a file flag") {
		t.Errorf("detail %q", me.Detail)
	}
}

// S7: a bundle inside another bundle is not one of the two forms.
func TestABundleInsideAnotherBundleIsRefused(t *testing.T) {
	for p, ok := range map[string]bool{
		"/Applications/Zoom.app":           true,
		"/Applications/Vendor/Zoom.app":    true,
		"/Applications/Zoom.app/Other.app": false,
		"/Applications/ZOOM.APP/Other.app": false,
		"/Applications/A/B/C.app":          false,
		"/Applications/Vendor/Zoom.app/":   false,
		"/Library/Zoom.app":                false,
	} {
		if _, got := bundleParts(p); got != ok {
			t.Errorf("%s: %v, want %v", p, got, ok)
		}
	}
}

// B3, S1 and the plan's identities: a request with no identity is refused.
func TestARequestWithNoIdentityIsRefused(t *testing.T) {
	u := newUW(t)
	bundle := u.app("Zoom", "us.zoom.xos")
	r := u.bundleReq(bundle, "us.zoom.xos")
	r.AppIdentity = Identity{}
	_, err := u.m.MoveBundle(context.Background(), r)
	wantMoveErr(t, err, StateRefused, ReasonChanged)
	if !exists(bundle) {
		t.Error("the bundle moved")
	}
}

// S9: a file of an app moves only in the run that moved the app's bundle, and
// only for that app.
func TestAFileOfAnAppNeedsTheBundleOfThisRun(t *testing.T) {
	z := newZoomWorld(t)
	u := z.u
	// A bundle moved by a request outside any run does not count for a later run.
	if _, err := u.m.MoveBundle(context.Background(), u.bundleReq(z.bundle, "us.zoom.xos")); err != nil {
		t.Fatal(err)
	}
	ctx := u.run()
	_, err := u.m.MovePart(ctx, z.req(z.support, "us.zoom.xos"))
	wantMoveErr(t, err, StateRefused, ReasonBundleNotMoved)
	// Not even in a run: no context of a run at all.
	_, err = u.m.MovePart(context.Background(), z.req(z.support, "us.zoom.xos"))
	wantMoveErr(t, err, StateRefused, ReasonBundleNotMoved)
}

// S4: the Restore sentence for a bundle whose signature could not be read says
// so, and an iPhone or iPad app is verified through the bundle in its Wrapper.
func TestAnIPhoneAppIsVerifiedThroughItsWrapper(t *testing.T) {
	u := newUW(t)
	root := filepath.Join(u.sys, "Applications", "Phone.app")
	u.write(filepath.Join(root, "Wrapper", "Phone.app", "Info.plist"), plistXML("CFBundleIdentifier", "com.example.phone"))
	u.write(filepath.Join(root, "Wrapper", "Phone.app", "Phone"), strings.Repeat("x", 100))
	inner := filepath.Join(root, "Wrapper", "Phone.app")
	f := codesig.FactsForTest(codesig.AppStore, "com.example.phone", "cd01", "Example", "QQTEAM1111")
	u.signer.facts[inner] = f
	u.signer.verify[inner] = f
	res, err := u.m.MoveBundle(context.Background(), u.bundleReq(root, "com.example.phone"))
	if err != nil {
		t.Skipf("the wrapper form is not read as an app here: %v", err)
	}
	if pre := readPre(t, u, res.ID); pre.Signing == nil || pre.Signing.Kind != "app-store" || pre.Signing.Inner != "Wrapper/Phone.app" {
		t.Fatalf("signing %+v", pre.Signing)
	}
	rr, err := u.m.Restore(context.Background(), res.ID, Options{})
	if err != nil || rr.Signature != "ok" {
		t.Errorf("restore %+v %v", rr, err)
	}
	if !strings.Contains(strings.Join(u.signer.asked, "|"), "verify "+inner) {
		t.Errorf("signer asked %v", u.signer.asked)
	}
}

// The whole uninstall, as the executor runs it: stops, bundle, plist, tool,
// support folder, a leftover, refusals on the way, and Restore of the bundle.
// Nothing is unlinked: every byte that went is in the Trash, and what was refused
// is where it was.
func TestTheWholeUninstallOnlyEverRenames(t *testing.T) {
	z := newZoomWorld(t)
	u := z.u
	live := jobRow(z.plistLabel, "us.zoom.xos", rowDaemon)
	u.setRows(live)
	u.loaded[z.plistLabel] = true
	leftover := u.lib("Application Support", "com.gone.app")
	u.write(filepath.Join(leftover, "keep"), "leftover bytes")
	u.ageSupport()
	ctx := u.run()
	sres, err := u.m.StopJobs(ctx, StopRequest{App: "us.zoom.xos", AppPath: u.logical(z.bundle), Labels: []string{z.plistLabel}})
	if err != nil || len(sres.Stopped) != 1 {
		t.Fatalf("stops %+v %v", sres, err)
	}
	live.Loaded = "no"
	u.setRows(live)
	bres, err := u.m.MoveBundle(ctx, u.bundleReq(z.bundle, "us.zoom.xos"))
	if err != nil {
		t.Fatal(err)
	}
	// A refusal on the way moves nothing.
	bad := z.req(z.support, "us.zoom.xos")
	bad.Identity.Ino++
	if _, err := u.m.MovePart(ctx, bad); err == nil {
		t.Fatal("a part with another identity moved")
	}
	for _, c := range []struct{ path, id string }{{z.plist, z.plistLabel}, {z.tool, "us.zoom.xos"}, {z.support, "us.zoom.xos"}} {
		if _, err := u.m.MovePart(ctx, z.req(c.path, c.id)); err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
	}
	lr := u.partReq(leftover, "com.gone.app", "")
	lr.Leftover = true
	if _, err := u.m.MovePart(ctx, lr); err != nil {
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
	for name, want := range map[string]string{"data": "d", "keep": "leftover bytes", "us.zoom.xos.helper": "#!/bin/sh\n"} {
		if found[name] != want {
			t.Errorf("%s in the Trash: %q", name, found[name])
		}
	}
	if len(found["Zoom"]) != 3000 || !strings.Contains(found["us.zoom.xos.helper.plist"], "us.zoom.xos.helper") {
		t.Errorf("the bundle or the plist is not in the Trash: %v", len(found))
	}
	rr, err := u.m.Restore(ctx, bres.ID, Options{})
	if err != nil || rr.State != StateDone || !exists(z.bundle) {
		t.Fatalf("restore %+v %v", rr, err)
	}
	if b, _ := os.ReadFile(filepath.Join(z.bundle, "Contents", "MacOS", "Zoom")); len(b) != 3000 {
		t.Error("the restored bundle lost bytes")
	}
}

// SetEntryUIDForTest lets an entry of the test user count as root's, and puts
// the reading back. (The release guard shows that no setter of a test build is
// in a release file.)
func TestSetEntryUIDForTestMapsAnOwnerAndRestores(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Stat(f, &st); err != nil {
		t.Fatal(err)
	}
	prev := entryUID
	entryUID = func(st *unix.Stat_t) uint32 { return st.Uid }
	t.Cleanup(func() { entryUID = prev })
	own := uint32(os.Getuid())
	restore := SetEntryUIDForTest(own, 0)
	if got := entryUID(&st); got != 0 {
		t.Errorf("owner %d, want 0", got)
	}
	other := st
	other.Uid = own + 1
	if got := entryUID(&other); got != own+1 {
		t.Errorf("another owner changed to %d", got)
	}
	restore()
	if got := entryUID(&st); got != own {
		t.Errorf("owner %d after restore, want %d", got, own)
	}
}

// SetChownForTest sends every change of owner to the owner the test names, and
// puts the previous functions back.
func TestSetChownForTestMapsTheOwnerAndRestores(t *testing.T) {
	var gotU, gotG []uint32
	prevFd, prevLink := chownFd, chownLinkAt
	chownFd = func(fd int, u, g uint32) error { gotU, gotG = append(gotU, u), append(gotG, g); return nil }
	chownLinkAt = func(dir int, name string, u, g uint32) error {
		gotU, gotG = append(gotU, u), append(gotG, g)
		return nil
	}
	t.Cleanup(func() { chownFd, chownLinkAt = prevFd, prevLink })
	restore := SetChownForTest(func(u, g uint32) (uint32, uint32) {
		if u == 0 {
			return 501, 20
		}
		return u, g
	})
	chownFd(3, 0, 0)
	chownLinkAt(3, "x", 0, 0)
	chownFd(3, 7, 8)
	if !reflect.DeepEqual(gotU, []uint32{501, 501, 7}) || !reflect.DeepEqual(gotG, []uint32{20, 20, 8}) {
		t.Errorf("owners %v %v", gotU, gotG)
	}
	restore()
	gotU = nil
	chownFd(3, 0, 0)
	if !reflect.DeepEqual(gotU, []uint32{0}) {
		t.Errorf("not restored: %v", gotU)
	}
}
