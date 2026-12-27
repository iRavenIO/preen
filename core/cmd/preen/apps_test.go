//go:build preentest

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/trash"
)

func plistFor(id, name string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
		`<key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleName</key><string>` + name + `</string></dict></plist>`
}

func putText(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// appsEnv is a fake home and a fake system root with one installed app, parts of
// it and an old leftover. Nothing here asks the real Launch Services, Spotlight
// or process list, and the real /Applications is never looked at.
type appsEnv struct {
	home, sys, root string
}

func appsHome(t *testing.T) *appsEnv {
	t.Helper()
	home := fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	t.Cleanup(apps.SetLaunchServicesForTest(nil))
	t.Cleanup(apps.SetLastOpenedForTest(func(string) (time.Time, bool) {
		return time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC), true
	}))
	t.Cleanup(apps.SetRunningIDsForTest(nil))
	t.Cleanup(apps.SetWritableForTest(nil))
	t.Cleanup(engine.SetAllowNotReadyForTest(true))
	rs, err := apps.Roots()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if err := os.MkdirAll(r.Path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := apps.AppRoot()
	if err != nil {
		t.Fatal(err)
	}
	putText(t, filepath.Join(root, "Acme Foo.app", "Contents", "Info.plist"), plistFor("com.acme.foo", "Acme Foo"))
	putText(t, filepath.Join(home, "Library/Caches/com.acme.foo/c"), "cache")
	putText(t, filepath.Join(home, "Library/Application Support/com.acme.foo/x"), "data")
	putText(t, filepath.Join(home, "Library/Application Support/Acme Foo/n"), "by name")
	putText(t, filepath.Join(home, "Library/Application Support/com.gone.old.app/x"), "data")
	putText(t, filepath.Join(home, "Library/Application Scripts/com.gone.old.app/x"), "data")
	old := time.Now().Add(-60 * 24 * time.Hour)
	for _, p := range []string{
		filepath.Join(home, "Library/Application Scripts/com.gone.old.app/x"),
		filepath.Join(home, "Library/Application Scripts/com.gone.old.app"),
		filepath.Join(home, "Library/Application Support/com.gone.old.app/x"),
		filepath.Join(home, "Library/Application Support/com.gone.old.app"),
	} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	return &appsEnv{home: home, sys: sys, root: root}
}

// norm writes the fake home and the fake system root as placeholders.
func (e *appsEnv) norm(s string) string {
	return normalise(strings.ReplaceAll(s, e.sys, "$SYS"), e.home)
}

func TestScanApplicationsText(t *testing.T) {
	e := appsHome(t)
	r := runCmd(t, opts{}, "scan", "applications")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "scan-applications.txt", e.norm(r.stdout))
	if !strings.Contains(r.stdout, "Acme Foo (com.acme.foo)") || !strings.Contains(r.stdout, "last opened") {
		t.Errorf("the app line is missing:\n%s", r.stdout)
	}
}

// A bundle that cannot be moved shows its reason in words, under its app.
func TestScanApplicationsShowsABlockedBundleInWords(t *testing.T) {
	e := appsHome(t)
	putText(t, filepath.Join(e.root, "Acme Foo.app", "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
	r := runCmd(t, opts{}, "scan", "applications")
	out := e.norm(r.stdout)
	if !strings.Contains(out, appReasonText(plan.RuleBundle, "needs-admin")) {
		t.Errorf("no words for needs-admin:\n%s", out)
	}
	if strings.Contains(out, scanner.NoteViaFinder) {
		t.Errorf("a bundle with a daemon says the Finder moves it:\n%s", out)
	}
}

// A bundle that only the Finder can move is listed with its note and is not
// blocked, in the text and in the JSON.
func TestScanApplicationsShowsABundleThatGoesThroughTheFinder(t *testing.T) {
	e := appsHome(t)
	t.Cleanup(apps.SetWritableForTest(func(string) bool { return false }))
	r := runCmd(t, opts{}, "scan", "applications")
	out := e.norm(r.stdout)
	if !strings.Contains(out, scanner.NoteViaFinder) || strings.Contains(out, appReasonText(plan.RuleBundle, "needs-admin")) {
		t.Errorf("the note is missing, or the bundle is shown blocked:\n%s", out)
	}
	r = runCmd(t, opts{}, "scan", "applications", "--json")
	var js jsonScan
	if err := json.Unmarshal([]byte(r.stdout), &js); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range js.Items {
		if it.Part == "bundle" {
			found = true
			if !it.ViaFinder || it.Note != scanner.NoteViaFinder || it.Blocked != "" || it.AppDefault {
				t.Errorf("bundle item %+v", it)
			}
		}
	}
	if !found {
		t.Error("no bundle item")
	}
}

func TestScanApplicationsJSONCarriesTheAppFields(t *testing.T) {
	appsHome(t)
	r := runCmd(t, opts{}, "scan", "applications", "--json")
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || len(out.Items) == 0 {
		t.Fatalf("%v, %d items", err, len(out.Items))
	}
	var bundle, name, left map[string]any
	for _, it := range out.Items {
		switch {
		case it["part"] == "bundle":
			bundle = it
		case it["match"] == "name":
			name = it
		case it["group"] == "leftovers" && it["part"] == "support":
			left = it
		}
	}
	if bundle == nil || bundle["app_key"] == "" || bundle["app"] != "com.acme.foo" || bundle["app_name"] != "Acme Foo" ||
		bundle["app_default"] != true || bundle["match"] != "bundle" {
		t.Errorf("bundle: %v", bundle)
	}
	if name == nil || name["app_default"] != nil {
		t.Errorf("name part: %v", name)
	}
	if left == nil || left["app_key"] != nil || left["app_default"] != nil || left["app"] != "com.gone.old.app" {
		t.Errorf("leftover: %v", left)
	}
}

// A scan of another module prints no app field.
func TestOtherModulesJSONHasNoAppFields(t *testing.T) {
	buildHome(t)
	r := runCmd(t, opts{}, "scan", "--json")
	for _, k := range []string{"app_key", "app_keys", "\"app\"", "app_name", "app_default", "\"holds\"", "\"part\"", "\"match\""} {
		if strings.Contains(r.stdout, k) {
			t.Errorf("a cleanup scan carries %s", k)
		}
	}
}

// --app takes the bundle and the default parts, --reset the parts only.
func TestCleanAppAndResetSelect(t *testing.T) {
	e := appsHome(t)
	before := snapshot(t, e.home)
	r := runCmd(t, opts{}, "clean", "applications", "--app", "acme foo", "--keep-settings")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "clean-app-dry.txt", e.norm(r.stdout))
	if strings.Count(r.stdout, "would trash") != 3 || !strings.Contains(r.stdout, "Acme Foo.app") {
		t.Errorf("--app should trash the bundle and two parts:\n%s", r.stdout)
	}
	r = runCmd(t, opts{}, "clean", "applications", "--reset", "com.acme.foo")
	if r.code != 0 || strings.Count(r.stdout, "would trash") != 2 || strings.Contains(r.stdout, "Acme Foo.app") || strings.Contains(r.stdout, "\nApps\n") {
		t.Errorf("--reset: exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !same(before, snapshot(t, e.home)) {
		t.Error("a dry run changed the home")
	}
}

// Nothing of the module is taken by the whole-module selectors, and the
// message says what to use.
func TestCleanRefusesWholeModuleSelectors(t *testing.T) {
	e := appsHome(t)
	before := snapshot(t, e.home)
	for _, args := range [][]string{
		{"clean", "applications", "--all"},
		{"clean", "applications", "--group", "installed-apps"},
		{"clean", "applications", "--rule", "apps.bundle"},
		{"clean", "applications", "--rule", "apps.part"},
		{"clean", "applications", "--all", "--apply"},
	} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.err, "--app") ||
			!strings.Contains(r.err, "selects nothing of the applications module") || !strings.Contains(r.err, "nothing was run") {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, r.code, r.stdout, r.err)
		}
	}
	if !same(before, snapshot(t, e.home)) {
		t.Error("a refused selector changed the home")
	}
	// A group that does not exist is still a typing mistake, not a refusal.
	r := runCmd(t, opts{}, "clean", "applications", "--group", "nosuch")
	if r.code != exitUsage || strings.Contains(r.err, "selects nothing of the applications module") || !strings.Contains(r.err, "names no group") {
		t.Errorf("unknown group: %d %q", r.code, r.err)
	}
}

// --group leftovers selects the review leftovers, --item still names one.
func TestCleanLeftoversAndItem(t *testing.T) {
	e := appsHome(t)
	r := runCmd(t, opts{}, "clean", "applications", "--group", "leftovers")
	if r.code != 0 || strings.Count(r.stdout, "would trash") != 2 || strings.Contains(r.stdout, "com.acme.foo") {
		t.Errorf("leftovers: exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	one := filepath.Join(e.home, "Library/Application Support/com.gone.old.app")
	r = runCmd(t, opts{}, "clean", "applications", "--item", one)
	if r.code != 0 || strings.Count(r.stdout, "would trash") != 1 {
		t.Errorf("--item: exit %d\n%s%s", r.code, r.stdout, r.err)
	}
}

// A name that fits two bundles selects nothing and lists them with
// their paths; the path of one names it.
func TestCleanAppAmbiguousListsCandidates(t *testing.T) {
	e := appsHome(t)
	other := filepath.Join(e.root, "Suite", "Acme Foo.app")
	putText(t, filepath.Join(other, "Contents", "Info.plist"), plistFor("com.acme.foo", "Acme Foo"))
	before := snapshot(t, e.home)
	for _, arg := range []string{"Acme Foo", "com.acme.foo"} {
		r := runCmd(t, opts{}, "clean", "applications", "--app", arg)
		if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.err, "fits 2 apps") ||
			!strings.Contains(r.err, filepath.Join(e.root, "Acme Foo.app")) || !strings.Contains(r.err, other) {
			t.Errorf("--app %q: exit %d stdout %q stderr %q", arg, r.code, r.stdout, r.err)
		}
	}
	r := runCmd(t, opts{}, "clean", "applications", "--reset", other)
	if r.code != 0 {
		t.Errorf("by path: exit %d %s", r.code, r.err)
	}
	r = runCmd(t, opts{}, "clean", "applications", "--app", "Acme")
	if r.code != exitUsage || !strings.Contains(r.err, "names no installed app") {
		t.Errorf("a part of a name: exit %d %q", r.code, r.err)
	}
	if !same(before, snapshot(t, e.home)) {
		t.Error("a refused selector changed the home")
	}
}

// The clean result names, for an app whose bundle is accepted, the parts
// that stay behind: those requested and refused, and the count and size of the rest.
func TestCleanNamesWhatStaysBehind(t *testing.T) {
	e := appsHome(t)
	locked := filepath.Join(e.home, "Library/Caches/com.acme.foo/locked")
	putText(t, filepath.Join(locked, "y"), "y")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	caches := filepath.Join(e.home, "Library/Caches/com.acme.foo")

	r := runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo", "--item", caches, "--keep-settings")
	out := e.norm(r.stdout)
	golden(t, "clean-app-stays.txt", out)
	if !strings.Contains(out, "these parts stay behind") || !strings.Contains(out, "$HOME/Library/Caches/com.acme.foo  (partial)") ||
		!strings.Contains(out, "1 other part not selected") {
		t.Errorf("the parts that stay are not named:\n%s", out)
	}
	var j struct {
		Apps []struct {
			Name        string `json:"name"`
			NotSelected int    `json:"not_selected"`
			Refused     []struct{ Path, Reason string }
		} `json:"apps"`
	}
	r = runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo", "--item", caches, "--json")
	if err := json.Unmarshal([]byte(r.stdout), &j); err != nil || len(j.Apps) != 1 || j.Apps[0].NotSelected != 1 ||
		len(j.Apps[0].Refused) != 1 || j.Apps[0].Refused[0].Reason != "partial" {
		t.Errorf("json: %v %+v", err, j)
	}
}

// A run that leaves nothing behind says so.
func TestCleanSaysWhenNothingStaysBehind(t *testing.T) {
	e := appsHome(t)
	r := runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo", "--item", filepath.Join(e.home, "Library/Application Support/Acme Foo"))
	if !strings.Contains(r.stdout, "nothing else Preen found for it stays behind") {
		t.Errorf("no statement that nothing stays:\n%s", r.stdout)
	}
}

// Point 5 and F2: --reset refuses the parts of an app that runs. --app of one
// plans its quit in a dry run, and with --apply needs --quit.
func TestCleanRunningAppStopsTheBundle(t *testing.T) {
	e := appsHome(t)
	run := opts{running: map[string]string{"com.acme.foo": "Acme Foo"}}
	r := runCmd(t, run, "clean", "applications", "--app", "Acme Foo", "--apply")
	if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.err, "Acme Foo is running; add --quit to quit it first") || !strings.Contains(r.err, "use --reset") {
		t.Errorf("--app --apply of a running app: exit %d %q %q", r.code, r.stdout, r.err)
	}
	if !exists(filepath.Join(e.root, "Acme Foo.app")) {
		t.Error("the app was removed")
	}
	r = runCmd(t, run, "clean", "applications", "--reset", "Acme Foo")
	out := e.norm(r.stdout)
	if strings.Count(out, "owner-running") < 2 || strings.Contains(out, "would trash") {
		t.Errorf("a running app's data was planned:\n%s", out)
	}
}

// Every reason of the module has a plain sentence for the rule
// it can happen to, with no dash that marks a machine; the words about an app
// bundle are not printed for a part or a leftover.
func TestAppReasonTexts(t *testing.T) {
	for _, r := range []string{"needs-admin", "needs-helper", "system-extension", "no-id", "apple", "protected", "other-device",
		"bundle-unknown", "changed", "shared", "app-incomplete", "app-stays", "app-installed", "app-unknown"} {
		s := appReasonText(plan.RuleBundle, r)
		if s == "" || !strings.HasSuffix(s, ".") || strings.ContainsAny(s, "\u2013\u2014") || strings.Contains(s, "  ") {
			t.Errorf("%s: %q", r, s)
		}
	}
	for _, r := range []string{"other-device", "changed", "protected", "shared", "app-installed", "app-unknown", "app-incomplete", "app-stays"} {
		for _, rule := range []string{"apps.part", "apps.leftover"} {
			s := appReasonText(rule, r)
			if s == "" || !strings.HasSuffix(s, ".") || strings.ContainsAny(s, "\u2013\u2014") {
				t.Errorf("%s %s: %q", rule, r, s)
			}
		}
	}
	for _, r := range []string{"other-device", "changed", "protected"} {
		part := appReasonText("apps.part", r)
		if part == appReasonText(plan.RuleBundle, r) || strings.Contains(part, "Finder") || strings.Contains(part, "app ") {
			t.Errorf("%s: the part says %q", r, part)
		}
	}
	for _, r := range []string{"needs-admin", "needs-helper", "system-extension", "no-id", "apple", "bundle-unknown"} {
		if appReasonText("apps.part", r) != "" {
			t.Errorf("a part got the bundle words for %s", r)
		}
	}
	if appReasonText(plan.RuleBundle, "partial") != "" || appReasonText("apps.part", "link") != "" {
		t.Error("a reason of another module got a sentence")
	}
}

// The exact sentences of the three notes that tell why a leftover or a part is
// not offered. The window says the same (AppText.note).
func TestAppNoteSentencesOfTheScanNotes(t *testing.T) {
	for _, c := range []struct{ rule, path, reason, detail, want string }{
		{"apps.leftover", "", "index-incomplete", "no app index is available",
			"no leftovers are offered, because the list of installed apps could not be trusted: no app index is available"},
		{"apps.part", "/h/Library/Caches/x", "offered-elsewhere", "/h/Library/Caches/x belongs to X and is offered by module cleanup",
			"/h/Library/Caches/x belongs to X and is offered by module cleanup, so it is not offered a second time here"},
		{"apps.leftover", "/h/Library/Caches", "too-recent", "2 held back: something inside changed in the last 30 days, or could not be read in full",
			"/h/Library/Caches: 2 held back: something inside changed in the last 30 days, or could not be read in full. Preen offers them once nothing in them has changed for that long"},
	} {
		got, ok := appNoteText(scannerNote(c.rule, c.path, c.reason, c.detail))
		if !ok || got != c.want {
			t.Errorf("%s: %q %v", c.reason, got, ok)
		}
	}
}

// The notes of the module are words; a note of another module that has
// the same reason name keeps its short form.
func TestAppNoteTexts(t *testing.T) {
	cases := map[string]string{
		"bundle-refused":    "3 bundles not offered: bundle-shape (3); A.app, B.app, C.app",
		"no-id-app":         "2 held back: the id looks like the data of an installed app that has no bundle id (X)",
		"no-evidence":       "1 held back: no container, scripts or saved-state entry shows that the id belonged to an app",
		"unreadable":        "the container's metadata file could not be read: permission denied",
		"no-id":             "installed apps without a bundle id: 2; their data cannot be told from a leftover by id",
		"index-incomplete":  "the app index could not be built: boom",
		"offered-elsewhere": "/h/Library/Caches/x belongs to X and is offered by module cleanup",
		"too-recent":        "2 held back: something inside changed in the last 30 days, or could not be read in full",
	}
	for reason, detail := range cases {
		n := scannerNote("apps.leftover", "/h/Library/Application Support", reason, detail)
		text, ok := appNoteText(n)
		if !ok || !strings.Contains(text, detail) || strings.ContainsAny(text, "–—") {
			t.Errorf("%s: %q %v", reason, text, ok)
		}
		if _, ok := appNoteText(scannerNote("cleanup.user-logs", "/h", reason, detail)); ok {
			t.Errorf("%s: a note of another module got app words", reason)
		}
	}
}

// The stage lines go to stderr only when it is a terminal.
func TestScanStagesGoToAStderrTerminalOnly(t *testing.T) {
	appsHome(t)
	r := runCmd(t, opts{stderrTerminal: true}, "scan", "applications")
	i, j, k := strings.Index(r.err, "Reading the installed apps"), strings.Index(r.err, "Matching their files"), strings.Index(r.err, "Measuring what was found")
	if i < 0 || j < i || k < j {
		t.Errorf("stages on a terminal: %q", r.err)
	}
	if strings.Contains(r.stdout, "Reading the installed apps") {
		t.Error("a stage line went to stdout")
	}
	r = runCmd(t, opts{}, "scan", "applications")
	if r.err != "" {
		t.Errorf("stages on a pipe: %q", r.err)
	}
	r = runCmd(t, opts{stderrTerminal: true}, "scan", "cleanup")
	if r.err != "" {
		t.Errorf("a cleanup scan printed stages: %q", r.err)
	}
}

// The quit and free lines of the memory actions read as lines.
func TestLogPrintsQuitAndFreeLines(t *testing.T) {
	home := fakeHome(t)
	st, err := records.Open(filepath.Join(home, "Library/Application Support/preen"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 14, 9, 30, 0, 0, time.Local)
	for _, q := range []records.QuitRecord{
		{Time: at, Name: "Acme Foo", BundleID: "com.acme.foo", PID: 42, State: records.QuitAsked},
		{Time: at, Name: "Acme Foo", BundleID: "com.acme.foo", PID: 42, State: records.QuitDone},
		{Time: at, Name: "Acme Bar", BundleID: "com.acme.bar", Force: true, State: records.QuitStillRunning},
		{Time: at, Name: "Acme Baz", State: records.QuitRefused, Reason: "protected", Detail: "a system app"},
	} {
		if err := st.AppendQuit(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []records.FreeRecord{
		{Time: at, State: records.FreeAsked, Exit: -1, FreeBefore: u64(344_064_000), CachedBefore: u64(4_096_000_000)},
		{Time: at, State: records.FreeDone, Exit: 0, FreeBefore: u64(344_064_000), CachedBefore: u64(4_096_000_000),
			FreeAfter: u64(376_832_000), CachedAfter: u64(3_000_000_000)},
		{Time: at, State: records.FreeFailed, Reason: "exit-status", Detail: "the command ended with status 1", Exit: 1},
	} {
		if err := st.AppendFree(f); err != nil {
			t.Fatal(err)
		}
	}
	r := runCmd(t, opts{}, "log")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "log-memory.txt", normalise(r.stdout, home))
	for _, l := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
		if strings.Contains(l, "  -  ") || strings.Contains(l, "     0 B  ") {
			t.Errorf("a memory line printed as an item line: %q", l)
		}
	}
	if !strings.Contains(r.stdout, "force quit") {
		t.Errorf("force is not said:\n%s", r.stdout)
	}
}

func scannerNote(rule, path, reason, detail string) scanner.RuleNote {
	return scanner.RuleNote{RuleID: rule, Path: path, Reason: reason, Detail: detail}
}

// The hint to use --reset is printed only for an app that has a part --reset
// would take. An app with no such part gets only the reason.
func TestCleanAppHintsAtResetOnlyWhenThereIsDataToReset(t *testing.T) {
	e := appsHome(t)
	putText(t, filepath.Join(e.root, "Bare.app", "Contents", "Info.plist"), plistFor("com.acme.bare", "Bare"))
	putText(t, filepath.Join(e.root, "Bare.app", "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
	r := runCmd(t, opts{}, "clean", "applications", "--app", "Bare")
	if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.err, "Bare cannot be uninstalled") ||
		!strings.Contains(r.err, "needs-admin") || strings.Contains(r.err, "--reset") {
		t.Errorf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
	}
	putText(t, filepath.Join(e.root, "Acme Foo.app", "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
	r = runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo")
	if !strings.Contains(r.err, "use --reset to remove only its data") {
		t.Errorf("an app with data lost its hint: %q", r.err)
	}
	if got := stayInstalledText(jsonStayInstalled{Name: "Bare", Reason: "app-incomplete"}, false); strings.Contains(got, "only its data") {
		t.Errorf("stay text for an app with no data: %q", got)
	}
	if got := stayInstalledText(jsonStayInstalled{Name: "Foo", Reason: "app-incomplete", data: true}, true); !strings.Contains(got, "only its data would go to the Trash") {
		t.Errorf("stay text for an app with data: %q", got)
	}
}

// A scan of every module in one session keeps a path that Cleanup offers out of
// the app's parts: it is listed once, as Cleanup's item, and a note says so.
func TestScanOfAllModulesOffersACachePathOnce(t *testing.T) {
	e := appsHome(t)
	r := runCmd(t, opts{}, "scan", "all", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	var out jsonScan
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range out.Modules {
		found = found || m == "applications"
	}
	if !found {
		t.Errorf("the applications module is not in the scan of all modules: %v", out.Modules)
	}
	cache := filepath.Join(e.home, "Library/Caches/com.acme.foo")
	seen := map[string][]string{}
	for _, it := range out.Items {
		seen[it.Path] = append(seen[it.Path], it.Module)
	}
	for path, mods := range seen {
		if len(mods) > 1 {
			t.Errorf("%s is offered %d times, by %v", path, len(mods), mods)
		}
	}
	if m := seen[cache]; len(m) != 1 || m[0] != "cleanup" {
		t.Errorf("the cache folder is offered by %v, want cleanup only", m)
	}
	note := false
	for _, n := range out.Notes {
		note = note || n.Reason == "offered-elsewhere"
	}
	if !note {
		t.Errorf("no offered-elsewhere note: %+v", out.Notes)
	}
}

// F2a: --app means uninstall; a bundle the scan shows blocked selects nothing of
// the app, and --reset still takes its data.
func TestCleanAppRefusesABlockedBundle(t *testing.T) {
	e := appsHome(t)
	putText(t, filepath.Join(e.root, "Acme Foo.app", "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
	before := snapshot(t, e.home)
	r := runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo")
	if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.err, "Acme Foo cannot be uninstalled") ||
		!strings.Contains(r.err, "needs-admin") || !strings.Contains(r.err, "use --reset to remove only its data") ||
		!strings.Contains(r.err, "nothing was run") {
		t.Errorf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "clean", "applications", "--reset", "Acme Foo")
	if r.code != 0 || strings.Count(r.stdout, "would trash") != 2 {
		t.Errorf("--reset: exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !same(before, snapshot(t, e.home)) {
		t.Error("a refusal changed the home")
	}
}

// A bundle that is fine at scan time and refused at plan time must not turn
// the run into a reset. A dry run says so; a real run stops before it runs. The
// folder becomes unwritable between the scan and the plan: the bundle now needs
// the Finder, which needs its own yes, and a dry run and a run with no terminal
// have none. Its parts are refused with it.
func TestCleanAppStaysInstalledWhenThePlanRefusesTheBundle(t *testing.T) {
	e := appsHome(t)
	calls := 0
	t.Cleanup(apps.SetWritableForTest(func(dir string) bool {
		if dir == e.root {
			calls++
			return calls == 1
		}
		return true
	}))
	r := runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo")
	if r.code != 0 || !strings.Contains(r.stdout, "Acme Foo would stay installed (needs-confirmation") ||
		!strings.Contains(r.stdout, "nothing of it would be removed") || strings.Contains(r.stdout, "only its data would go") {
		t.Fatalf("dry run: exit %d (writable asked %d times)\n%s%s", r.code, calls, r.stdout, r.err)
	}
	calls = 0
	before := snapshot(t, e.home)
	r = runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo", "--apply")
	if r.code != exitUsage || !strings.Contains(r.err, "Acme Foo stays installed (needs-confirmation") || !strings.Contains(r.err, "nothing was run") {
		t.Errorf("apply: exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
	}
	if !same(before, snapshot(t, e.home)) {
		t.Error("a stopped run changed the home")
	}
}

// Ambiguity counts the whole index: a second app that is not offered still
// makes the name ambiguous, and an app that is not offered is not selected.
func TestCleanAppAmbiguityCountsAppsThatAreNotOffered(t *testing.T) {
	e := appsHome(t)
	bad := filepath.Join(e.root, "Bad\x01Name.app")
	putText(t, filepath.Join(bad, "Contents", "Info.plist"), plistFor("com.acme.other", "Acme Foo"))
	r := runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo")
	if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.err, "fits 2 apps") || !strings.Contains(r.err, "(not offered:") ||
		!strings.Contains(r.err, "Bad?Name.app") {
		t.Errorf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "clean", "applications", "--app", "com.acme.other")
	if r.code != exitUsage || !strings.Contains(r.err, "does not offer") || !strings.Contains(r.err, "nothing is selected") {
		t.Errorf("one fit that is not offered: exit %d %q", r.code, r.err)
	}
}

// An app whose items are all never-auto says so.
func TestCleanAppOfAProtectedKindSaysWhy(t *testing.T) {
	e := appsHome(t)
	putText(t, filepath.Join(e.root, "Vault.app", "Contents", "Info.plist"), plistFor("com.1password.1password", "Vault"))
	putText(t, filepath.Join(e.home, "Library/Application Support/com.1password.1password/x"), "d")
	for _, flag := range []string{"--app", "--reset"} {
		r := runCmd(t, opts{}, "clean", "applications", flag, "Vault")
		if r.code != 0 || !strings.Contains(r.stdout, "Nothing selected.") || !strings.Contains(r.stdout, "Vault is a protected kind of app") ||
			!strings.Contains(r.stdout, "--item") {
			t.Errorf("%s: exit %d\n%s%s", flag, r.code, r.stdout, r.err)
		}
	}
}

// The same app named by --app and --reset is a usage error.
func TestCleanAppAndResetOfTheSameAppIsAnError(t *testing.T) {
	e := appsHome(t)
	before := snapshot(t, e.home)
	r := runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo", "--reset", "com.acme.foo")
	if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.err, "both --app and --reset") {
		t.Errorf("exit %d %q %q", r.code, r.stdout, r.err)
	}
	if !same(before, snapshot(t, e.home)) {
		t.Error("changed the home")
	}
}

// The help text of --reset says what it takes.
func TestResetHelpSaysDefaultParts(t *testing.T) {
	r := runCmd(t, opts{}, "clean", "--help")
	if !strings.Contains(r.stdout, "its default data parts") || strings.Contains(r.stdout, "the app's data only") {
		t.Errorf("help:\n%s", r.stdout)
	}
}

// After a real run the Apps lines come from the results. A bundle that was
// skipped is "not uninstalled" with its reason, and the parts that went to the
// Trash are named as being there.
func TestAppsLinesAreBuiltFromTheResults(t *testing.T) {
	lbs := []leftBehind{{Name: "Acme Foo", ID: "com.acme.foo", BundleID: "b", Outcome: "would-move",
		Parts: []leftPart{{"p1", "/h/p1", "support", ""}, {"p2", "/h/p2", "caches", ""}}}}
	results := []jsonResult{
		{Item: "p1", State: "trashed"},
		{Item: "p2", State: "failed", Reason: "trash-failed"},
		{Item: "b", State: "skipped", Reason: "app-incomplete"},
	}
	settle(lbs, results, false)
	lb := lbs[0]
	if lb.Outcome != "not-uninstalled" || lb.Reason != "app-incomplete" || lb.InTrash != 1 ||
		len(lb.Refused) != 1 || lb.Refused[0].Reason != "trash-failed" {
		t.Fatalf("%+v", lb)
	}
	var buf strings.Builder
	a := &app{stdout: &buf}
	a.printStaysBehind([]jsonAppLeft{{App: lb.ID, Name: lb.Name, Outcome: lb.Outcome, Reason: lb.Reason, InTrash: lb.InTrash,
		Refused: []jsonLeftPart{{lb.Refused[0].Item, lb.Refused[0].Path, lb.Refused[0].Part, lb.Refused[0].Reason}}}}, nil, true)
	out := buf.String()
	if !strings.Contains(out, "Acme Foo was not uninstalled (app-incomplete); its files are in the Trash") ||
		!strings.Contains(out, "these parts stay behind") || strings.Contains(out, "moved to the Trash") {
		t.Errorf("text:\n%s", out)
	}

	ok := []leftBehind{{Name: "A", BundleID: "b", Parts: []leftPart{{"p1", "/h/p1", "support", ""}}}}
	settle(ok, []jsonResult{{Item: "p1", State: "trashed"}, {Item: "b", State: "trashed"}}, false)
	if ok[0].Outcome != "moved" || ok[0].InTrash != 1 || len(ok[0].Refused) != 0 {
		t.Errorf("%+v", ok[0])
	}
	buf.Reset()
	a.printStaysBehind([]jsonAppLeft{{Name: "A", Outcome: "moved", InTrash: 1, Refused: []jsonLeftPart{}}}, nil, true)
	if !strings.Contains(buf.String(), "A moved to the Trash; nothing else Preen found for it stays behind") {
		t.Errorf("text:\n%s", buf.String())
	}

	// A bundle with no result at all (the run stopped) is not uninstalled.
	gone := []leftBehind{{Name: "A", BundleID: "b"}}
	settle(gone, nil, false)
	if gone[0].Outcome != "not-uninstalled" || gone[0].Reason != "not-run" {
		t.Errorf("%+v", gone[0])
	}
}

// A permanent delete of a changed item goes to the Trash. The app and the part
// moved, so neither is said to stay behind.
func TestAChangedItemThatWentToTheTrashCountsAsMoved(t *testing.T) {
	lbs := []leftBehind{{Name: "A", BundleID: "b", Parts: []leftPart{{"p1", "/h/p1", "support", ""}}}}
	settle(lbs, []jsonResult{{Item: "p1", State: "trashed", Reason: executor.ReasonChangedToTrash},
		{Item: "b", State: "trashed", Reason: executor.ReasonChangedToTrash}}, false)
	if lbs[0].Outcome != "moved" || lbs[0].InTrash != 1 || len(lbs[0].Refused) != 0 {
		t.Errorf("%+v", lbs[0])
	}
}

// A dry run builds the Apps lines from its results too: a bundle it reports
// skipped "would not be uninstalled", with the reason, and the parts that would
// go to the Trash are said as such.
func TestDryRunAppsLinesAreBuiltFromTheResults(t *testing.T) {
	lbs := []leftBehind{{Name: "Acme Foo", ID: "com.acme.foo", BundleID: "b", Outcome: "would-move",
		Parts: []leftPart{{"p1", "/h/p1", "support", ""}, {"p2", "/h/p2", "caches", ""}}}}
	settle(lbs, []jsonResult{
		{Item: "p1", State: "trashed", DryRun: true},
		{Item: "p2", State: "skipped", Reason: "owner-running", DryRun: true},
		{Item: "b", State: "skipped", Reason: "app-incomplete", DryRun: true},
	}, true)
	lb := lbs[0]
	if lb.Outcome != "would-not-uninstall" || lb.Reason != "app-incomplete" || lb.InTrash != 1 ||
		len(lb.Refused) != 1 || lb.Refused[0].Reason != "owner-running" {
		t.Fatalf("%+v", lb)
	}
	var buf strings.Builder
	a := &app{stdout: &buf}
	a.printStaysBehind([]jsonAppLeft{{App: lb.ID, Name: lb.Name, Outcome: lb.Outcome, Reason: lb.Reason, InTrash: lb.InTrash,
		Refused: []jsonLeftPart{{lb.Refused[0].Item, lb.Refused[0].Path, lb.Refused[0].Part, lb.Refused[0].Reason}}}}, nil, false)
	out := buf.String()
	if !strings.Contains(out, "Acme Foo would not be uninstalled (app-incomplete); its files would go to the Trash") ||
		!strings.Contains(out, "these parts stay behind") || strings.Contains(out, "would move to the Trash") {
		t.Errorf("text:\n%s", out)
	}

	ok := []leftBehind{{Name: "A", BundleID: "b", Parts: []leftPart{{"p1", "/h/p1", "support", ""}}}}
	settle(ok, []jsonResult{{Item: "p1", State: "trashed", DryRun: true}, {Item: "b", State: "trashed", DryRun: true}}, true)
	if ok[0].Outcome != "would-move" || ok[0].InTrash != 1 || len(ok[0].Refused) != 0 {
		t.Errorf("%+v", ok[0])
	}
	none := []leftBehind{{Name: "A", BundleID: "b"}}
	settle(none, nil, true)
	if none[0].Outcome != "would-not-uninstall" || none[0].Reason != "not-run" {
		t.Errorf("%+v", none[0])
	}
}

// Names read from disk are shown without control, bidi or zero-width characters.
func TestVisibleReplacesInvisibleCharacters(t *testing.T) {
	in := "a\x01b\u0085c\u202ed\u2066e\u200bf\ufeffg\u2029h"
	got := visible(in)
	for _, r := range got {
		if r != '?' && r > 0x7f {
			t.Errorf("%q kept %U", got, r)
		}
	}
	if got != "a?b?c?d?e?f?g?h" {
		t.Errorf("visible = %q", got)
	}
	if visible("Café 日本") != "Café 日本" {
		t.Error("ordinary text was changed")
	}
	n, _ := appNoteText(scannerNote("apps.leftover", "/h/x\u202e", "no-id-app", "2 held back (A\u202eB)"))
	if strings.ContainsRune(n, '\u202e') {
		t.Errorf("note: %q", n)
	}
}

func u64(v uint64) *uint64 { return &v }

// An app that only the Finder can move is asked about on its own, as a
// never-auto item is: no terminal and no yes, and the run stops before it runs;
// a yes at a terminal moves it through the stand-in recycler. The real system
// is never asked.
func TestCleanAppThroughTheFinderNeedsItsOwnYes(t *testing.T) {
	t.Run("no terminal", func(t *testing.T) {
		e := appsHome(t)
		t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		defer trash.SetRecycleForTest(trash.RecycleSucceed, "")()
		before := snapshot(t, e.home)
		r := runCmd(t, opts{stdin: "y\n"}, "clean", "applications", "--app", "Acme Foo", "--apply")
		if r.code != exitUsage || !strings.Contains(r.err, "Acme Foo stays installed (needs-confirmation") ||
			!strings.Contains(r.err, "nothing was run") {
			t.Errorf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
		}
		if len(trash.RecycledForTest()) != 0 || !same(before, snapshot(t, e.home)) {
			t.Error("something was asked or moved")
		}
	})
	t.Run("a no", func(t *testing.T) {
		e := appsHome(t)
		t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		defer trash.SetRecycleForTest(trash.RecycleSucceed, "")()
		before := snapshot(t, e.home)
		r := runCmd(t, opts{terminal: true, stdin: "n\n"}, "clean", "applications", "--app", "Acme Foo", "--apply")
		if r.code != exitUsage || !strings.Contains(r.err, confirmViaFinder) || !strings.Contains(r.err, "nothing was run") {
			t.Errorf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
		}
		if len(trash.RecycledForTest()) != 0 || !same(before, snapshot(t, e.home)) {
			t.Error("something was asked or moved")
		}
	})
	t.Run("a yes", func(t *testing.T) {
		e := appsHome(t)
		t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		defer trash.SetRecycleForTest(trash.RecycleSucceed, "")()
		r := runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "applications", "--app", "Acme Foo", "--apply")
		if r.code != 0 || !strings.Contains(r.err, "Move \""+filepath.Join(e.root, "Acme Foo.app")+"\"") ||
			!strings.Contains(r.err, confirmViaFinder) || !strings.Contains(r.stdout, "Acme Foo moved to the Trash") {
			t.Fatalf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
		}
		if got := trash.RecycledForTest(); len(got) != 1 || !strings.HasSuffix(got[0], "/Acme Foo.app") {
			t.Errorf("asked %v", got)
		}
		if _, err := os.Lstat(filepath.Join(e.root, "Acme Foo.app")); err == nil {
			t.Error("the bundle is still in place")
		}
	})
	t.Run("the system refuses", func(t *testing.T) {
		e := appsHome(t)
		t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		defer trash.SetRecycleForTest(trash.RecycleFail, "The operation was cancelled.")()
		r := runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "applications", "--app", "Acme Foo", "--apply")
		if r.code != exitFailed || !strings.Contains(r.stdout, "macOS did not move it: The operation was cancelled.") ||
			!strings.Contains(r.stdout, "recycle-failed") || !strings.Contains(r.stdout, "was not uninstalled (recycle-failed)") ||
			!strings.Contains(r.stdout, "none of its files were moved") || strings.Contains(r.stdout, "its files are in the Trash") {
			t.Errorf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
		}
		if _, err := os.Lstat(filepath.Join(e.root, "Acme Foo.app")); err != nil {
			t.Error("the bundle moved")
		}
	})
}

// The words of the command line and the window are the same.
func TestViaFinderWords(t *testing.T) {
	if confirmViaFinder != "macOS should ask for an administrator password. The app should go to your Trash." {
		t.Errorf("confirmation words: %q", confirmViaFinder)
	}
	if got := recycleFailedText("no"); got != "macOS did not move it: no" {
		t.Errorf("failure words: %q", got)
	}
	if scanner.NoteViaFinder != "moving it asks for an administrator password" {
		t.Errorf("note words: %q", scanner.NoteViaFinder)
	}
	if executor.DetailRecycleDryRun != "would be moved by macOS, which asks for an administrator password" {
		t.Errorf("dry run words: %q", executor.DetailRecycleDryRun)
	}
}

// Run as root, preen says so and moves no app, owned by the person or not.
func TestCleanAppAsRootSaysAnAppIsNeverMovedByRoot(t *testing.T) {
	for _, otherOwner := range []bool{false, true} {
		e := appsHome(t)
		if otherOwner {
			t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		}
		defer engine.SetRunningAsRootForTest(true)()
		defer trash.SetRecycleForTest(trash.RecycleSucceed, "")()
		before := snapshot(t, e.home)
		r := runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "applications", "--app", "Acme Foo", "--apply")
		if r.code != exitUsage || !strings.Contains(r.err, "an app is never moved by root; run preen as yourself") ||
			!strings.Contains(r.err, "nothing was run") {
			t.Errorf("other owner %v: exit %d stdout %q stderr %q", otherOwner, r.code, r.stdout, r.err)
		}
		if _, err := os.Lstat(filepath.Join(e.root, "Acme Foo.app")); err != nil {
			t.Error("the bundle moved")
		}
		if len(trash.RecycledForTest()) != 0 || !same(before, snapshot(t, e.home)) {
			t.Error("something was asked or moved")
		}
	}
}
