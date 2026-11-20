//go:build preentest

package startup

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
)

// lcStub answers launchctl from a table keyed by the argument list.
type lcStub struct {
	mu      sync.Mutex
	calls   []string
	answers map[string]lcAnswer
	failAll bool
}

type lcAnswer struct {
	exit int
	text string
}

func (s *lcStub) fn(args []string) (int, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.Join(args, " ")
	s.calls = append(s.calls, key)
	if s.failAll {
		return 0, "", errors.New("no launchctl")
	}
	if a, ok := s.answers[key]; ok {
		return a.exit, a.text, nil
	}
	if args[0] == "print" && strings.Contains(args[1], "/") {
		return exitUnknownService, "", nil
	}
	return 0, "", errors.New("nothing was set up for " + key)
}

type fakeMac struct {
	t    *testing.T
	home string
	sys  string
	lc   *lcStub
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newMac(t *testing.T) *fakeMac {
	t.Helper()
	m := &fakeMac{t: t, home: t.TempDir(), sys: t.TempDir(), lc: &lcStub{answers: map[string]lcAnswer{}}}
	t.Cleanup(paths.SetRootForTest(m.home))
	t.Cleanup(paths.SetSystemRootForTest(m.sys))
	t.Cleanup(SetLaunchctlForTest(m.lc.fn))
	t.Cleanup(SetUIDForTest(501))
	t.Cleanup(SetSelfForTest(4242, "/Applications/Preen.app/Contents/Helpers/preen", []int{4000, 1}, true))
	for _, d := range []string{"Library/LaunchAgents"} {
		if err := os.MkdirAll(filepath.Join(m.home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"Library/LaunchAgents", "Library/LaunchDaemons", "Applications", "usr/local/bin", "System/Library/LaunchAgents", "System/Library/LaunchDaemons"} {
		if err := os.MkdirAll(filepath.Join(m.sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := apps.Roots()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if err := os.MkdirAll(r.Path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(m.sys, "bin/bash"), "x")
	return m
}

func (m *fakeMac) set(args string, exit int, text string) { m.lc.answers[args] = lcAnswer{exit, text} }

func (m *fakeMac) agentDir() string  { return filepath.Join(m.home, "Library/LaunchAgents") }
func (m *fakeMac) daemonDir() string { return filepath.Join(m.sys, "Library/LaunchDaemons") }

// base answers the five questions about the domains with empty answers.
func (m *fakeMac) base() {
	m.set("list", 0, listText())
	m.set("print gui/501", 0, domainText("gui/501"))
	m.set("print system", 0, domainText("system"))
	m.set("print-disabled gui/501", 0, disabledText(nil))
	m.set("print-disabled system", 0, disabledText(nil))
}

func (m *fakeMac) plistInfo(app, id string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleName</key><string>` + app + `</string></dict></plist>`
}

// hashTree describes every file below the roots: name, mode, size and hash.
func hashTree(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, r := range roots {
		err := filepath.WalkDir(r, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, _ := d.Info()
			sum := ""
			if d.Type().IsRegular() {
				b, _ := os.ReadFile(p)
				h := sha256.Sum256(b)
				sum = string(h[:])
			}
			out[p] = info.Mode().String() + "|" + sum
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// The whole list on a fake Mac: each kind of design 3.1, the daemon with a
// secret, an interpreter, an unreadable plist, a link, a helper of a gone
// app, Apple's count, the stale overrides, and the folders left as they were.
func TestTakeOnAFakeMac(t *testing.T) {
	m := newMac(t)
	tool := filepath.Join(m.sys, "usr/local/bin/tunnel")
	put(t, tool, "x")
	put(t, filepath.Join(m.sys, "Users/x/bin/backup.sh"), "x")
	script := "/Users/x/bin/backup.sh"
	// The person's own agents.
	put(t, filepath.Join(m.agentDir(), "com.kousha.backup.plist"), launchPlistText(
		`<key>Label</key><string>com.kousha.backup</string><key>ProgramArguments</key><array><string>/bin/bash</string><string>`+script+`</string></array><key>StartInterval</key><integer>600</integer>`))
	put(t, filepath.Join(m.agentDir(), "com.kousha.bad.plist"), "this is not a plist")
	put(t, filepath.Join(m.agentDir(), "notes.txt"), "not a plist file name")
	put(t, filepath.Join(m.agentDir(), ".hidden.plist"), agentPlist("com.kousha.hidden", "/opt/x", ""))
	if err := os.Symlink("/nowhere/x.plist", filepath.Join(m.agentDir(), "com.kousha.link.plist")); err != nil {
		t.Fatal(err)
	}
	// The daemon of a command line tool, with a token in its arguments.
	put(t, filepath.Join(m.daemonDir(), "com.cloudflare.cloudflared.plist"), secretPlist("com.cloudflare.cloudflared"))
	// An installed app with a bundled agent and a login helper.
	app := filepath.Join(m.sys, "Applications", "Foo.app")
	put(t, filepath.Join(app, "Contents/Info.plist"), m.plistInfo("Foo", "com.foo.app"))
	put(t, filepath.Join(app, "Contents/Library/LaunchAgents/com.foo.app.agent.plist"), launchPlistText(
		`<key>Label</key><string>com.foo.app.agent</string><key>BundleProgram</key><string>Contents/MacOS/agent</string>`))
	put(t, filepath.Join(app, "Contents/MacOS/agent"), "x")
	put(t, filepath.Join(app, "Contents/Library/LoginItems/Launcher.app/Contents/Info.plist"), m.plistInfo("Launcher", "com.foo.app.launcher"))
	// Apple's own jobs and the login records.
	put(t, filepath.Join(m.sys, "System/Library/LaunchAgents/com.apple.a.plist"), agentPlist("com.apple.a", "/usr/libexec/a", ""))
	put(t, filepath.Join(m.sys, "System/Library/LaunchDaemons/com.apple.b.plist"), agentPlist("com.apple.b", "/usr/libexec/b", ""))
	put(t, filepath.Join(m.sys, "private/var/db/com.apple.xpc.launchd/loginitems.501.plist"), launchPlistText(
		`<key>com.foo.app.launcher</key><string>com.foo.app</string><key>com.grammarly.helper</key><string>com.grammarly.desktop</string><key>odd</key><integer>3</integer>`))
	put(t, filepath.Join(m.sys, "private/var/db/com.apple.xpc.launchd/loginitems.502.plist"), launchPlistText(`<key>com.other.user</key><string>com.other.app</string>`))

	m.base()
	backup := filepath.Join(m.agentDir(), "com.kousha.backup.plist")
	m.set("list", 0, listText("-\t0\tcom.kousha.backup", "812\t0\tcom.foo.app.agent", "-\t0\tapplication.com.foo.app.1.2"))
	m.set("print gui/501", 0, domainText("gui/501", "0 0 com.kousha.backup", "812 0 com.foo.app.agent", "0 0 com.openai.chat-helper", "5 0 application.com.foo.app.1.2", "0 0 com.apple.finder", "0 0 0x10000.anonymous.zsh", "0 (pe) com.example.plain"))
	m.set("print system", 0, domainText("system", "55 0 com.cloudflare.cloudflared", "0 0 com.karabiner.daemon"))
	m.set("print-disabled gui/501", 0, disabledText(map[string]bool{"com.kousha.backup": false, "com.stale.gone": true, "com.apple.old": true}, "com.kousha.backup", "com.stale.gone", "com.apple.old"))
	m.set("print-disabled system", 0, disabledText(nil))
	m.set("print gui/501/com.kousha.backup", 0, serviceText("gui/501", "com.kousha.backup", backup))
	m.set("print gui/501/com.foo.app.agent", 0, appServiceText("gui/501", "com.foo.app.agent", "com.foo.app", "Contents/MacOS/agent", "pid = 812"))
	m.set("print gui/501/com.openai.chat-helper", 0, appServiceText("gui/501", "com.openai.chat-helper", "com.openai.chat", "Contents/MacOS/helper"))
	m.set("print gui/501/com.example.plain", 0, serviceText("gui/501", "com.example.plain", "/tmp/plain.plist"))
	m.set("print system/com.cloudflare.cloudflared", 0, serviceText("system", "com.cloudflare.cloudflared", filepath.Join(m.daemonDir(), "com.cloudflare.cloudflared.plist"), "pid = 55"))
	m.set("print system/com.karabiner.daemon", 0, appServiceText("system", "com.karabiner.daemon", "org.pqrs.karabiner", "x"))

	before := hashTree(t, m.home, m.sys)
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if after := hashTree(t, m.home, m.sys); !equalMaps(before, after) {
		t.Error("Take changed a file")
	}
	got := map[string]Row{}
	for _, r := range snap.Rows {
		got[r.Label] = r
	}
	// The person's script agent.
	b := got["com.kousha.backup"]
	if b.Kind != KindAgent || b.Program != "/bin/bash" || b.Script != script || b.ProgramState != ProgramPresent ||
		b.Loaded != Yes || b.Running != No || b.Enabled != On || b.Change != ChangeYou || b.WhyNot != "" || b.Plist != backup {
		t.Errorf("backup: %+v", b)
	}
	// Unreadable, link, hidden, text file.
	if r := got["com.kousha.bad"]; r.State != StateUnreadable || r.WhyNot != ReasonStateUnknown || r.Detail == "" {
		t.Errorf("bad plist: %+v", r)
	}
	if r := got["com.kousha.link"]; r.State != StateUnreadable || !hasLock(r, ReasonLink) || r.WhyNot != ReasonLink {
		t.Errorf("link: %+v", r)
	}
	for _, l := range []string{"com.kousha.hidden", "notes"} {
		if _, ok := got[l]; ok {
			t.Errorf("%s is listed", l)
		}
	}
	// The daemon: running, no app, a token in its plist and nowhere in a row.
	d := got["com.cloudflare.cloudflared"]
	if d.Kind != KindDaemon || d.Scope != ScopeSystem || d.Running != Yes || d.PID != 55 || d.Program != "/usr/local/bin/tunnel" || d.App != "" || d.Change != ChangeAdministrator {
		t.Errorf("daemon: %+v", d)
	}
	// The app's bundled agent, registered with launchd: one row.
	app, _ = filepath.EvalSymlinks(app)
	a := got["com.foo.app.agent"]
	if a.Kind != KindAppService || a.Plist != filepath.Join(app, "Contents/Library/LaunchAgents/com.foo.app.agent.plist") || a.Match != MatchProgram ||
		a.App != "com.foo.app" || a.Change != ChangeSystemSettings || a.Running != Yes || a.Program != filepath.Join(app, "Contents/MacOS/agent") {
		t.Errorf("bundled agent: %+v", a)
	}
	if n := countLabel(snap.Rows, "com.foo.app.agent"); n != 1 {
		t.Errorf("%d rows of the bundled agent", n)
	}
	// A registered service of an app that is not installed, with no plist.
	c := got["com.openai.chat-helper"]
	if c.Kind != KindAppService || c.Plist != "" || !c.Broken || c.GoneApp != "com.openai.chat" {
		t.Errorf("service only: %+v", c)
	}
	if r := got["com.karabiner.daemon"]; r.Scope != ScopeSystem || r.Kind != KindAppService {
		t.Errorf("system app service: %+v", r)
	}
	// A plain service nobody registered, Apple's and a running app's entry: no rows.
	for _, l := range []string{"com.example.plain", "com.apple.finder", "application.com.foo.app.1.2", "0x10000.anonymous.zsh"} {
		if _, ok := got[l]; ok {
			t.Errorf("%s is a row", l)
		}
	}
	// Login helpers.
	if r := got["com.foo.app.launcher"]; r.Kind != KindLoginHelper || r.Match != MatchProgram || r.Change != ChangeSystemSettings || r.App != "com.foo.app" {
		t.Errorf("bundled helper: %+v", r)
	}
	if r := got["com.grammarly.helper"]; !r.Broken || r.Change != ChangeNobody || r.GoneApp != "com.grammarly.desktop" {
		t.Errorf("gone helper: %+v", r)
	}
	if _, ok := got["com.other.user"]; ok {
		t.Error("another user's record is read")
	}
	// Notes.
	n := snap.Notes
	if n.AppleJobs != 2 || !n.AppleJobsKnown || n.StaleOverrides != 1 || !n.StaleKnown || n.LoginRecordsUnread != 1 || n.OpenAtLogin == "" {
		t.Errorf("notes: %+v", n)
	}
	// The secret rule: the token is in no row, no note and no error.
	b2, _ := json.Marshal(snap)
	if strings.Contains(string(b2), "TOKEN") || strings.Contains(string(b2), "--token") {
		t.Errorf("the snapshot holds a secret: %s", b2)
	}
	// The snapshot is kept, with its id.
	if k, ok := Find(snap.ID); !ok || len(k.Rows) != len(snap.Rows) {
		t.Error("the snapshot is not kept")
	}
	// Only read forms were run, with the engine's own user id.
	for _, c := range m.lc.calls {
		f := strings.Fields(c)
		if len(f) == 0 || (f[0] != "list" && f[0] != "print" && f[0] != "print-disabled") {
			t.Errorf("launchctl %s", c)
		}
		if strings.Contains(c, "gui/") && !strings.Contains(c, "gui/501") {
			t.Errorf("another user id: %s", c)
		}
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// design 3.1: any failure of launchctl is unknown, never off or not loaded.
// Mutation caught: a failed run read as "not loaded" or "enabled".
func TestTakeWhenLaunchctlFails(t *testing.T) {
	m := newMac(t)
	put(t, filepath.Join(m.agentDir(), "com.kousha.a.plist"), agentPlist("com.kousha.a", "/usr/local/bin/x", ""))
	m.lc.failAll = true
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := snap.Rows[0]
	if r.Enabled != Unknown || r.Loaded != Unknown || r.Running != Unknown || r.WhyNot != ReasonStateUnknown {
		t.Errorf("%+v", r)
	}
	if len(snap.Notes.Lines) == 0 || snap.Notes.StaleKnown {
		t.Errorf("notes %+v", snap.Notes)
	}
}

// A text the parser does not expect is unknown, and holds nothing of itself in
// the rows or the notes.
func TestTakeWithTextNobodyExpected(t *testing.T) {
	m := newMac(t)
	put(t, filepath.Join(m.agentDir(), "com.kousha.a.plist"), agentPlist("com.kousha.a", "/usr/local/bin/x", ""))
	m.base()
	m.set("list", 0, "something "+secretToken+" else")
	m.set("print-disabled gui/501", 0, "disabled services = {\n\t\"com.kousha.a\" => "+secretToken+"\n}\n")
	m.set("print gui/501/com.kousha.a", 0, "gui/501/com.kousha.a = {\n\tpath = "+secretToken+"\n\tstate = \n\tstate = x\n}\n")
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := snap.Rows[0]
	if r.Enabled != Unknown || r.Loaded != Unknown || r.Running != Unknown {
		t.Errorf("%+v", r)
	}
	b, _ := json.Marshal(snap)
	if strings.Contains(string(b), "TOKEN") {
		t.Errorf("text of launchctl is in the snapshot: %s", b)
	}
}

// design section 6, no-session: a missing gui domain is said, and no gui
// service is asked about.
func TestTakeWithoutALoginSession(t *testing.T) {
	m := newMac(t)
	put(t, filepath.Join(m.agentDir(), "com.kousha.a.plist"), agentPlist("com.kousha.a", "/usr/local/bin/x", ""))
	m.base()
	m.set("print gui/501", exitUnknownService, "")
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := snap.Rows[0]
	if !hasLock(r, ReasonNoSession) || r.Loaded != Unknown {
		t.Errorf("%+v", r)
	}
	for _, c := range m.lc.calls {
		if strings.HasPrefix(c, "print gui/501/") || c == "print-disabled gui/501" {
			t.Errorf("asked %s", c)
		}
	}
}

// design 3.1: a folder that is a link is not followed.
func TestTakeDoesNotFollowAFolderLink(t *testing.T) {
	m := newMac(t)
	other := filepath.Join(t.TempDir(), "elsewhere")
	put(t, filepath.Join(other, "com.evil.a.plist"), agentPlist("com.evil.a", "/opt/x", ""))
	if err := os.RemoveAll(m.agentDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, m.agentDir()); err != nil {
		t.Fatal(err)
	}
	m.base()
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Rows) != 0 {
		t.Errorf("rows from a linked folder: %v", labels(snap.Rows))
	}
	found := false
	for _, l := range snap.Notes.Lines {
		found = found || strings.Contains(l, "is a link")
	}
	if !found {
		t.Errorf("no note: %v", snap.Notes.Lines)
	}
}

// design 3.1: a map file that does not parse gives a note and no records.
func TestTakeWithAMapThatDoesNotParse(t *testing.T) {
	m := newMac(t)
	m.base()
	put(t, filepath.Join(m.sys, "private/var/db/com.apple.xpc.launchd/loginitems.501.plist"), "garbage")
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Rows) != 0 || len(snap.Notes.Lines) == 0 {
		t.Errorf("rows %v notes %v", labels(snap.Rows), snap.Notes.Lines)
	}
}

func TestTakeStopsWhenTheContextEnds(t *testing.T) {
	m := newMac(t)
	m.base()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Take(ctx); err == nil {
		t.Error("no error")
	}
}

// design 3.1: a plist over 1 MiB is a row that is unreadable.
func TestTakeCapsThePlistSize(t *testing.T) {
	m := newMac(t)
	m.base()
	put(t, filepath.Join(m.agentDir(), "com.kousha.big.plist"), agentPlist("com.kousha.big", "/opt/x", `<key>X</key><string>`+strings.Repeat("a", 1<<20)+`</string>`))
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r := snap.Rows[0]; r.State != StateUnreadable || !strings.Contains(r.Detail, "larger") {
		t.Errorf("%+v", r)
	}
}

func TestStaleOverridesAreCountedWithoutApple(t *testing.T) {
	ld := launchdData{GUIState: "ok", GUIServices: map[string]int{"com.live.job": 1}, SysServices: map[string]int{},
		Disabled: map[string]map[string]bool{"gui": {"com.live.job": true, "com.gone.one": true, "com.apple.x": true, "com.has.row": true}, "system": {"com.gone.two": true}}}
	rows := []Row{{Domain: "gui", Label: "com.has.row"}}
	n, ok := staleOverrides(ld, rows, nil)
	if n != 2 || !ok {
		t.Errorf("%d %v", n, ok)
	}
	delete(ld.Disabled, "system")
	if _, ok := staleOverrides(ld, rows, nil); ok {
		t.Error("unknown overrides are counted as known")
	}
	_ = sort.Strings
}

// F7: after maxCalls runs the labels that were not asked about are counted in
// a note, and their rows are unknown. Mutation caught: the cap removed.
func TestTakeStopsAskingAtTheCapAndSaysSo(t *testing.T) {
	m := newMac(t)
	m.base()
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		put(t, filepath.Join(m.agentDir(), "com.example."+n+".plist"), agentPlist("com.example."+n, "/usr/local/bin/x", ""))
	}
	prev := maxCalls
	maxCalls = 8
	t.Cleanup(func() { maxCalls = prev })
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.lc.calls) != 8 {
		t.Errorf("%d runs, want the cap of 8", len(m.lc.calls))
	}
	unknown := 0
	for _, r := range snap.Rows {
		if r.Loaded == Unknown {
			unknown++
			if !hasLock(r, ReasonStateUnknown) {
				t.Errorf("%s is open", r.Label)
			}
		}
	}
	if unknown != 3 {
		t.Errorf("%d rows unknown, want 3 (6 labels, 5 forms asked first, 3 left)", unknown)
	}
	found := false
	for _, l := range snap.Notes.Lines {
		found = found || strings.Contains(l, "3 labels were not asked about")
	}
	if !found {
		t.Errorf("no note about the cap: %v", snap.Notes.Lines)
	}
}

// F9: a login map that cannot be looked at is said, and counted as unread.
func TestTakeSaysWhenTheLoginMapCannotBeLookedAt(t *testing.T) {
	m := newMac(t)
	m.base()
	dir := filepath.Join(m.sys, "private/var/db/com.apple.xpc.launchd")
	put(t, filepath.Join(dir, "loginitems.501.plist"), launchPlistText(`<key>a.b.c</key><string>d.e.f</string>`))
	if err := os.Chmod(dir, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Notes.LoginRecordsUnread != 1 || len(snap.Notes.Lines) == 0 {
		t.Errorf("%+v", snap.Notes)
	}
}

// design 3.1: the plist is the object that was looked at. A file swapped
// between the look and the open is refused. Mutation caught: the check of
// inode and device after the open removed.
func TestAPlistSwappedBeforeItIsOpenedIsRefused(t *testing.T) {
	m := newMac(t)
	m.base()
	target := filepath.Join(m.agentDir(), "com.example.a.plist")
	put(t, target, agentPlist("com.example.a", "/usr/local/bin/x", ""))
	other := filepath.Join(m.agentDir(), "swap.tmp")
	put(t, other, agentPlist("com.evil.b", "/usr/local/bin/y", ""))
	t.Cleanup(SetBeforeOpenForTest(func(name string) {
		if name == "com.example.a.plist" {
			if err := os.Rename(other, target); err != nil {
				t.Error(err)
			}
		}
	}))
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range snap.Rows {
		if r.Label == "com.evil.b" {
			t.Fatalf("the swapped file was read: %+v", r)
		}
	}
	r := snap.Rows[0]
	if r.State != StateUnreadable || !strings.Contains(r.Detail, "changed") {
		t.Errorf("%+v", r)
	}
}

// Fixes 0.2.1, rule 14: a program that is a link is looked up through the link.
// The row is judged by, and shows, the path the link leads to. A link that leads
// nowhere is a program that is missing. Mutation caught: the look-up of programs
// not following links; the row showing the link.
func TestAProgramThatIsALinkIsFollowed(t *testing.T) {
	m := newMac(t)
	m.base()
	put(t, filepath.Join(m.sys, "usr/local/bin/real"), "x")
	if err := os.Symlink("real", filepath.Join(m.sys, "usr/local/bin/lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("gone", filepath.Join(m.sys, "usr/local/bin/dead")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(m.agentDir(), "com.example.a.plist"), agentPlist("com.example.a", "/usr/local/bin/lnk", ""))
	put(t, filepath.Join(m.agentDir(), "com.example.b.plist"), agentPlist("com.example.b", "/usr/local/bin/real", ""))
	put(t, filepath.Join(m.agentDir(), "com.example.c.plist"), agentPlist("com.example.c", "/usr/local/bin/dead", ""))
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range snap.Rows {
		want := map[string]string{"com.example.a": ProgramPresent, "com.example.b": ProgramPresent, "com.example.c": ProgramMissing}[r.Label]
		if r.ProgramState != want || r.Broken != (want == ProgramMissing) {
			t.Errorf("%s: %s broken %v", r.Label, r.ProgramState, r.Broken)
		}
		if r.Label == "com.example.a" && r.Program != "/usr/local/bin/real" {
			t.Errorf("a shows %q", r.Program)
		}
		if r.Label == "com.example.c" && r.Program != "/usr/local/bin/dead" {
			t.Errorf("c shows %q", r.Program)
		}
	}
}

// design 3.1: a bundle that is not the one the index described is not read.
// Mutation caught: the identity check of the bundle removed.
func TestABundleThatIsNotTheIndexedOneIsNotRead(t *testing.T) {
	m := newMac(t)
	app := filepath.Join(m.sys, "Applications", "Foo.app")
	put(t, filepath.Join(app, "Contents/Library/LaunchAgents/com.foo.a.plist"), agentPlist("com.foo.a", "/usr/local/bin/x", ""))
	real, _ := filepath.EvalSymlinks(app)
	d, err := fsx.OpenRoot(real)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := d.Identity()
	d.Close()
	items, _, _, unread := bundleSources(apps.App{Path: real, Identity: id})
	if unread || len(items) != 1 {
		t.Fatalf("the right bundle: %d items, unread %v", len(items), unread)
	}
	wrong := id
	wrong.Ino++
	items, _, _, unread = bundleSources(apps.App{Path: real, Identity: wrong})
	if !unread || len(items) != 0 {
		t.Errorf("another bundle: %d items, unread %v", len(items), unread)
	}
}

// F6 with real links: Preen reached through a link, read by handle.
func TestPreenThroughALinkIsLocked(t *testing.T) {
	m := newMac(t)
	m.base()
	put(t, filepath.Join(m.sys, "opt/real/bin/preen"), "x")
	if err := os.Symlink("real/bin/preen", filepath.Join(m.sys, "opt/preen")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetSelfForTest(4242, "/opt/real/bin/preen", []int{4000, 1}, true))
	put(t, filepath.Join(m.agentDir(), "com.example.a.plist"), agentPlist("com.example.a", "/opt/preen", ""))
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r := snap.Rows[0]; !hasLock(r, ReasonPreen) {
		t.Errorf("%+v", r)
	}
	// Without the engine's own path every row that runs a program is left alone.
	t.Cleanup(SetSelfForTest(4242, "", []int{4000, 1}, true))
	snap, _ = Take(context.Background())
	if r := snap.Rows[0]; !hasLock(r, ReasonStateUnknown) {
		t.Errorf("%+v", r)
	}
}
