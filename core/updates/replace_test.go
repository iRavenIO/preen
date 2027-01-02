package updates

// Replace and Sweep on made apps in temporary folders. The quit, the Trash, the
// signature check and the opening are stand-ins; the change of places is real.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/records"
)

type fakeApps struct {
	running []memory.SetMember
	refusal *memory.Refusal
	// left is what runs after the quit.
	left   []memory.SetMember
	quits  int
	accept []bool
	onQuit func()
}

func (f *fakeApps) RunningSet(context.Context, memory.UninstallApp) (memory.QuitSet, error) {
	return memory.QuitSet{Members: f.running, Refusal: f.refusal}, nil
}
func (f *fakeApps) Programs(memory.UninstallApp) ([]string, error) { return []string{"tool"}, nil }
func (f *fakeApps) Quit(_ context.Context, _ memory.Logger, _ memory.UninstallApp, opt memory.UninstallOptions) (memory.UninstallResult, error) {
	f.quits++
	for _, m := range f.running {
		ok, _ := opt.Accept(m)
		f.accept = append(f.accept, ok)
	}
	f.running = f.left
	if f.onQuit != nil {
		f.onQuit()
	}
	return memory.UninstallResult{State: memory.StateQuit}, nil
}
func (f *fakeApps) WaitClear(context.Context, memory.UninstallApp) ([]memory.SetMember, error) {
	return f.running, nil
}
func (f *fakeApps) StillRunning(context.Context, memory.UninstallApp) ([]memory.SetMember, error) {
	return f.running, nil
}

type fakeTrash struct {
	dir  string
	err  error
	idle bool // says it moved and did not
	got  []string
}

func (f *fakeTrash) Move(p string) (string, error) {
	if f.err != nil || f.idle {
		return "", f.err
	}
	to := filepath.Join(f.dir, filepath.Base(p))
	if err := os.Rename(p, to); err != nil {
		return "", err
	}
	f.got = append(f.got, to)
	return to, nil
}

type noLog struct{}

func (noLog) AppendQuit(records.QuitRecord) error { return nil }

// rep is one prepared update and the stand-ins of its replacement.
type rep struct {
	*update
	p       *Prepared
	apps    *fakeApps
	trash   *fakeTrash
	r       ReplaceDeps
	opened  []string
	openErr error
	swaps   int
}

// signedAs says the same of every app with one version, so that only the
// identity tells a copy from the app itself.
func signedAs(_ context.Context, path string) (signed, error) {
	d, _, _, err := openApp(path)
	if err != nil {
		return signed{}, err
	}
	defer d.Close()
	return signed{facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true, CDHash: "cd" + infoOf(d).build}, team: theTeam}, nil
}

func (u *rep) main() []memory.SetMember {
	return []memory.SetMember{{PID: 7, Name: "tool", BundlePath: u.installed, Main: true, Kind: memory.MemberApplication}}
}

func newRep(t *testing.T) *rep {
	t.Helper()
	u := &rep{update: newUpdate(t)}
	u.d.verify = signedAs
	write(t, filepath.Join(u.installed, "Contents/Resources/data"), []byte("old"), 0o644)
	u.newApp()
	u.zipped()
	// Runs before the check of left work folders: a test may leave one.
	t.Cleanup(func() { os.RemoveAll(u.works()) })
	u.p = u.good(t)
	t.Cleanup(func() { u.p.work.release() })
	u.apps = &fakeApps{}
	u.apps.running = u.main()
	u.trash = &fakeTrash{dir: filepath.Join(u.root, "Trash")}
	if err := os.Mkdir(u.trash.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	u.r = NewReplaceDeps(u.apps, noLog{}, u.trash, func(_ context.Context, path, id string) error {
		u.opened = append(u.opened, id)
		return u.openErr
	}, nil)
	u.r.sig = signedAs
	u.r.strict = strictAs
	u.r.swap = func(a int, an string, b int, bn string) error {
		u.swaps++
		return swapNames(a, an, b, bn)
	}
	return u
}

func (u *rep) works() string {
	return filepath.Join(u.home, "Library", "Application Support", "Preen", "updates")
}

func (u *rep) replace() Outcome { return Replace(context.Background(), u.r, u.p) }

func (u *rep) stage(name string, f func()) {
	u.r.stage = func(n string) bool {
		if n == name {
			f()
		}
		return false
	}
}

func dataOf(app string) string {
	b, _ := os.ReadFile(filepath.Join(app, "Contents/Resources/data"))
	return string(b)
}

// oldAt says where the old app is, by its identity and content.
func (u *rep) oldAt(t *testing.T) string {
	t.Helper()
	for where, path := range map[string]string{"installed": u.installed, "work": u.p.Path, "trash": filepath.Join(u.trash.dir, "Tool.app")} {
		if id, err := identityAt(path); err == nil && id == u.p.Installed && dataOf(path) == "old" {
			return where
		}
	}
	t.Error("the old app is gone")
	return ""
}

// unchanged wants the old app at its place, nothing in the Trash and no work
// folder.
func (u *rep) unchanged(t *testing.T, got Outcome, reason Reason) {
	t.Helper()
	if got.State != StateUnchanged || got.Reason != reason || got.Version != "1.0" {
		t.Errorf("outcome %+v, want unchanged %s", got, reason)
	}
	if where := u.oldAt(t); where != "installed" || len(u.trash.got) != 0 {
		t.Error("old at", where, u.trash.got)
	}
	if list, _ := os.ReadDir(u.works()); len(list) != 0 {
		t.Error("work folders are left")
	}
}

// exchange puts a copy of the app at path, with the same version and another
// identity, and keeps the one that was there aside.
func exchange(t *testing.T, path string) {
	t.Helper()
	aside := path + ".aside"
	if err := os.Rename(path, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(path, os.DirFS(aside)); err != nil {
		t.Fatal(err)
	}
}

// restore undoes exchange, so that the old app can be looked for.
func restore(t *testing.T, path string) {
	t.Helper()
	os.RemoveAll(path)
	if err := os.Rename(path+".aside", path); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceInstalls(t *testing.T) {
	u := newRep(t)
	var steps []string
	u.r.Step = func(s string) { steps = append(steps, s) }
	got := u.replace()
	want := Outcome{State: StateInstalled, Version: "2.0", Trash: filepath.Join(u.trash.dir, "Tool.app"), Ran: true, Reopened: true, NoKey: true}
	if got != want {
		t.Errorf("%+v", got)
	}
	if id, err := identityAt(u.installed); err != nil || id != u.p.New || u.oldAt(t) != "trash" {
		t.Error("the new app is not in place", err)
	}
	if list, _ := os.ReadDir(u.works()); len(list) != 0 {
		t.Error("work folders are left")
	}
	if !slices.Equal(steps, []string{"quit", "replace"}) || !slices.Equal(u.opened, []string{appID}) || u.apps.quits != 1 {
		t.Error(steps, u.opened, u.apps.quits)
	}
}

func TestReplaceAppNotRunning(t *testing.T) {
	u := newRep(t)
	u.apps.running = nil
	if got := u.replace(); got.State != StateInstalled || got.Ran || got.Reopened || len(u.opened) != 0 {
		t.Errorf("%+v %v", got, u.opened)
	}
}

func TestReplaceReopenFails(t *testing.T) {
	u := newRep(t)
	u.openErr = errors.New("no")
	if got := u.replace(); got.State != StateInstalled || !got.Ran || got.Reopened {
		t.Errorf("%+v", got)
	}
}

func TestReplaceAppStays(t *testing.T) {
	u := newRep(t)
	u.apps.left = u.main()
	got := u.replace()
	u.unchanged(t, got, ReasonStillRunning)
	if u.swaps != 0 || len(u.opened) != 0 {
		t.Error(u.swaps, u.opened)
	}
}

func TestReplaceHelperStays(t *testing.T) {
	u := newRep(t)
	u.apps.left = []memory.SetMember{{PID: 8, Name: "helper", Kind: memory.MemberOther}}
	got := u.replace()
	u.unchanged(t, got, ReasonStillRunning)
	if u.swaps != 0 || !got.Reopened || len(u.opened) != 1 {
		t.Errorf("%+v", got)
	}
}

func TestReplaceQuitRefused(t *testing.T) {
	u := newRep(t)
	u.apps.refusal = &memory.Refusal{Reason: memory.UninstallRefused, Detail: "runs as another user"}
	got := u.replace()
	u.unchanged(t, got, ReasonBackground)
	if u.apps.quits != 0 || u.swaps != 0 {
		t.Error("asked", u.apps.quits)
	}
}

func TestReplaceAnotherCopyIsNotAccepted(t *testing.T) {
	u := newRep(t)
	u.apps.running = []memory.SetMember{{PID: 9, BundlePath: "/elsewhere/Tool.app", Kind: memory.MemberApplication}}
	u.apps.left = u.apps.running
	u.unchanged(t, u.replace(), ReasonOtherCopy)
	if u.apps.quits != 0 || u.swaps != 0 {
		t.Error("asked", u.apps.quits)
	}
}

func TestReplaceStartsAgainAfterQuit(t *testing.T) {
	for _, at := range []string{"checked", "journal"} {
		t.Run(at, func(t *testing.T) {
			u := newRep(t)
			u.stage(at, func() { u.apps.running = u.main() })
			got := u.replace()
			u.unchanged(t, got, ReasonStillRunning)
			if u.swaps != 0 || !got.Reopened || len(u.opened) != 0 {
				t.Errorf("%+v %d", got, u.swaps)
			}
		})
	}
}

func TestReplaceSwapRefused(t *testing.T) {
	for err, want := range map[error]Reason{unix.EPERM: ReasonAppManagement, unix.EACCES: ReasonAppManagement, unix.EIO: ReasonFailed} {
		u := newRep(t)
		u.r.swap = func(int, string, int, string) error { return err }
		got := u.replace()
		u.unchanged(t, got, want)
		if !got.Reopened || len(u.opened) != 1 {
			t.Errorf("%+v", got)
		}
	}
}

func TestReplaceTrashFails(t *testing.T) {
	for name, set := range map[string]func(*fakeTrash){
		"error":   func(f *fakeTrash) { f.err = errors.New("no Trash") },
		"nothing": func(f *fakeTrash) { f.idle = true },
	} {
		t.Run(name, func(t *testing.T) {
			u := newRep(t)
			set(u.trash)
			got := u.replace()
			u.unchanged(t, got, ReasonTrash)
			if u.swaps != 2 || !got.Reopened {
				t.Errorf("%+v %d", got, u.swaps)
			}
		})
	}
}

// keeps wants an unknown end: the old app in the work folder, the journal with
// it, and Close leaves both.
func (u *rep) keeps(t *testing.T, got Outcome) {
	t.Helper()
	if got.State != StateUnknown || got.Version != "" || len(u.opened) != 0 {
		t.Errorf("%+v %v", got, u.opened)
	}
	_ = u.p.Close()
	if where := u.oldAt(t); where != "work" {
		t.Error("old at", where)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(filepath.Dir(u.p.Path)), journalName)); err != nil {
		t.Error("no journal", err)
	}
}

func TestReplaceSwapBackFails(t *testing.T) {
	u := newRep(t)
	u.trash.err = errors.New("no Trash")
	u.r.swap = func(a int, an string, b int, bn string) error {
		if u.swaps++; u.swaps > 1 {
			return unix.EIO
		}
		return swapNames(a, an, b, bn)
	}
	u.keeps(t, u.replace())
	// The next check moves the old app to the Trash.
	u.trash.err = nil
	left, err := Sweep(context.Background(), u.d, u.trash)
	if err != nil || len(left) != 0 || u.oldAt(t) != "trash" {
		t.Error(left, err)
	}
}

func TestReplaceAppExchanged(t *testing.T) {
	for _, c := range []struct {
		name, at string
		new      bool
	}{
		{"installed, after the preparation", "", false},
		{"installed, after the quit", "quit", false},
		{"installed, before the swap", "before-swap", false},
		{"new, after the preparation", "", true},
		{"new, after the quit", "quit", true},
		{"new, before the swap", "before-swap", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newRep(t)
			path := u.installed
			if c.new {
				path = u.p.Path
			}
			if c.at == "" {
				exchange(t, path)
			} else {
				u.stage(c.at, func() { exchange(t, path) })
			}
			got := u.replace()
			if got.State != StateUnchanged || got.Reason != ReasonChanged || u.swaps != 0 || len(u.trash.got) != 0 {
				t.Errorf("%+v swaps %d", got, u.swaps)
			}
			if !c.new {
				restore(t, path)
				if u.oldAt(t) != "installed" {
					t.Error("moved")
				}
			}
		})
	}
}

func TestReplaceOtherSignature(t *testing.T) {
	for _, s := range []signed{
		{facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true, CDHash: "other"}, team: theTeam},
		{facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true, CDHash: "cd100"}, team: "TEAMBBBBBB"},
		{facts: codesig.Facts{Kind: codesig.Broken, CDHash: "cd100"}, team: theTeam},
	} {
		u := newRep(t)
		u.r.sig = func(context.Context, string) (signed, error) { return s, nil }
		u.unchanged(t, u.replace(), ReasonChanged)
		if u.swaps != 0 {
			t.Error("swapped")
		}
	}
}

// The installed app is exchanged between the last check and the swap: what was
// there comes back.
func TestReplaceExchangedAtTheSwap(t *testing.T) {
	u := newRep(t)
	var other Identity
	u.r.swap = func(a int, an string, b int, bn string) error {
		if u.swaps++; u.swaps == 1 {
			exchange(t, u.installed)
			other, _ = identityAt(u.installed)
		}
		return swapNames(a, an, b, bn)
	}
	got := u.replace()
	if now, _ := identityAt(u.installed); got.State != StateUnchanged || got.Reason != ReasonChanged || now != other || len(u.trash.got) != 0 || u.swaps != 2 {
		t.Errorf("%+v %d", got, u.swaps)
	}
}

func TestReplaceExchangedAfterTheSwap(t *testing.T) {
	u := newRep(t)
	u.stage("swapped", func() { exchange(t, u.installed) })
	u.keeps(t, u.replace())
	left, err := Sweep(context.Background(), u.d, u.trash)
	if err != nil || len(left) != 1 || left[0].Name != "Tool" || left[0].Path != u.p.work.path {
		t.Error(left, err)
	}
	if u.oldAt(t) != "work" || len(u.trash.got) != 0 {
		t.Error("touched")
	}
}

// linked puts a link to the same folder where the parent of the app was.
func (u *rep) linked(t *testing.T) {
	t.Helper()
	dir := filepath.Dir(u.installed)
	if err := os.Rename(dir, dir+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+".real", dir); err != nil {
		t.Fatal(err)
	}
}

func (u *rep) unlinked(t *testing.T) {
	t.Helper()
	dir := filepath.Dir(u.installed)
	os.Remove(dir)
	if err := os.Rename(dir+".real", dir); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceParentBecomesLink(t *testing.T) {
	for _, at := range []string{"quit", "journal"} {
		u := newRep(t)
		u.stage(at, func() { u.linked(t) })
		got := u.replace()
		u.unlinked(t)
		u.unchanged(t, got, ReasonChanged)
		if u.swaps != 0 {
			t.Error(at, "swapped")
		}
	}
	u := newRep(t)
	u.r.swap = func(a int, an string, b int, bn string) error {
		if u.swaps++; u.swaps == 1 {
			u.linked(t)
		}
		return swapNames(a, an, b, bn)
	}
	got := u.replace()
	u.unlinked(t)
	u.unchanged(t, got, ReasonChanged)
	if u.swaps != 2 {
		t.Error("not swapped back", u.swaps)
	}
}

func TestReplaceCancel(t *testing.T) {
	t.Run("before", func(t *testing.T) {
		u := newRep(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got := Replace(ctx, u.r, u.p)
		u.unchanged(t, got, ReasonCancelled)
		if u.apps.quits != 0 || len(u.opened) != 0 {
			t.Error("asked to quit")
		}
	})
	t.Run("during the quit", func(t *testing.T) {
		u := newRep(t)
		ctx, cancel := context.WithCancel(context.Background())
		u.apps.onQuit = cancel
		got := Replace(ctx, u.r, u.p)
		u.unchanged(t, got, ReasonCancelled)
		if !got.Reopened || u.swaps != 0 {
			t.Errorf("%+v", got)
		}
	})
	t.Run("after", func(t *testing.T) {
		u := newRep(t)
		ctx, cancel := context.WithCancel(context.Background())
		u.r.Step = func(s string) {
			if s == "replace" {
				cancel()
			}
		}
		if got := Replace(ctx, u.r, u.p); got.State != StateInstalled || !got.Reopened {
			t.Errorf("%+v", got)
		}
	})
}

// The engine ends between two steps. The old app is always somewhere, and the
// next check settles what it can.
func TestReplaceKilled(t *testing.T) {
	for _, c := range []struct {
		at, before, after string
		left              int
		stays             bool // a work folder stays after the check
	}{
		{"quit", "installed", "installed", 0, true},
		{"checked", "installed", "installed", 0, true},
		{"journal", "installed", "installed", 0, false},
		{"before-swap", "installed", "installed", 0, false},
		{"swapped", "work", "trash", 0, false},
		{"trashed", "trash", "trash", 0, false},
		{"unjournaled", "trash", "trash", 0, true},
	} {
		t.Run(c.at, func(t *testing.T) {
			u := newRep(t)
			u.r.stage = func(n string) bool { return n == c.at }
			if got := u.replace(); got.State != StateUnknown {
				t.Fatalf("%+v", got)
			}
			if where := u.oldAt(t); where != c.before {
				t.Error("before the check the old app is at", where)
			}
			left, err := Sweep(context.Background(), u.d, u.trash)
			if err != nil || len(left) != c.left {
				t.Error(left, err)
			}
			if where := u.oldAt(t); where != c.after {
				t.Error("after the check the old app is at", where)
			}
			if list, _ := os.ReadDir(u.works()); (len(list) != 0) != c.stays {
				t.Error("work folders:", len(list))
			}
		})
	}
}

func TestSweepKeepsAJournal(t *testing.T) {
	uid := uint32(os.Getuid())
	later := time.Now().Add(48 * time.Hour)
	for name, set := range map[string]func(u *rep, journal string){
		"unreadable": func(_ *rep, j string) { os.WriteFile(j, []byte("{"), 0o600) },
		"link": func(u *rep, j string) {
			os.Rename(j, u.root+"/j")
			os.Symlink(u.root+"/j", j)
		},
		"other version": func(_ *rep, j string) {
			os.WriteFile(j, []byte(`{"version":2}`), 0o600)
		},
		"app not listed": func(u *rep, j string) {
			data, _ := os.ReadFile(j)
			os.WriteFile(j, bytes.Replace(data, []byte("/Applications/"), []byte("/stage/"), 1), 0o600)
		},
		"old app renamed": func(u *rep, _ string) {
			os.Rename(u.p.Path, filepath.Join(filepath.Dir(u.p.Path), "Other.app"))
		},
		"trash fails":  func(u *rep, _ string) { u.trash.err = errors.New("no Trash") },
		"new app gone": func(u *rep, _ string) { exchange(t, u.installed) },
	} {
		t.Run(name, func(t *testing.T) {
			u := newRep(t)
			u.r.stage = func(n string) bool { return n == "swapped" }
			u.replace()
			work := filepath.Join(u.works(), u.p.work.name)
			set(u, filepath.Join(work, journalName))
			for _, now := range []time.Time{time.Now(), later} {
				left, err := sweep(context.Background(), u.home, uid, now, u.d.run, u.d.sys.roots, u.trash, u.d.verify)
				if err != nil || len(left) != 1 || left[0].Path != work {
					t.Error(left, err)
				}
			}
			// Only the case that gave it another name needs this.
			_ = os.Rename(filepath.Join(filepath.Dir(u.p.Path), "Other.app"), u.p.Path)
			if u.oldAt(t) != "work" || len(u.trash.got) != 0 {
				t.Error("touched")
			}
		})
	}
}

func TestSweepLeavesAFolderInUse(t *testing.T) {
	u := newRep(t)
	if err := writeJournal(u.p); err != nil {
		t.Fatal(err)
	}
	left, err := Sweep(context.Background(), u.d, u.trash)
	if err != nil || len(left) != 0 {
		t.Error(left, err)
	}
	if _, err := os.Lstat(u.p.Path); err != nil {
		t.Error("removed", err)
	}
	if st, err := os.Lstat(filepath.Join(u.works(), u.p.work.name, journalName)); err != nil || st.Mode().Perm() != 0o600 {
		t.Error(err)
	}
	// A second journal is never written over the first.
	if writeJournal(u.p) == nil {
		t.Error("written twice")
	}
	if u.p.Close() == nil {
		t.Error("closed a folder with a journal")
	}
	if _, err := os.Lstat(u.p.Path); err != nil {
		t.Error("removed", err)
	}
}

func TestPreenAndAppleAreNeverTheTarget(t *testing.T) {
	for _, id := range []string{preenID, preenID + ".helper", "com.apple.Safari"} {
		u := newUpdate(t)
		key := base64.StdEncoding.EncodeToString(u.public)
		makeApp(t, u.installed, program(cpuArm), "CFBundleIdentifier", id, "CFBundleVersion", "100", "SUPublicEDKey", key)
		u.app.BundleID = id
		u.newApp("CFBundleIdentifier", id)
		u.zipped()
		u.refused(ReasonFailed)
		if u.asked != 0 {
			t.Error(id, "downloaded")
		}
	}
}

// The engine ended before the last check, and the new app is not whole: the old
// one stays in the work folder and is named.
func TestSweepChecksTheNewApp(t *testing.T) {
	for name, bad := range map[string]signed{
		"broken":     {facts: codesig.Facts{Kind: codesig.Broken}, team: theTeam},
		"other team": {facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true}, team: "OTHER"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newRep(t)
			u.r.stage = func(n string) bool { return n == "swapped" }
			u.replace()
			u.d.verify = func(ctx context.Context, path string) (signed, error) {
				if path == u.installed {
					return bad, nil
				}
				return signedAs(ctx, path)
			}
			left, err := Sweep(context.Background(), u.d, u.trash)
			if err != nil || len(left) != 1 || u.oldAt(t) != "work" || len(u.trash.got) != 0 {
				t.Error(left, err, u.trash.got)
			}
		})
	}
}

func TestReplaceKeepsTheCheckedUpdateOfAnAppThatStays(t *testing.T) {
	u := newRep(t)
	u.r.Keep = true
	u.apps.left = u.main()
	got := u.replace()
	if !got.Kept || got.Reason != ReasonStillRunning || !u.p.Usable() {
		t.Fatalf("%+v", got)
	}
	u.apps.left, u.apps.running = nil, nil
	if got = u.replace(); got.Kept || got.State != StateInstalled {
		t.Fatalf("%+v", got)
	}
}

// The note of a reopen is out from before the swap until the last check.
func TestReplaceNoteIsOutWhileTheNewAppIsNotChecked(t *testing.T) {
	u := newRep(t)
	u.apps.running = u.main()
	noted := 0
	u.r.Owe = func(string, string, string) error { noted++; return nil }
	u.r.Settle = func(string, string) error { noted--; return nil }
	at := map[string]int{}
	u.r.stage = func(n string) bool {
		at[n] = noted
		return false
	}
	u.replace()
	if at["journal"] != 1 || at["before-swap"] != 0 || at["swapped"] != 0 || noted != 0 {
		t.Errorf("%v, at the end %d", at, noted)
	}
}

// An app that is to be replaced only when closed is asked nothing while it runs.
func TestReplaceOnlyClosed(t *testing.T) {
	u := newRep(t)
	u.r.Keep, u.r.OnlyClosed = true, true
	var steps []string
	u.r.Step = func(name string) { steps = append(steps, name) }
	got := u.replace()
	if got.State != StateUnchanged || got.Reason != ReasonOpen || !got.Kept || got.Ran || !u.p.Usable() {
		t.Fatalf("%+v", got)
	}
	if u.apps.quits != 0 || u.swaps != 0 || len(u.opened) != 0 || len(steps) != 0 {
		t.Fatal(u.apps.quits, u.swaps, u.opened, steps)
	}
	u.apps.running = nil
	if got = u.replace(); got.State != StateInstalled || got.Ran || u.apps.quits != 0 || len(u.opened) != 0 {
		t.Fatalf("%+v", got)
	}
}

// The person opens the app between the first look and the change of places.
func TestReplaceOnlyClosedOpenedInBetween(t *testing.T) {
	u := newRep(t)
	u.r.Keep, u.r.OnlyClosed = true, true
	u.apps.running = nil
	u.stage("journal", func() { u.apps.running = u.main() })
	got := u.replace()
	if got.State != StateUnchanged || got.Reason != ReasonOpen || !got.Kept || u.apps.quits != 0 || u.swaps != 0 {
		t.Fatalf("%+v", got)
	}
}
