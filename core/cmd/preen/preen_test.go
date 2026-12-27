//go:build preentest

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/access"
	"github.com/iRavenIO/preen/core/scanner"
)

func TestScanText(t *testing.T) {
	home := buildHome(t)
	r := runCmd(t, opts{}, "scan")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "scan.txt", normalise(r.stdout, home))
}

func TestScanJSON(t *testing.T) {
	home := buildHome(t)
	r := runCmd(t, opts{}, "scan", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	golden(t, "scan.json", normalise(r.stdout, home))
}

func TestScanOneModule(t *testing.T) {
	buildHome(t)
	if r := runCmd(t, opts{}, "scan", "cleanup"); r.code != 0 {
		t.Errorf("scan cleanup: exit %d: %s", r.code, r.err)
	}
	r := runCmd(t, opts{}, "scan", "nosuchmodule")
	if r.code != 2 || !strings.Contains(r.err, "unknown module") {
		t.Errorf("unknown module: exit %d, stderr %q", r.code, r.err)
	}
	// The other modules are scanned when they are named, by argument or by
	// --module, and "all" names every one.
	for _, args := range [][]string{
		{"scan", "developer"}, {"scan", "--module", "virtual-machines"},
		{"scan", "--module", "ai-models", "--module", "developer"}, {"scan", "all"}, {"scan", "--module", "all"},
	} {
		if r := runCmd(t, opts{}, args...); r.code != 0 {
			t.Errorf("%v: exit %d, stderr %q", args, r.code, r.err)
		}
	}
	if r := runCmd(t, opts{}, "scan", "--module", "nosuchmodule"); r.code != 2 || !strings.Contains(r.err, "unknown module") {
		t.Errorf("unknown --module: exit %d, stderr %q", r.code, r.err)
	}
}

// With no module named, scan (and clean, which picks modules the same way)
// looks at Cleanup only.
func TestScanDefaultIsCleanupOnly(t *testing.T) {
	buildHome(t)
	var v struct {
		Modules []string `json:"modules"`
	}
	out := runCmd(t, opts{}, "scan", "--json").stdout
	if err := json.Unmarshal([]byte(out), &v); err != nil || !reflect.DeepEqual(v.Modules, []string{"cleanup"}) {
		t.Errorf("scan: modules %v (%v)", v.Modules, err)
	}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"--module", "developer"}, []string{"developer"}},
		{[]string{"developer", "--module", "ai-models", "developer"}, []string{"ai-models", "developer"}},
		// "all" takes privacy too, and extensions, which only the command line scans.
		{[]string{"all"}, []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications", "privacy", "extensions"}},
	} {
		out := runCmd(t, opts{}, append([]string{"scan", "--json"}, tt.args...)...).stdout
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatal(err)
		}
		got := append([]string(nil), v.Modules...)
		sort.Strings(got)
		want := append([]string(nil), tt.want...)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%v: modules %v, want %v", tt.args, v.Modules, tt.want)
		}
	}
}

func TestCleanDryRunChangesNothing(t *testing.T) {
	home := buildHome(t)
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	if after := snapshot(t, home); !same(before, after) {
		t.Errorf("the dry run changed the tree\nbefore: %q\nafter:  %q", before, after)
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if !strings.HasPrefix(lines[0], "Dry run: nothing is removed") {
		t.Errorf("first line = %q", lines[0])
	}
	if last := lines[len(lines)-1]; last != "Dry run: nothing was removed." {
		t.Errorf("last line = %q", last)
	}
	golden(t, "clean-dry.txt", normalise(r.stdout, home))

	j := runCmd(t, opts{}, "clean", "--json")
	var v struct {
		DryRun  bool `json:"dry_run"`
		Results []struct {
			State  string `json:"state"`
			DryRun bool   `json:"dry_run"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(j.stdout), &v); err != nil {
		t.Fatal(err)
	}
	if !v.DryRun || len(v.Results) == 0 {
		t.Errorf("json dry_run = %v, results = %d", v.DryRun, len(v.Results))
	}
	for _, x := range v.Results {
		if !x.DryRun {
			t.Errorf("a result is not marked as a dry run: %+v", x)
		}
	}
	golden(t, "clean-dry.json", normalise(j.stdout, home))
	if after := snapshot(t, home); !same(before, after) {
		t.Error("the JSON dry run changed the tree")
	}
}

func TestCleanApplyTakesOnlySafe(t *testing.T) {
	home := buildHome(t)
	r := runCmd(t, opts{}, "clean", "--apply")
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	for _, gone := range []string{
		"Library/Caches/plaincache", "Library/Caches/com.example.tool", "Library/Logs/app.log",
	} {
		if exists(filepath.Join(home, gone)) {
			t.Errorf("%s should be removed", gone)
		}
	}
	for _, kept := range []string{
		"Downloads/old.dmg", "Library/Application Support/MobileSync/Backup/ABCD",
		"Library/Caches/partialcache", "elsewhere/r.crash",
	} {
		if !exists(filepath.Join(home, kept)) {
			t.Errorf("%s should stay", kept)
		}
	}
	golden(t, "clean-apply.txt", normalise(r.stdout, home))
}

func TestCleanApplyNamedReviewItemGoesToTrash(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	r := runCmd(t, opts{}, "clean", "--apply", "--item", dmg)
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	if exists(dmg) {
		t.Error("old.dmg is still in Downloads")
	}
	if !exists(filepath.Join(home, ".Trash/old.dmg")) {
		t.Error("old.dmg is not in the Trash")
	}
	if !strings.Contains(r.stdout, "Moved to the Trash: 1 item") {
		t.Errorf("summary missing:\n%s", r.stdout)
	}
}

func TestCleanItemThatNamesNothing(t *testing.T) {
	home := buildHome(t)
	before := snapshot(t, home)
	for _, name := range []string{
		filepath.Join(home, "Downloads"),               // an ancestor of an item
		filepath.Join(home, "Downloads/old.dmg/inner"), // inside an item
		"nothing-like-this",
	} {
		r := runCmd(t, opts{}, "clean", "--apply", "--item", name)
		if r.code != 2 {
			t.Errorf("--item %q: exit %d, want 2", name, r.code)
		}
		if !strings.Contains(r.err, "names no scanned item") {
			t.Errorf("--item %q: stderr %q", name, r.err)
		}
		if r.stdout != "" {
			t.Errorf("--item %q: stdout %q, want nothing run", name, r.stdout)
		}
	}
	if after := snapshot(t, home); !same(before, after) {
		t.Error("an unmatched --item removed something")
	}
}

const backupItem = "Library/Application Support/MobileSync/Backup/ABCD"

func TestNeverAutoNotATerminal(t *testing.T) {
	home := buildHome(t)
	backup := filepath.Join(home, backupItem)
	// Piped "y" must not count as a confirmation.
	r := runCmd(t, opts{stdin: "y\n"}, "clean", "--apply", "--item", backup)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	if !exists(backup) {
		t.Error("the backup was removed without a terminal")
	}
	if !strings.Contains(r.stdout, "needs-confirmation") {
		t.Errorf("no needs-confirmation rejection:\n%s", r.stdout)
	}
}

func TestNeverAutoDryRunDoesNotConfirm(t *testing.T) {
	home := buildHome(t)
	backup := filepath.Join(home, backupItem)
	r := runCmd(t, opts{stdin: "y\n", terminal: true}, "clean", "--item", backup)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	if !strings.Contains(r.stdout, "needs-confirmation") {
		t.Errorf("no needs-confirmation rejection:\n%s", r.stdout)
	}
	if strings.Contains(r.err, "Move") {
		t.Errorf("a dry run asked a question: %q", r.err)
	}
}

func TestNeverAutoTerminalAnswers(t *testing.T) {
	for _, tt := range []struct {
		name, stdin string
		trashed     bool
	}{
		{"y", "y\n", true},
		{"yes", "YES\n", true},
		{"n", "n\n", false},
		{"empty line", "\n", false},
		{"end of input", "", false},
		{"other", "maybe\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := buildHome(t)
			backup := filepath.Join(home, backupItem)
			r := runCmd(t, opts{stdin: tt.stdin, terminal: true}, "clean", "--apply", "--item", backup)
			if r.code != 0 {
				t.Fatalf("exit %d: %s", r.code, r.err)
			}
			if !strings.Contains(r.err, `Move "`+backup+`" (`) || !strings.Contains(r.err, ") to the Trash? [y/N]") {
				t.Errorf("prompt = %q", r.err)
			}
			inTrash := exists(filepath.Join(home, ".Trash/ABCD"))
			if inTrash != tt.trashed || exists(backup) == tt.trashed {
				t.Errorf("trashed = %v, want %v", inTrash, tt.trashed)
			}
			if !tt.trashed && !strings.Contains(r.stdout, "needs-confirmation") {
				t.Errorf("no needs-confirmation rejection:\n%s", r.stdout)
			}
		})
	}
}

func TestIgnoreRoundTrip(t *testing.T) {
	home := buildHome(t)
	cache := filepath.Join(home, "Library/Caches/plaincache")

	if r := runCmd(t, opts{}, "ignore", "list"); r.code != 0 || !strings.Contains(r.stdout, "Nothing is ignored") {
		t.Errorf("empty list: exit %d, %q", r.code, r.stdout)
	}
	if r := runCmd(t, opts{}, "ignore", "add", "~/Library/Caches/plaincache"); r.code != 0 || !strings.Contains(r.stdout, "Ignoring "+cache) {
		t.Errorf("add: exit %d, %q %q", r.code, r.stdout, r.err)
	}
	if r := runCmd(t, opts{}, "ignore", "add", cache); !strings.Contains(r.stdout, "Already ignored") {
		t.Errorf("second add: %q", r.stdout)
	}
	r := runCmd(t, opts{}, "ignore", "list")
	if strings.TrimSpace(r.stdout) != cache {
		t.Errorf("list = %q", r.stdout)
	}
	var j struct {
		Module string
		Paths  []string
	}
	if err := json.Unmarshal([]byte(runCmd(t, opts{}, "ignore", "list", "--json").stdout), &j); err != nil ||
		j.Module != "cleanup" || len(j.Paths) != 1 || j.Paths[0] != cache {
		t.Errorf("list --json = %+v, %v", j, err)
	}

	c := runCmd(t, opts{}, "clean", "--apply")
	if c.code != 0 {
		t.Fatalf("exit %d: %s", c.code, c.err)
	}
	if !exists(cache) {
		t.Error("an ignored item was removed")
	}
	if !strings.Contains(c.stdout, "ignored") {
		t.Errorf("no ignored rejection:\n%s", c.stdout)
	}

	if r := runCmd(t, opts{}, "ignore", "remove", cache); r.code != 0 || !strings.Contains(r.stdout, "No longer ignoring") {
		t.Errorf("remove: exit %d, %q", r.code, r.stdout)
	}
	if r := runCmd(t, opts{}, "ignore", "remove", cache); !strings.Contains(r.stdout, "Not on the list") {
		t.Errorf("second remove: %q", r.stdout)
	}
	if r := runCmd(t, opts{}, "ignore", "list"); !strings.Contains(r.stdout, "Nothing is ignored") {
		t.Errorf("list after remove: %q", r.stdout)
	}
}

func TestIgnoreModule(t *testing.T) {
	buildHome(t)
	runCmd(t, opts{}, "ignore", "add", "--module", "other", "/tmp/x")
	if r := runCmd(t, opts{}, "ignore", "list"); !strings.Contains(r.stdout, "Nothing is ignored") {
		t.Errorf("default module list: %q", r.stdout)
	}
	if r := runCmd(t, opts{}, "ignore", "list", "--module", "other"); strings.TrimSpace(r.stdout) != "/tmp/x" {
		t.Errorf("other module list: %q", r.stdout)
	}
}

func TestIgnoreUsage(t *testing.T) {
	buildHome(t)
	for _, args := range [][]string{
		{"ignore", "add", "relative/path"},
		{"ignore", "add"},
		{"ignore", "remove", "a", "b"},
		{"ignore", "bogus"},
		{"ignore"},
	} {
		if r := runCmd(t, opts{}, args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2 (stderr %q)", args, r.code, r.err)
		}
	}
}

func TestRules(t *testing.T) {
	home := buildHome(t)
	r := runCmd(t, opts{}, "rules")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "rules.txt", normalise(r.stdout, home))

	var list []map[string]any
	if err := json.Unmarshal([]byte(runCmd(t, opts{}, "rules", "--json").stdout), &list); err != nil || len(list) == 0 {
		t.Fatalf("rules --json: %v, %d entries", err, len(list))
	}
	for _, k := range []string{"id", "group", "risk", "remove", "paths", "owners"} {
		if _, ok := list[0][k]; !ok {
			t.Errorf("rules --json lacks %q", k)
		}
	}
}

func TestLogAfterRun(t *testing.T) {
	home := buildHome(t)
	if r := runCmd(t, opts{}, "log"); r.code != 0 || r.stdout != "" {
		t.Errorf("empty log: exit %d, %q", r.code, r.stdout)
	}
	runCmd(t, opts{}, "clean", "--apply")
	r := runCmd(t, opts{}, "log")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "log.txt", normalise(r.stdout, home))

	var recs []map[string]any
	if err := json.Unmarshal([]byte(runCmd(t, opts{}, "log", "--json").stdout), &recs); err != nil || len(recs) == 0 {
		t.Fatalf("log --json: %v, %d records", err, len(recs))
	}
	last := runCmd(t, opts{}, "log", "-n", "2", "--json")
	if err := json.Unmarshal([]byte(last.stdout), &recs); err != nil || len(recs) != 2 {
		t.Errorf("log -n 2: %v, %d records", err, len(recs))
	}
}

func TestDryRunWritesNoRunLine(t *testing.T) {
	buildHome(t)
	runCmd(t, opts{}, "clean")
	r := runCmd(t, opts{}, "log")
	if strings.Contains(r.stdout, "  run  ") {
		t.Errorf("a dry run wrote a run line:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "(dry run)") {
		t.Errorf("the dry run left no item lines:\n%s", r.stdout)
	}
	runCmd(t, opts{}, "clean", "--apply")
	if out := runCmd(t, opts{}, "log").stdout; strings.Count(out, "  run  ") != 1 {
		t.Errorf("want one run line after one real run:\n%s", out)
	}
	var recs []map[string]any
	if err := json.Unmarshal([]byte(runCmd(t, opts{}, "log", "-n", "1", "--json").stdout), &recs); err != nil ||
		len(recs) != 1 || recs[0]["kind"] != "run" || recs[0]["free_space_after"] == nil {
		t.Errorf("log --json run line: %v %v", err, recs)
	}
}

func TestLogNewestLast(t *testing.T) {
	buildHome(t)
	runCmd(t, opts{}, "clean", "--apply")
	all := strings.Split(strings.TrimSpace(runCmd(t, opts{}, "log").stdout), "\n")
	tail := strings.Split(strings.TrimSpace(runCmd(t, opts{}, "log", "-n", "1").stdout), "\n")
	if len(tail) != 1 || tail[0] != all[len(all)-1] {
		t.Errorf("log -n 1 = %q, want the last line %q", tail, all[len(all)-1])
	}
}

func TestDoctor(t *testing.T) {
	home := buildHome(t)
	for _, fda := range []string{fdaGranted, fdaDenied, fdaUnknown} {
		t.Run(fda, func(t *testing.T) {
			r := runCmd(t, opts{fda: fda}, "doctor")
			if r.code != 0 {
				t.Fatalf("exit %d: %s", r.code, r.err)
			}
			if !strings.Contains(r.stdout, "Full Disk Access: "+fda) {
				t.Errorf("status missing:\n%s", r.stdout)
			}
			out := normaliseDoctor(normalise(r.stdout, home))
			golden(t, "doctor-"+fda+".txt", out)

			var d jsonDoctor
			j := runCmd(t, opts{fda: fda}, "doctor", "--json")
			if err := json.Unmarshal([]byte(j.stdout), &d); err != nil || d.FullDiskAccess != fda || d.Version != "v0.0.0-test" {
				t.Errorf("doctor --json = %+v, %v", d, err)
			}
		})
	}
}

func normaliseDoctor(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		for _, k := range []string{"Go:", "macOS:", "Architecture:"} {
			if strings.HasPrefix(l, k) {
				l = k + " VALUE"
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func TestFullDiskAccessProbe(t *testing.T) {
	home := fakeHome(t)
	if got := access.ProbeFDA(); got != fdaUnknown {
		t.Errorf("missing file: %q, want unknown", got)
	}
	db := filepath.Join(home, "Library/Application Support/com.apple.TCC/TCC.db")
	put(t, db, 1)
	if got := access.ProbeFDA(); got != fdaGranted {
		t.Errorf("readable file: %q, want granted", got)
	}
	if err := os.Chmod(db, 0); err != nil {
		t.Fatal(err)
	}
	if got := access.ProbeFDA(); got != fdaDenied {
		t.Errorf("unreadable file: %q, want denied", got)
	}
}

func TestFailedItemExitsThree(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/lockedcache/sub/f.bin"), 1)
	put(t, filepath.Join(home, "Library/Caches/fine/f.bin"), 1)
	sub := filepath.Join(home, "Library/Caches/lockedcache/sub")
	if err := os.Chmod(sub, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755) })

	r := runCmd(t, opts{}, "clean", "--apply")
	if r.code != 3 {
		t.Errorf("exit %d, want 3\n%s", r.code, r.stdout)
	}
	if !strings.Contains(r.stdout, "Failed: 1") {
		t.Errorf("summary:\n%s", r.stdout)
	}
	if exists(filepath.Join(home, "Library/Caches/fine")) {
		t.Error("one failure stopped the rest")
	}
	// The same tree as a dry run is fine.
	if d := runCmd(t, opts{}, "clean"); d.code != 0 {
		t.Errorf("dry run exit %d", d.code)
	}
}

func TestUsageErrors(t *testing.T) {
	buildHome(t)
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"unknown command", []string{"bogus"}},
		{"unknown flag", []string{"clean", "--nope"}},
		{"unknown root flag", []string{"--nope"}},
		{"bad flag value", []string{"log", "-n", "x"}},
		{"log zero lines", []string{"log", "-n", "0"}},
		{"version extra", []string{"version", "x"}},
		{"rules extra", []string{"rules", "x"}},
		{"item without value", []string{"clean", "--item"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := runCmd(t, opts{}, tt.args...)
			if r.code != 2 {
				t.Errorf("exit %d, want 2", r.code)
			}
			if r.err == "" {
				t.Error("nothing on stderr")
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q", r.stdout)
			}
		})
	}
}

func TestRunFunction(t *testing.T) {
	var out, errb strings.Builder
	if code := run([]string{"version"}, strings.NewReader(""), &out, &errb); code != 0 || out.String() != "preen dev\n" {
		t.Errorf("version: exit %d, %q", code, out.String())
	}
	out.Reset()
	if code := run([]string{"--version"}, strings.NewReader(""), &out, &errb); code != 0 || out.String() != "preen dev\n" {
		t.Errorf("--version: exit %d, %q", code, out.String())
	}
	if code := run([]string{"bogus"}, strings.NewReader(""), &out, &errb); code != 2 {
		t.Errorf("unknown: exit %d", code)
	}
}

func TestFormatSize(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0 B", 999: "999 B", 1000: "1.0 kB", 4096: "4.1 kB", 1_500_000: "1.5 MB",
		2_000_000_000: "2.0 GB", 3_400_000_000_000: "3.4 TB",
	} {
		if got := formatSize(n); got != want {
			t.Errorf("formatSize(%d) = %q, want %q", n, got, want)
		}
	}
}

// A group that lists items and has a folder it cannot read is named in
// part_access, not in no_access, and both keys are in the output.
func TestCleanJSONListsPartAccessGroups(t *testing.T) {
	no, part := accessLists([]scanner.GroupSummary{
		{ID: "user-caches", Items: 2, State: scanner.GroupOK, Unread: true},
		{ID: "logs", Items: 1, State: scanner.GroupOK},
		{ID: "trash", State: scanner.GroupNoAccess, Unread: true},
	})
	if !reflect.DeepEqual(no, []string{"trash"}) || !reflect.DeepEqual(part, []string{"user-caches"}) {
		t.Errorf("no = %v, part = %v", no, part)
	}
	no, part = accessLists(nil)
	if no == nil || part == nil {
		t.Error("a list is nil")
	}
	buildHome(t)
	j := runCmd(t, opts{}, "clean", "--json")
	if !strings.Contains(j.stdout, `"part_access": []`) || !strings.Contains(j.stdout, `"no_access": []`) {
		t.Errorf("keys missing:\n%s", j.stdout)
	}
}
