//go:build preentest

package serve

// update_install on one made app in a temporary folder, from a local server.
// ditto and the change of places are real; the quit, the Trash, the signature,
// Gatekeeper and the opening are stand-ins.

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/updates"
)

type instApps struct {
	running []memory.SetMember
	refusal *memory.Refusal
	// stays: the app is asked to quit and goes on running.
	stays atomic.Bool
	quits atomic.Int32
}

func (a *instApps) RunningSet(context.Context, memory.UninstallApp) (memory.QuitSet, error) {
	return memory.QuitSet{Members: a.running, Refusal: a.refusal}, nil
}
func (a *instApps) Programs(memory.UninstallApp) ([]string, error) { return nil, nil }
func (a *instApps) Quit(_ context.Context, l memory.Logger, _ memory.UninstallApp, _ memory.UninstallOptions) (memory.UninstallResult, error) {
	a.quits.Add(1)
	if !a.stays.Load() {
		a.running = nil
	}
	return memory.UninstallResult{State: memory.StateQuit}, l.AppendQuit(records.QuitRecord{Name: "Tool", State: records.QuitDone})
}
func (a *instApps) WaitClear(context.Context, memory.UninstallApp) ([]memory.SetMember, error) {
	return a.running, nil
}
func (a *instApps) StillRunning(context.Context, memory.UninstallApp) ([]memory.SetMember, error) {
	return a.running, nil
}

type dirTrash string

func (d dirTrash) Move(p string) (string, error) {
	to := filepath.Join(string(d), filepath.Base(p))
	return to, os.Rename(p, to)
}

type install struct {
	t         *testing.T
	c         *client
	s         *server
	root      string
	installed string
	store     *records.Store
	apps      *instApps
	downloads atomic.Int32
	tools     atomic.Int32
	hold      chan struct{} // the download waits while it is open
	proxied   atomic.Bool
	item      string
}

func madeApp(t *testing.T, at, id, version, build, key string) {
	t.Helper()
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
		`<key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleExecutable</key><string>tool</string>` +
		`<key>CFBundleShortVersionString</key><string>` + version + `</string><key>CFBundleVersion</key><string>` + build + `</string>` +
		`<key>SUPublicEDKey</key><string>` + key + `</string></dict></plist>`
	// A thin Mach-O file for the processor of this Mac: an app for another one is refused.
	cpu := byte(0x0c) // Apple silicon
	if runtime.GOARCH == "amd64" {
		cpu = 0x07
	}
	program := []byte{0xcf, 0xfa, 0xed, 0xfe, cpu, 0, 0, 1, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	if err := os.MkdirAll(filepath.Join(at, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"Info.plist": []byte(plist), "MacOS/tool": program} {
		if err := os.WriteFile(filepath.Join(at, "Contents", name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func newInstall(t *testing.T, id string) *install {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u := &install{t: t, root: root, installed: filepath.Join(root, "Applications", "Tool.app"), apps: &instApps{}}
	home := filepath.Join(root, "home")
	trashDir := filepath.Join(root, "Trash")
	for _, d := range []string{filepath.Join(home, "Library", "Application Support"), trashDir, filepath.Join(root, "stage")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	public, private, _ := ed25519.GenerateKey(nil)
	key := base64.StdEncoding.EncodeToString(public)
	madeApp(t, u.installed, id, "1.0", "100", key)
	madeApp(t, filepath.Join(root, "stage", "Tool.app"), id, "2.0", "200", key)
	zip := filepath.Join(root, "new.zip")
	if err := exec.Command("/usr/bin/ditto", "-c", "-k", filepath.Join(root, "stage"), zip).Run(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(zip)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.downloads.Add(1)
		if u.hold != nil {
			select {
			case <-u.hold:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	web := updates.NewForTest(pool,
		func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		})
	web.ProxyForTest(u.proxied.Load)
	if u.store, err = records.Open(filepath.Join(root, "records")); err != nil {
		t.Fatal(err)
	}
	check := func(_ context.Context, path string) (codesig.Facts, string, error) {
		// By what is there, not by the place: the two apps change places.
		build := "200"
		if b, _ := os.ReadFile(filepath.Join(path, "Contents", "Info.plist")); strings.Contains(string(b), "<string>1.0</string>") {
			build = "100"
		}
		return codesig.Facts{Kind: codesig.DeveloperID, Valid: true, CDHash: "SECRETHASH" + build}, "SECRETTEAM", nil
	}
	run := func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
		switch path {
		case "/usr/sbin/spctl":
			return nil, nil
		case "/usr/bin/ditto":
			return nil, exec.CommandContext(ctx, path, args...).Run()
		}
		return nil, errors.New("not in this test")
	}
	u.s = testServer(&fakeEngine{store: u.store})
	u.s.home = func() (string, error) { return home, nil }
	u.s.uid = func() uint32 { return 501 }
	u.s.updatesStandIn = gives(updates.List{Apps: []updates.Result{
		{State: updates.StateNewer, App: updates.App{Name: "Tool", Path: u.installed, BundleID: id, Version: "1.0", Build: "100",
			Source: updates.SourceSparkle, PublicKey: key, Feed: "https://secret-feed.example/appcast"},
			Release: &updates.Release{Version: "2.0", Build: "200", Archive: "https://example.com/SECRETPATH.zip",
				Length: int64(len(data)), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(private, data))}},
		row("Other", updates.StateCurrent, nil),
	}})
	u.s.toolsStandIn = func(h string, log memory.Logger, protected func(string) bool) (updateTools, error) {
		u.tools.Add(1)
		roots := []apps.Root{{Name: apps.RootApplications, Path: filepath.Join(root, "Applications")}}
		d, err := updates.NewDepsForTest(web, h, roots, check, run)
		return updateTools{deps: d, trash: dirTrash(trashDir), replace: updates.NewReplaceDepsForTest(u.apps, log, dirTrash(trashDir),
			func(context.Context, string, string) error { return nil }, protected, check)}, err
	}
	u.c = start(t, u.s)
	u.c.hello()
	return u
}

// next reads lines until one of the type wanted and gives all of them.
func (u *install) next(want string) (map[string]any, []string) {
	u.t.Helper()
	var seen []string
	for {
		l := raw(u.t, u.c)
		seen = append(seen, string(l))
		var m map[string]any
		if err := json.Unmarshal(l, &m); err != nil {
			u.t.Fatal(err)
		}
		if m["type"] == want {
			return m, seen
		}
		if m["type"] == "error" {
			u.t.Fatal(string(l))
		}
	}
}

// list checks and keeps the ids of the two rows.
func (u *install) list() string {
	u.t.Helper()
	check(u.c, "l")
	m, _ := u.next("updates")
	var other string
	for _, a := range m["apps"].([]any) {
		row := a.(map[string]any)
		if row["name"] == "Tool" {
			u.item = row["id"].(string)
		} else {
			other = row["id"].(string)
		}
	}
	return other
}

func (u *install) ask(req, item, version string) {
	u.c.sendJSON(map[string]string{"type": "update_install", "request_id": req, "id": item, "new_version": version})
}

func (u *install) refused(want string) {
	u.t.Helper()
	l := raw(u.t, u.c)
	var m map[string]any
	if json.Unmarshal(l, &m); m["type"] != "error" || m["code"] != want {
		u.t.Errorf("got %s, want %s", l, want)
	}
}

func (u *install) version() string {
	b, _ := os.ReadFile(filepath.Join(u.installed, "Contents", "Info.plist"))
	if strings.Contains(string(b), "<string>2.0</string>") {
		return "2.0"
	}
	return "1.0"
}

func TestUpdateInstall(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.apps.running = []memory.SetMember{{PID: 7, BundlePath: u.installed, Main: true, Kind: memory.MemberApplication}}
	u.list()
	u.ask("i", u.item, "2.0")
	done, lines := u.next("update_done")
	want := map[string]any{"type": "update_done", "request_id": "i", "id": u.item, "state": "installed", "reason": "",
		"version": "2.0", "in_trash": true, "ran": true, "reopened": true, "no_key": false}
	for k, v := range want {
		if done[k] != v {
			t.Error(k, done[k])
		}
	}
	if u.version() != "2.0" {
		t.Error("not installed")
	}
	all := strings.Join(lines, "\n")
	for _, secret := range []string{"SECRET", "secret-", "https:", "example.com/", u.root + "/home"} {
		if strings.Contains(all, secret) {
			t.Error("the stream holds", secret)
		}
	}
	steps := ""
	for _, l := range lines {
		var m map[string]any
		json.Unmarshal([]byte(l), &m)
		if s, _ := m["step"].(string); m["type"] == "update_progress" && !strings.HasSuffix(steps, s+" ") {
			steps += s + " "
		}
	}
	if steps != "download check quit replace " {
		t.Error(steps)
	}
	var line *records.UpdateRecord
	var quits []records.QuitRecord
	if err := u.store.ReadEntries(func(e records.Entry) error {
		if e.Update != nil {
			line = e.Update
		}
		if e.Quit != nil {
			quits = append(quits, *e.Quit)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if line == nil || line.Name != "Tool" || line.From != "1.0" || line.To != "2.0" || line.State != "installed" ||
		len(quits) != 1 || quits[0].Via != records.ViaUpdate {
		t.Error(line, quits)
	}
	// The id is used up.
	u.ask("again", u.item, "2.0")
	u.refused("update-changed")
}

func TestUpdateInstallRefused(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.ask("before", "u0", "2.0")
	u.refused("update-changed")
	other := u.list()
	old := u.item
	u.list()
	for _, c := range []struct{ item, version string }{{old, "2.0"}, {u.item, "3.0"}, {u.item, ""}, {other, "2.0"}, {"", "2.0"}} {
		u.ask("r", c.item, c.version)
		u.refused("update-changed")
	}
	u.c.send(`{"type":"update_install","request_id":"x","id":"a","new_version":"2.0","path":"/x"}`)
	u.refused("bad-request")
	u.c.send(`{"type":"update_install","request_id":"y","id":"a"}`)
	u.refused("bad-request")
	u.s.uid = func() uint32 { return 0 }
	u.ask("root", u.item, "2.0")
	u.refused("updates-as-root")
	if u.downloads.Load() != 0 || u.apps.quits.Load() != 0 || u.version() != "1.0" {
		t.Error("something was done")
	}
}

func TestUpdateInstallOneAtATime(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.list()
	u.hold = make(chan struct{})
	u.ask("i", u.item, "2.0")
	u.next("update_progress")
	u.ask("j", u.item, "2.0")
	u.refused("updates-busy")
	check(u.c, "c")
	u.refused("updates-busy")
	for _, req := range []string{
		`{"type":"execute","request_id":"e","plan":"p","dry_run":true}`,
		`{"type":"protect_execute","request_id":"p","plan":"p","dry_run":true}`,
		`{"type":"agents_execute","request_id":"a","plan_id":"p","dry_run":true}`,
	} {
		u.c.send(req)
		u.refused("busy")
	}
	u.s.mu.Lock()
	for _, kind := range []string{"maintenance_run", "snapshots_delete", "protect_root_execute"} {
		if code, _ := u.s.updateClash(kind); code != "busy" {
			t.Error(kind, code)
		}
	}
	u.s.mu.Unlock()
	close(u.hold)
	if done, _ := u.next("update_done"); done["state"] != "installed" {
		t.Error(done)
	}
}

func TestNoUpdateWhileSomethingRuns(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.list()
	for kind := range besideUpdate {
		u.s.mu.Lock()
		u.s.jobs["held"] = &job{kind: kind, cancel: func() {}}
		u.s.mu.Unlock()
		u.ask("i", u.item, "2.0")
		u.refused("busy")
		u.s.mu.Lock()
		delete(u.s.jobs, "held")
		u.s.mu.Unlock()
	}
	if u.downloads.Load() != 0 {
		t.Error("downloaded")
	}
}

func TestUpdateInstallCancel(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.list()
	u.hold = make(chan struct{})
	defer close(u.hold)
	u.ask("i", u.item, "2.0")
	u.next("update_progress")
	u.c.send(`{"type":"cancel","request_id":"c","target":"i"}`)
	done, _ := u.next("update_done")
	if done["state"] != "unchanged" || done["reason"] != "cancelled" || u.version() != "1.0" || u.apps.quits.Load() != 0 {
		t.Error(done)
	}
}

func TestUpdateInstallProtectedRuns(t *testing.T) {
	u := newInstall(t, "com.1password.1password")
	u.apps.running = []memory.SetMember{{PID: 7, BundlePath: u.installed, Main: true, Kind: memory.MemberApplication}}
	u.list()
	u.ask("i", u.item, "2.0")
	done, _ := u.next("update_done")
	if done["state"] != "unchanged" || done["reason"] != "protected" || u.downloads.Load() != 0 || u.apps.quits.Load() != 0 {
		t.Error(done)
	}
}

// What stands in the way is said before anything is downloaded.
func TestUpdateInstallBlockedBeforeTheDownload(t *testing.T) {
	for reason, m := range map[string]memory.SetMember{
		"other-copy": {PID: 7, BundlePath: "/elsewhere/Tool.app", Matched: memory.MatchOwner, Kind: memory.MemberOther},
		"background": {PID: 7, Kind: memory.MemberOther},
	} {
		u := newInstall(t, "com.example.tool")
		if reason == "background" {
			m.BundlePath = u.installed
			u.apps.refusal = &memory.Refusal{Reason: memory.UninstallRefused}
		}
		u.apps.running = []memory.SetMember{m}
		u.list()
		u.ask("i", u.item, "2.0")
		done, _ := u.next("update_done")
		if done["state"] != "unchanged" || done["reason"] != reason || u.downloads.Load() != 0 || u.apps.quits.Load() != 0 {
			t.Error(reason, done)
		}
	}
}

// A proxy that is set after the list: nothing is asked.
func TestUpdateInstallProxy(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.list()
	u.proxied.Store(true)
	u.ask("i", u.item, "2.0")
	done, _ := u.next("update_done")
	if done["state"] != "unchanged" || done["reason"] != "proxy" || u.downloads.Load() != 0 || u.version() != "1.0" {
		t.Error(done)
	}
}

// A work folder that cannot be settled is named by a check and by an update.
func TestUpdateLeftovers(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	work := filepath.Join(u.root, "home", "Library", "Application Support", "Preen", "updates", strings.Repeat("ab", 16))
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "journal.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(u.c, "l")
	left, _ := u.next("leftover")
	if left["path"] != work || left["request_id"] != "l" || left["name"] != "" {
		t.Error(left)
	}
	u.next("updates")
	u.list()
	u.ask("i", u.item, "2.0")
	// The check of list() names it too.
	left, _ = u.next("leftover")
	if left["request_id"] != "i" {
		t.Error(left)
	}
	u.next("update_done")
	if _, err := os.Lstat(work); err != nil {
		t.Error("removed", err)
	}
}

// Nothing is asked of a server and nothing is swept before the person asks.
func TestNothingIsSweptAtTheStart(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	var checks atomic.Int32
	u.s.updatesStandIn = func(context.Context, string, func(int, int)) (updates.List, error) {
		checks.Add(1)
		return updates.List{}, nil
	}
	s := u.s
	s.eng.(*fakeEngine).scan = func(context.Context, []string, func(scanner.Item)) (*scanner.Session, error) {
		return nil, errors.New("no scan in this test")
	}
	for i, typ := range []string{"status", "scan", "startup", "memory", "vitals", "roots", "helper_state", "wifi_list", "permissions"} {
		u.c.send(`{"type":"` + typ + `","request_id":"r` + strconv.Itoa(i) + `"}`)
	}
	time.Sleep(500 * time.Millisecond)
	_ = u.c.finish()
	if checks.Load() != 0 || u.tools.Load() != 0 || u.downloads.Load() != 0 {
		t.Error("asked", checks.Load(), u.tools.Load(), u.downloads.Load())
	}
}

// An app that does not quit leaves the checked update: the next try uses it
// and downloads nothing.
func TestUpdateKeptForTheNextTry(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.apps.running = []memory.SetMember{{PID: 7, BundlePath: u.installed, Main: true, Kind: memory.MemberApplication}}
	u.apps.stays.Store(true)
	u.list()
	u.ask("i", u.item, "2.0")
	done, _ := u.next("update_done")
	if done["reason"] != "still-running" || u.version() != "1.0" || u.downloads.Load() != 1 {
		t.Fatal(done, u.downloads.Load())
	}
	u.apps.stays.Store(false)
	u.ask("j", u.item, "2.0")
	done, _ = u.next("update_done")
	if done["state"] != "installed" || u.version() != "2.0" || u.downloads.Load() != 1 {
		t.Fatal(done, u.downloads.Load())
	}
}

func (u *install) askClosed(req string) {
	u.c.sendJSON(map[string]any{"type": "update_install", "request_id": req, "id": u.item, "new_version": "2.0", "only_closed": true})
}

// An app that runs keeps running: its update is downloaded once, survives the
// next check, and is installed when the app is closed.
func TestUpdateOnlyClosed(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.apps.running = []memory.SetMember{{PID: 7, BundlePath: u.installed, Main: true, Kind: memory.MemberApplication}}
	for range 2 {
		u.list()
		u.askClosed("i")
		done, _ := u.next("update_done")
		if done["state"] != "unchanged" || done["reason"] != "open" || u.version() != "1.0" {
			t.Fatal(done)
		}
	}
	u.apps.running = nil
	u.askClosed("j")
	done, _ := u.next("update_done")
	if done["state"] != "installed" || done["ran"] != false || u.version() != "2.0" {
		t.Fatal(done)
	}
	if u.downloads.Load() != 1 || u.apps.quits.Load() != 0 {
		t.Error(u.downloads.Load(), u.apps.quits.Load())
	}
}

// A kept update that is too old, or whose app is another one now, is not used.
func TestUpdateKeptIsCheckedAgain(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.apps.running = []memory.SetMember{{PID: 7, BundlePath: u.installed, Main: true, Kind: memory.MemberApplication}}
	u.list()
	u.askClosed("i")
	u.next("update_done")
	u.s.mu.Lock()
	u.s.kept[0].since = time.Now().Add(-maxKeptAge - time.Hour)
	u.s.mu.Unlock()
	u.askClosed("j")
	u.next("update_done")
	if u.downloads.Load() != 2 {
		t.Fatal("an old one was used", u.downloads.Load())
	}
	// Another app stands at the place now.
	other := filepath.Join(u.root, "other.app")
	if err := errors.Join(exec.Command("/bin/cp", "-R", u.installed, other).Run(), os.RemoveAll(u.installed), os.Rename(other, u.installed)); err != nil {
		t.Fatal(err)
	}
	u.apps.running = nil
	u.askClosed("k")
	if done, _ := u.next("update_done"); done["state"] != "unchanged" || done["reason"] != "changed" || u.version() != "1.0" {
		t.Fatal(done)
	}
	u.c.send(`{"type":"update_install","request_id":"x","id":"a","new_version":"2.0","only_closed":"yes"}`)
	u.refused("bad-request")
}

func TestKeptUpdatesAreBounded(t *testing.T) {
	s := testServer(&fakeEngine{})
	for i := range maxKept + 2 {
		s.keep(&keptUpdate{path: fmt.Sprint(i), size: 1})
	}
	if len(s.kept) != maxKept || s.kept[0].path != "2" {
		t.Fatal(len(s.kept))
	}
	s.keep(&keptUpdate{path: "large", size: maxKeptBytes})
	if len(s.kept) != 1 || s.kept[0].path != "large" {
		t.Fatal(len(s.kept))
	}
}

// An update whose "asked" line cannot be written is not run.
func TestUpdateNotRunWhenTheLogCannotBeWritten(t *testing.T) {
	u := newInstall(t, "com.example.tool")
	u.list()
	if err := os.Remove(filepath.Join(u.store.Dir(), "operations.jsonl")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(u.store.Dir(), "operations.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	u.ask("i", u.item, "2.0")
	u.refused("updates-failed")
	if u.version() != "1.0" || u.downloads.Load() != 0 {
		t.Fatal("the update ran")
	}
}
