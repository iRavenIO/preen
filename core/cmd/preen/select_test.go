//go:build preentest

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/access"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

// withTrash adds two entries to the fake Trash.
func withTrash(t *testing.T, home string) {
	t.Helper()
	put(t, filepath.Join(home, ".Trash/junk.txt"), 2)
	put(t, filepath.Join(home, ".Trash/folder/inner.bin"), 3)
}

// cleanJSON runs clean --json with the given flags and decodes the answer.
func cleanJSON(t *testing.T, o opts, args ...string) (jsonClean, result) {
	t.Helper()
	r := runCmd(t, o, append([]string{"clean", "--json"}, args...)...)
	var v jsonClean
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, r.stdout)
	}
	return v, r
}

// resultNames lists the base names of the results, and of the rejections.
func resultNames(v jsonClean) (results, rejected map[string]string) {
	results, rejected = map[string]string{}, map[string]string{}
	for _, r := range v.Results {
		results[filepath.Base(r.Path)] = r.State
	}
	for _, r := range v.Rejections {
		rejected[filepath.Base(r.Path)] = r.Reason
	}
	return
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestCleanSelectors(t *testing.T) {
	home := buildHome(t)
	withTrash(t, home)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	for _, tt := range []struct {
		name     string
		args     []string
		wantRun  []string // base names that get a result
		wantRej  map[string]string
		nothing  bool
		wantRule string
	}{
		{"plain", nil, []string{"plaincache", "com.example.tool", "app.log", "DiagnosticReports", "junk.txt", "folder"},
			nil, false, ""},
		{"except trash group", []string{"--except-group", "trash"},
			[]string{"plaincache", "com.example.tool", "app.log", "DiagnosticReports"}, nil, false, ""},
		{"none", []string{"--none"}, nil, nil, true, ""},
		{"group", []string{"--none", "--group", "trash"}, []string{"junk.txt", "folder"}, nil, false, ""},
		{"group adds to the safe items", []string{"--group", "trash"},
			[]string{"junk.txt", "folder", "plaincache", "com.example.tool", "app.log", "DiagnosticReports"}, nil, false, ""},
		{"two groups", []string{"--none", "--group", "trash", "--group", "installers"},
			[]string{"junk.txt", "folder", "old.dmg"}, nil, false, ""},
		{"rule", []string{"--none", "--rule", "cleanup.installers"}, []string{"old.dmg"}, nil, false, ""},
		{"item by path", []string{"--none", "--item", dmg}, []string{"old.dmg"}, nil, false, ""},
		{"all", []string{"--all"},
			[]string{"plaincache", "com.example.tool", "app.log", "DiagnosticReports", "junk.txt", "folder", "old.dmg"},
			map[string]string{"partialcache": "partial", "ABCD": "needs-confirmation"}, false, ""},
		{"except group", []string{"--except-group", "user-logs"},
			[]string{"plaincache", "com.example.tool", "junk.txt", "folder"}, nil, false, ""},
		{"except rule", []string{"--all", "--except-rule", "cleanup.trash", "--except-rule", "cleanup.installers"},
			[]string{"plaincache", "com.example.tool", "app.log", "DiagnosticReports"},
			map[string]string{"partialcache": "partial", "ABCD": "needs-confirmation"}, false, ""},
		{"except item", []string{"--except-item", filepath.Join(home, "Library/Logs/app.log")},
			[]string{"plaincache", "com.example.tool", "DiagnosticReports", "junk.txt", "folder"}, nil, false, ""},
		{"except wins over group", []string{"--none", "--group", "trash", "--except-item", filepath.Join(home, ".Trash/junk.txt")},
			[]string{"folder"}, nil, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v, _ := cleanJSON(t, opts{}, tt.args...)
			res, rej := resultNames(v)
			if !sameSet(keys(res), tt.wantRun) {
				t.Errorf("results = %v, want %v", keys(res), tt.wantRun)
			}
			if !sameSet(keys(rej), keysOf(tt.wantRej)) {
				t.Errorf("rejections = %v, want %v", rej, tt.wantRej)
			}
			for k, want := range tt.wantRej {
				if rej[k] != want {
					t.Errorf("%s rejected as %q, want %q", k, rej[k], want)
				}
			}
			if !v.DryRun {
				t.Error("not a dry run")
			}
			if tt.nothing {
				r := runCmd(t, opts{}, append([]string{"clean"}, tt.args...)...)
				if r.code != 0 || !strings.Contains(r.stdout, "Nothing selected.") {
					t.Errorf("exit %d: %s", r.code, r.stdout)
				}
			}
		})
	}
}

func keysOf(m map[string]string) []string { return keys(m) }

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, x := range a {
		seen[x]++
	}
	for _, x := range b {
		seen[x]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

func TestCleanUnknownSelectorsRunNothing(t *testing.T) {
	home := buildHome(t)
	withTrash(t, home)
	before := snapshot(t, home)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--group", "nogroup"}, `--group "nogroup" names no group`},
		{[]string{"--rule", "cleanup.nope"}, `--rule "cleanup.nope" names no rule`},
		{[]string{"--item", "nope"}, `--item "nope" names no scanned item`},
		{[]string{"--except-group", "nogroup"}, `--except-group "nogroup" names no group`},
		{[]string{"--except-rule", "cleanup.nope"}, `--except-rule "cleanup.nope" names no rule`},
		{[]string{"--except-item", "nope"}, `--except-item "nope" names no scanned item`},
		// A rule id is not a group id, and the other way round.
		{[]string{"--group", "cleanup.trash"}, `--group "cleanup.trash"`},
		{[]string{"--rule", "trash"}, `--rule "trash"`},
	} {
		r := runCmd(t, opts{}, append([]string{"clean", "--apply"}, tt.args...)...)
		if r.code != 2 {
			t.Errorf("%v: exit %d, want 2", tt.args, r.code)
		}
		if !strings.Contains(r.err, tt.want) || !strings.Contains(r.err, "nothing was run") {
			t.Errorf("%v: stderr %q", tt.args, r.err)
		}
		if r.stdout != "" {
			t.Errorf("%v: stdout %q", tt.args, r.stdout)
		}
	}
	// Several wrong names are all printed.
	r := runCmd(t, opts{}, "clean", "--group", "x", "--rule", "y", "--item", "z")
	for _, w := range []string{`"x"`, `"y"`, `"z"`} {
		if !strings.Contains(r.err, w) {
			t.Errorf("stderr misses %s: %q", w, r.err)
		}
	}
	if after := snapshot(t, home); !same(before, after) {
		t.Error("a wrong selector changed the tree")
	}
}

func TestCleanAllWithNoneIsAUsageError(t *testing.T) {
	home := buildHome(t)
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean", "--apply", "--all", "--none")
	if r.code != 2 || !strings.Contains(r.err, "--all and --none") || r.stdout != "" {
		t.Errorf("exit %d, stderr %q, stdout %q", r.code, r.err, r.stdout)
	}
	if after := snapshot(t, home); !same(before, after) {
		t.Error("the tree changed")
	}
}

func TestCleanApplyTrashGroupEmptiesOnlyTheTrash(t *testing.T) {
	home := buildHome(t)
	withTrash(t, home)
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean", "--apply", "--none", "--group", "trash")
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	after := snapshot(t, home)
	var want []string
	for _, l := range before {
		p := strings.Fields(l)[0]
		if p == filepath.Join(home, ".Trash") || strings.HasPrefix(p, filepath.Join(home, ".Trash")+"/") {
			if p == filepath.Join(home, ".Trash") {
				want = append(want, l) // the folder itself stays
			}
			continue
		}
		want = append(want, l)
	}
	if !same(want, after) {
		t.Errorf("the tree is not as expected\nwant %q\ngot  %q", want, after)
	}
	if !strings.Contains(r.stdout, "Deleted: 2 items") {
		t.Errorf("summary:\n%s", r.stdout)
	}
}

func TestCleanApplyGroupAddsToTheSafeItemsAndNothingElse(t *testing.T) {
	home := buildHome(t)
	withTrash(t, home)
	r := runCmd(t, opts{}, "clean", "--apply", "--group", "trash")
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	for _, gone := range []string{".Trash/junk.txt", ".Trash/folder", "Library/Caches/plaincache", "Library/Logs/app.log"} {
		if exists(filepath.Join(home, gone)) {
			t.Errorf("%s should be gone", gone)
		}
	}
	for _, kept := range []string{"Downloads/old.dmg", backupItem, "Library/Caches/partialcache", "elsewhere/r.crash"} {
		if !exists(filepath.Join(home, kept)) {
			t.Errorf("%s should stay", kept)
		}
	}
}

func TestCleanAllApplyKeepsNeverAutoAndPartial(t *testing.T) {
	home := buildHome(t)
	r := runCmd(t, opts{}, "clean", "--apply", "--all")
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	for _, kept := range []string{backupItem, "Library/Caches/partialcache"} {
		if !exists(filepath.Join(home, kept)) {
			t.Errorf("%s should stay", kept)
		}
	}
	// The review item is selected by --all and goes to the Trash.
	if exists(filepath.Join(home, "Downloads/old.dmg")) || !exists(filepath.Join(home, ".Trash/old.dmg")) {
		t.Error("old.dmg should be in the Trash")
	}
	for _, w := range []string{"needs-confirmation", "partial"} {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("no %s rejection:\n%s", w, r.stdout)
		}
	}
}

func TestCleanBlockedItemIsListedAndRefused(t *testing.T) {
	home := buildHome(t)
	o := opts{running: map[string]string{"com.example.tool": "Example Tool"}}
	tool := filepath.Join(home, "Library/Caches/com.example.tool")

	scan := runCmd(t, o, "scan")
	var line string
	for _, l := range strings.Split(scan.stdout, "\n") {
		if strings.Contains(l, tool) {
			line = l
		}
	}
	if !strings.HasPrefix(strings.TrimSpace(line), "[-]") || !strings.HasSuffix(line, "  quit Example Tool to clean") {
		t.Errorf("scan line = %q", line)
	}
	if !strings.Contains(scan.stdout, "User caches [user-caches]: 3 items, 28.7 kB (selected: 1 item, 20.5 kB)") {
		t.Errorf("selected count:\n%s", scan.stdout)
	}

	// It is not preselected, so a plain run leaves it out without a word.
	r := runCmd(t, o, "clean", "--apply")
	if r.code != 0 || !exists(tool) || strings.Contains(r.stdout, "owner-running") {
		t.Errorf("plain run: exit %d\n%s", r.code, r.stdout)
	}
	// Selecting it by any selector does not get it through: the plan refuses it.
	for _, args := range [][]string{{"--item", tool}, {"--rule", "cleanup.user-caches"}, {"--group", "user-caches"}, {"--all"}} {
		r = runCmd(t, o, append([]string{"clean", "--apply"}, args...)...)
		if !exists(tool) || !strings.Contains(r.stdout, "owner-running") || !strings.Contains(r.stdout, "(quit Example Tool to clean)") ||
			strings.Contains(r.stdout, "is running") {
			t.Errorf("%v:\n%s", args, r.stdout)
		}
	}

	j := runCmd(t, o, "scan", "--json")
	var v struct {
		Items []jsonItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(j.stdout), &v); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, it := range v.Items {
		if it.Path == tool {
			n++
			if it.Blocked != "owner-running" || it.BlockedBy != "Example Tool" || it.Preselected {
				t.Errorf("json item = %+v", it)
			}
		} else if it.Blocked != "" || it.BlockedBy != "" {
			t.Errorf("%s blocked: %+v", it.Path, it)
		}
	}
	if n != 1 {
		t.Errorf("item found %d times", n)
	}
}

func TestCleanApplyReportsFreeSpace(t *testing.T) {
	buildHome(t)
	r := runCmd(t, opts{}, "clean", "--apply")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	if !strings.Contains(r.stdout, "Free space: 100.0 GB before, 100.0 GB after\n") {
		t.Errorf("no free space line:\n%s", r.stdout)
	}
	v, _ := cleanJSON(t, opts{}, "--apply")
	if v.FreeBefore == nil || v.FreeAfter == nil || *v.FreeBefore != 100_000_000_000 || *v.FreeAfter != 100_000_000_000 {
		t.Errorf("json free space = %v %v", v.FreeBefore, v.FreeAfter)
	}
	d := runCmd(t, opts{}, "clean")
	if strings.Contains(d.stdout, "Free space") {
		t.Errorf("a dry run printed free space:\n%s", d.stdout)
	}
	dj := runCmd(t, opts{}, "clean", "--json")
	if strings.Contains(dj.stdout, "free_space") {
		t.Errorf("a dry run printed free space:\n%s", dj.stdout)
	}
}

func TestScanPrintsEveryGroupWithIDs(t *testing.T) {
	home := buildHome(t)
	withTrash(t, home)
	r := runCmd(t, opts{}, "scan")
	for _, w := range []string{
		"User caches [user-caches]: 3 items, 28.7 kB (selected: 2 items, 24.6 kB)\n  rules: cleanup.user-caches, cleanup.user-caches.android-studio, cleanup.user-caches.claude-app, cleanup.user-caches.jetbrains, cleanup.user-caches.poetry\n",
		"Trash [trash]: 2 items, 20.5 kB (selected: 2 items, 20.5 kB)\n  rules: cleanup.trash\n",
		"Mail downloads [mail-downloads]: nothing found\n  rules: cleanup.mail-downloads\n",
		"Browser caches [browser-caches]: nothing found\n",
	} {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("missing %q in:\n%s", w, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "Preen could not read") {
		t.Error("the access help was printed with nothing unreadable")
	}
	j := runCmd(t, opts{}, "scan", "--json")
	var v struct {
		Groups []jsonGroup `json:"groups"`
	}
	if err := json.Unmarshal([]byte(j.stdout), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Groups) != 12 {
		t.Fatalf("groups = %+v", v.Groups)
	}
	for _, g := range v.Groups {
		if g.ID == "trash" && (g.Title != "Trash" || g.Items != 2 || g.State != "ok" || len(g.Rules) != 1) {
			t.Errorf("trash group = %+v", g)
		}
		if g.ID == "mail-downloads" && (g.State != "empty" || g.Items != 0) {
			t.Errorf("mail group = %+v", g)
		}
	}
}

func TestPrintGroupsNoAccessUnknownAndNotes(t *testing.T) {
	fakeHome(t)
	var out strings.Builder
	a := newApp(strings.NewReader(""), &out, &out)
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	a.titles = cat.GroupTitle
	groups := []scanner.GroupSummary{
		{ID: "trash", Rules: []string{"cleanup.trash"}, State: scanner.GroupNoAccess},
		{ID: "user-caches", Rules: []string{"cleanup.user-caches"}, Items: 1, Size: 4096, State: scanner.GroupOK},
		{ID: "mail-downloads", Rules: []string{"cleanup.mail-downloads"}, State: scanner.GroupNoAccess},
		{ID: "ios-backups", Rules: []string{"cleanup.ios-backups"}, State: scanner.GroupNoAccess},
	}
	items := []scanner.Item{{
		Group: "user-caches", Path: "/h/Library/Caches/com.x.y", Risk: "safe", SizeOnDisk: 4096,
		Blocked: scanner.BlockedOwnerUnknown,
	}}
	a.printGroups(groups, items)
	a.printNotes([]scanner.RuleNote{{RuleID: "cleanup.trash", Path: "/Volumes/Backup", Reason: scanner.ReasonOtherVolume}})
	a.printAccessHelp(a.unreadableTitles(groups))
	want := `Trash [trash]: cannot be read (needs Full Disk Access)
  rules: cleanup.trash

User caches [user-caches]: 1 item, 4.1 kB (selected: 0 items, 0 B)
  rules: cleanup.user-caches
  [-]     4.1 kB  last used unknown     safe  /h/Library/Caches/com.x.y  cannot tell whether its app is running

Mail downloads [mail-downloads]: cannot be read (needs Full Disk Access)
  rules: cleanup.mail-downloads

iOS device backups [ios-backups]: cannot be read (needs Full Disk Access)
  rules: cleanup.ios-backups

Notes
  Trash on /Volumes/Backup is not covered in this version


Preen could not read: Trash, Mail downloads, iOS device backups.
It needs Full Disk Access: System Settings > Privacy & Security > Full Disk Access,
switch on the app you run preen from (your terminal), then quit and reopen it.
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestProbeLocation(t *testing.T) {
	home := fakeHome(t)
	if got := access.ProbeLocation(filepath.Join(home, "missing")); got != locNotPresent {
		t.Errorf("missing: %q", got)
	}
	dir := filepath.Join(home, "d")
	put(t, filepath.Join(dir, "f"), 1)
	if got := access.ProbeLocation(dir); got != locReadable {
		t.Errorf("readable: %q", got)
	}
	empty := filepath.Join(home, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := access.ProbeLocation(empty); got != locReadable {
		t.Errorf("empty: %q", got)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if os.Geteuid() != 0 {
		if got := access.ProbeLocation(dir); got != locNotReadable {
			t.Errorf("locked: %q", got)
		}
	}
}

func TestDoctorLocations(t *testing.T) {
	home := buildHome(t)
	withTrash(t, home)
	// By the real probe over the fake home: the Trash and the backups are
	// there, Mail's folder is not.
	r := runCmd(t, opts{fda: fdaGranted}, "doctor")
	for _, w := range []string{"Trash:              readable\n", "Mail downloads:     not present\n", "iOS device backups: readable\n"} {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("missing %q in:\n%s", w, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "Full Disk Access >") || strings.Contains(r.stdout, "Preen could not read") {
		t.Errorf("help printed although everything is readable or absent:\n%s", r.stdout)
	}

	// Through the seam: one location cannot be read.
	o := opts{fda: fdaGranted, location: func(p string) string {
		if strings.HasSuffix(p, ".Trash") {
			return locNotReadable
		}
		return locReadable
	}}
	r = runCmd(t, o, "doctor")
	if !strings.Contains(r.stdout, "Trash:              not readable\n") ||
		!strings.Contains(r.stdout, "Preen could not read: Trash.\n") ||
		!strings.Contains(r.stdout, "switch on the app you run preen from") {
		t.Errorf("doctor:\n%s", r.stdout)
	}
	var d jsonDoctor
	j := runCmd(t, o, "doctor", "--json")
	if err := json.Unmarshal([]byte(j.stdout), &d); err != nil {
		t.Fatal(err)
	}
	if d.Locations["trash"] != locNotReadable || d.Locations["mail_downloads"] != locReadable ||
		d.Locations["ios_backups"] != locReadable || len(d.Locations) != 3 {
		t.Errorf("locations = %v", d.Locations)
	}

	// Denied alone prints the help too, without naming a folder.
	r = runCmd(t, opts{fda: fdaDenied, location: func(string) string { return locNotPresent }}, "doctor")
	if strings.Contains(r.stdout, "Preen could not read") || !strings.Contains(r.stdout, "It needs Full Disk Access:") {
		t.Errorf("denied:\n%s", r.stdout)
	}
	// Granted and all readable: no help.
	r = runCmd(t, opts{fda: fdaGranted, location: func(string) string { return locReadable }}, "doctor")
	if strings.Contains(r.stdout, "It needs Full Disk Access") {
		t.Errorf("granted:\n%s", r.stdout)
	}
}

func TestScanSaysSomeFoldersCouldNotBeRead(t *testing.T) {
	fakeHome(t)
	var out strings.Builder
	a := newApp(strings.NewReader(""), &out, &out)
	a.titles = func(id string) string { return id }
	a.printGroups([]scanner.GroupSummary{
		{ID: "user-caches", Rules: []string{"r1"}, Items: 2, Size: 4096, State: scanner.GroupOK, Unread: true},
		{ID: "trash", Rules: []string{"r2"}, State: scanner.GroupNoAccess, Unread: true},
	}, nil)
	got := out.String()
	if !strings.Contains(got, "2 items, 4.1 kB (selected: 0 items, 0 B); some folders could not be read (needs Full Disk Access)\n") {
		t.Errorf("part line missing:\n%s", got)
	}
	if !strings.Contains(got, "trash [trash]: cannot be read (needs Full Disk Access)\n") {
		t.Errorf("whole line missing:\n%s", got)
	}
}

func accessApp(t *testing.T) (*app, *strings.Builder) {
	t.Helper()
	fakeHome(t)
	var out strings.Builder
	a := newApp(strings.NewReader(""), &out, &out)
	a.titles = func(id string) string { return id }
	return a, &out
}

func TestAccessHelpNamesAPartlyReadGroup(t *testing.T) {
	a, out := accessApp(t)
	groups := []scanner.GroupSummary{
		{ID: "user-caches", Items: 2, Size: 4096, State: scanner.GroupOK, Unread: true},
		{ID: "logs", Items: 1, State: scanner.GroupOK},
		{ID: "trash", State: scanner.GroupNoAccess, Unread: true},
	}
	titles := a.unreadableTitles(groups)
	if len(titles) != 2 || titles[0] != "user-caches" || titles[1] != "trash" {
		t.Fatalf("titles = %v", titles)
	}
	a.printAccessHelpFor(titles, anyPartlyRead(groups))
	if !strings.Contains(out.String(), "Preen could not read in full: user-caches, trash.\n") ||
		!strings.Contains(out.String(), "It needs Full Disk Access:") {
		t.Errorf("help:\n%s", out.String())
	}
}

func TestAccessHelpKeepsItsWordsWhenEveryGroupIsUnreadable(t *testing.T) {
	a, out := accessApp(t)
	groups := []scanner.GroupSummary{
		{ID: "trash", State: scanner.GroupNoAccess, Unread: true},
		{ID: "mail-downloads", State: scanner.GroupNoAccess},
		{ID: "logs", Items: 1, State: scanner.GroupOK},
	}
	titles := a.unreadableTitles(groups)
	if anyPartlyRead(groups) {
		t.Fatal("no group is only partly read")
	}
	a.printAccessHelpFor(titles, anyPartlyRead(groups))
	if !strings.Contains(out.String(), "Preen could not read: trash, mail-downloads.\n") || strings.Contains(out.String(), "in full") {
		t.Errorf("help:\n%s", out.String())
	}
}
