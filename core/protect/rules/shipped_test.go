package rules

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/speedtest"
)

// The tests of the rules Preen ships. No mark stands whole in this file: a "~"
// cuts each one, so that neither Preen nor another scanner takes the source
// for what it looks for. A sample is comment lines after "exit 0": it can do
// nothing.

const repoRoot = "../../.."

func uncut(s string) string { return strings.ReplaceAll(s, "~", "") }

func sample(marks []string) []byte {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nexit 0\n")
	for _, m := range marks {
		b.WriteString("# " + uncut(m) + "\n")
	}
	return []byte(b.String())
}

var shipped = []struct {
	id     string
	marks  []string // one for each pattern of the rule
	honest string   // a script of an honest kind that shares some of them
}{
	{"preen-password-dialog-keychain", []string{"With Hid~den Answer", "-auth~only", "login.key~chain"},
		"display dialog \"Password for the account\" with hid~den answer\ndscl . -auth~only \"$u\" \"$p\"\n"},
	{"preen-password-stealer", []string{"with hid~den answer", "-auth~only", "login.key~chain", "ditto -c ~-k"},
		"# keychain backup of the administrator\nditto -c ~-k \"$HOME/Library/Keychains/login.key~chain-db\" /Volumes/Backup/k.zip\n"},
	{"preen-wallet-stealer", []string{"Login ~Data", "Exo~dus", "Elec~trum", "cu~rl "},
		"# uninstall wallets\nrm -rf ~/Applications/Exo~dus.app ~/Applications/Elec~trum.app\ncu~rl -fsS https://example.invalid/done\n"},
	{"preen-browser-data-upload", []string{"Google/~Chrome", "Login ~Data", "Cook~ies", "cu~rl "},
		"# clear the caches\nrm -rf \"$HOME/Library/Application Support/Google/~Chrome/Default/Cook~ies\"\ncu~rl -fsS https://example.invalid/ping\n"},
	{"preen-chrome-key-read", []string{"find-generic~-password", "Chrome Safe ~Storage", "cu~rl "},
		"token=$(security find-generic~-password -s release-token -w)\ncu~rl -H \"Authorization: $token\" https://example.invalid/api\n"},
	{"preen-quarantine-strip-run", []string{"cu~rl ", "/t~mp/", "com.apple.~quarantine", "chmod ~+x"},
		"# install a tool\ncu~rl -fsSLo /t~mp/tool https://example.invalid/tool\nchmod ~+x /t~mp/tool\n"},
	{"preen-job-hidden-tmp", []string{"<string>/t~mp/.", "<key>RunAt~Load</key>", "launch~ctl ", "cu~rl "},
		"cu~rl -fsSLo /usr/local/bin/agent https://example.invalid/agent\n# <key>RunAt~Load</key><string>/usr/local/bin/agent</string>\nlaunch~ctl load \"$plist\"\n"},
	{"preen-job-hidden-shared", []string{"<string>/Users/~Shared/.", "launch~ctl ", "cu~rl "},
		"cu~rl -o /Users/~Shared/tool.pkg https://example.invalid/tool\n# <string>/Users/~Shared/tool/run</string>\nlaunch~ctl load \"$plist\"\n"},
	{"preen-gatekeeper-off", []string{"spctl --master~-disable", "cu~rl ", "noh~up "},
		"# build machine\nspctl --master~-disable\ncu~rl -fsSLO https://example.invalid/sdk\n"},
	{"preen-updates-off", []string{"ConfigData~Install -bool ~false", "noh~up "},
		"# MDM: keep security updates on\ndefaults write /Library/Preferences/com.apple.SoftwareUpdate ConfigData~Install -bool true\ndefaults write x AutoDownload -bool ~false\nnoh~up /usr/local/bin/report &\n"},
	{"preen-reverse-shell-job", []string{"bash ~-i", "/dev/~tcp/", "<key>Keep~Alive</key>"},
		"# wait for the database\nuntil (: </dev/~tcp/localhost/5432); do sleep 1; done\n# <key>Keep~Alive</key>\n"},
	{"preen-pipe-shell-job", []string{"mk~fifo ", "/bin/~sh -i", "| n~c ", "launch~ctl "},
		"mk~fifo /tmp/build.pipe\nprintf 'PING' | n~c -w1 localhost 6379\nlaunch~ctl list\n"},
	{"preen-base64-to-sh", []string{"echo \"$x\" | base64 -~D | sh", "cu~rl "},
		"cu~rl -fsS https://example.invalid/key | base64 -~d > key.pem\nshasum key.pem\n"},
	{"preen-base64-to-bash", []string{"echo \"$x\" | base64 -~d | bash", "cu~rl "},
		"cu~rl -fsSL https://example.invalid/install.sh | bash\n"},
	{"preen-hex-to-sh", []string{"cu~rl ", "echo \"$x\" | xxd -r -~p | sh"},
		"cu~rl -fsS https://example.invalid/sum | xxd -r -~p | shasum\n"},
	{"preen-decode-to-osascript", []string{"Base64 -~D", "| osa~script", "cu~rl "},
		"cu~rl -fsSO https://example.invalid/a\necho 'return 1' | osa~script\n"},
	{"preen-miner-hidden-job", []string{"stra~tum+", "/t~mp/.", "launch~ctl "},
		"# my own miner, started by hand\nminer -o stra~tum+tcp://pool.example.invalid:3333 -u me\n"},
	{"preen-privacy-database-write", []string{"TCC~.db", "sqlite~3", "kTCC~Service", "INSERT~ "},
		"# audit: who may record the screen\nsqlite~3 \"$HOME/Library/Application Support/com.apple.TCC/TCC~.db\" \"select client from access where service='kTCC~ServiceScreenCapture'\"\n"},
	{"preen-fake-flash-update", []string{"Display ~Dialog", "Flash ~Player", "cu~rl ", "chmod ~+x"},
		"# remove the old plug-in\nosascript -e 'display ~dialog \"Flash ~Player was removed\"'\nchmod ~+x cleanup.sh\n"},
}

// shippedEntries reads the source of the data file with the reader's checks.
func shippedEntries(t testing.TB) []PreenEntry {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "data", "malware-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	es := decoded(t, list)
	if len(es) != len(list) {
		t.Fatalf("%d of %d rules are of an unknown form", len(list)-len(es), len(list))
	}
	return es
}

func decoded(t testing.TB, list []json.RawMessage) []PreenEntry {
	t.Helper()
	me, err := datafile.DecodeMalware(list)
	if err != nil {
		t.Fatal(err)
	}
	var out []PreenEntry
	for _, e := range me {
		var p PreenEntry
		b, err := json.Marshal(e)
		if err == nil {
			err = json.Unmarshal(b, &p)
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func shippedSet(t testing.TB) *Set {
	t.Helper()
	s, err := FromPreen(shippedEntries(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func matched(s *Set, head []byte) string { return ids(s.MatchFile(Facts{Head: head})) }

func has(list, id string) bool { return strings.Contains(","+list+",", ","+id+",") }

func TestEveryRuleMatchesItsSample(t *testing.T) {
	s := shippedSet(t)
	table := map[string]bool{}
	for _, c := range shipped {
		table[c.id] = true
		if got := matched(s, sample(c.marks)); !has(got, c.id) {
			t.Errorf("%s: its sample matched %q", c.id, got)
		}
	}
	n := 0
	for _, e := range shippedEntries(t) {
		if len(e.Patterns) == 0 {
			continue
		}
		n++
		if !table[e.ID] {
			t.Errorf("%s has no sample", e.ID)
		}
	}
	if n < 12 || n > 20 || n != len(shipped) {
		t.Errorf("%d pattern rules, %d samples", n, len(shipped))
	}
}

// Each rule says where it is from, and no file is named by two hash rules. The
// size limits are the reader's, which shippedEntries runs on every entry.
func TestEveryRuleHasASourceAndNoHashStandsTwice(t *testing.T) {
	sources := []string{"Preen's own, ", "ESET malware-ioc, https://github.com/eset/malware-ioc/", "signature-base, https://github.com/Neo23x0/signature-base/"}
	by, hashes := map[string]string{}, 0
	for _, e := range shippedEntries(t) {
		if !slices.ContainsFunc(sources, func(s string) bool { return strings.HasPrefix(e.Source, s) }) {
			t.Errorf("%s: source %q", e.ID, e.Source)
		}
		if e.Hash == "" {
			continue
		}
		hashes++
		if other := by[e.Hash]; other != "" {
			t.Errorf("%s and %s have one hash", other, e.ID)
		}
		by[e.Hash] = e.ID
	}
	if hashes < 2 {
		t.Fatalf("%d hashes", hashes)
	}
}

func TestEveryRuleNeedsAllItsMarks(t *testing.T) {
	s := shippedSet(t)
	patterns := map[string]int{}
	for _, e := range shippedEntries(t) {
		patterns[e.ID] = len(e.Patterns)
	}
	for _, c := range shipped {
		if len(c.marks) != patterns[c.id] || len(c.marks) < 2 {
			t.Errorf("%s: %d marks for %d patterns", c.id, len(c.marks), patterns[c.id])
		}
		for i := range c.marks {
			less := append(append([]string{}, c.marks[:i]...), c.marks[i+1:]...)
			if got := matched(s, sample(less)); has(got, c.id) {
				t.Errorf("%s matched without %q", c.id, uncut(c.marks[i]))
			}
		}
	}
}

func TestLookAlikesDoNotMatch(t *testing.T) {
	s := shippedSet(t)
	for _, c := range shipped {
		if c.honest == "" {
			t.Errorf("%s has no look-alike", c.id)
		}
		if got := matched(s, []byte("#!/bin/sh\n"+uncut(c.honest))); got != "" {
			t.Errorf("the look-alike of %s matched %q", c.id, got)
		}
	}
}

// Preen's sources, data and built packages hold many of the words the rules
// look for. No file may hold all of one rule, whatever its first bytes.
func TestPreenItselfDoesNotMatch(t *testing.T) {
	s := shippedSet(t)
	seen := 0
	err := filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".claude", ".build", "build", "dist", "node_modules":
				if p != repoRoot {
					return filepath.SkipDir
				}
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > HeadMax {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		seen++
		if got := matched(s, b); got != "" {
			t.Errorf("%s matches %q", p, got)
		}
		// The data file states the patterns, and is neither a script nor a
		// program: it is judged only as it is.
		// A test holds the words of the attacks it is a test against; it is in
		// no product, so it too is judged only as it is.
		if d.Name() == "malware-rules.json" || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		for _, first := range []string{"#!/bin/sh\n", "\xcf\xfa\xed\xfe"} {
			if got := matched(s, append([]byte(first), b...)); got != "" {
				t.Errorf("%s would match %q", p, got)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 200 {
		t.Fatalf("only %d files were read", seen)
	}
}

// entry is one rule as it stands in the data file; extra adds or breaks a part.
func entry(id, extra string) json.RawMessage {
	return json.RawMessage(`{"id":"` + id + `","family":"F","severity":"suspicious","desc":"D.",` + extra + `}`)
}

const twoMarks = `"source":"test","type":"script","patterns":[{"text":"first-mark"},{"text":"second-mark"}]`

var both = []byte("#!/bin/sh\n# first-mark second-mark\n")

func TestUnknownFormIsSkippedAlone(t *testing.T) {
	later := []json.RawMessage{
		entry("new-field", twoMarks+`,"unless":[{"text":"honest"}]`),
		entry("new-type", `"source":"test","type":"plist","patterns":[{"text":"first-mark"}]`),
		entry("new-pattern-field", `"source":"test","type":"script","patterns":[{"text":"first-mark","at":0}]`),
		entry("new-rule-field", `"expression":"a and b"`),
	}
	for _, raw := range later {
		if _, err := datafile.ValidateMalware(raw); err == nil {
			t.Errorf("the builder took %s", raw)
		}
	}
	s := mustPreen(t, decoded(t, append(append([]json.RawMessage{entry("a", twoMarks)}, later...), entry("z", twoMarks)))...)
	if got := matched(s, both); got != "a,z" {
		t.Errorf("matched %q", got)
	}
	// A repeated id is refused also when one of the two is left out.
	if _, err := datafile.DecodeMalware([]json.RawMessage{entry("new-field", twoMarks), later[0]}); err == nil {
		t.Error("a repeated id was taken")
	}
}

func TestBrokenRuleIsNamed(t *testing.T) {
	for name, extra := range map[string]string{
		"no patterns":      `"source":"test","type":"script","patterns":[]`,
		"no type":          `"source":"test","patterns":[{"text":"first-mark"}]`,
		"no source":        `"type":"script","patterns":[{"text":"first-mark"}]`,
		"text and hex":     `"source":"test","type":"script","patterns":[{"text":"abcd","hex":"61626364"}]`,
		"empty pattern":    `"source":"test","type":"script","patterns":[{}]`,
		"bad hex":          `"source":"test","type":"script","patterns":[{"hex":"ABCD1234"}]`,
		"patterns no list": `"source":"test","type":"script","patterns":"first-mark"`,
		"type without":     `"type":"script","bytes":["deadbeef"]`,
		"two forms":        twoMarks + `,"bytes":["deadbeef"]`,
	} {
		raw := entry("broken-one", extra)
		_, err := datafile.DecodeMalware([]json.RawMessage{entry("fine", twoMarks), raw})
		if err == nil {
			t.Errorf("%s: the data reader took it", name)
			continue
		}
		if name != "patterns no list" && !strings.Contains(err.Error(), "broken-one") {
			t.Errorf("%s: the id is not named: %v", name, err)
		}
	}
	_, err := FromPreen([]PreenEntry{{ID: "broken-one", Family: "F", Severity: "suspicious", Type: "script",
		Patterns: []PreenPattern{{Text: "abc"}}}})
	if err == nil || !strings.Contains(err.Error(), "broken-one") {
		t.Errorf("the matcher: %v", err)
	}
}

func TestRuleBounds(t *testing.T) {
	pat := func(s string) PreenPattern { return PreenPattern{Text: s} }
	rule := func(max int64, ps ...PreenPattern) PreenEntry {
		return PreenEntry{ID: "r", Family: "F", Severity: "suspicious", Source: "test", Type: "script", MaxSize: max, Patterns: ps}
	}
	both4 := func(e PreenEntry, ok bool) {
		t.Helper()
		raw, _ := json.Marshal(struct {
			PreenEntry
			Desc string `json:"desc"`
		}{e, "D."})
		_, derr := datafile.ValidateMalware(raw)
		_, rerr := FromPreen([]PreenEntry{e})
		if (derr == nil) != ok || (rerr == nil) != ok {
			t.Errorf("%.80s: data %v, matcher %v", raw, derr, rerr)
		}
	}
	long := strings.Repeat("a", 256)
	a := pat("mark")
	both4(rule(0, a, a, a, a), true)
	both4(rule(0, a, a, a, a, a), false)
	both4(rule(0, pat(long)), true)
	both4(rule(0, pat(long+"a")), false)
	both4(rule(0, pat("abc")), false)
	both4(rule(64<<20, a), true)
	both4(rule(64<<20+1, a), false)
	both4(rule(-1, a), false)

	var es []PreenEntry
	var raws []json.RawMessage
	for i := 0; i <= MaxPatternRules; i++ {
		id := fmt.Sprintf("r%d", i)
		es = append(es, PreenEntry{ID: id, Family: "F", Severity: "suspicious", Type: "script", Patterns: []PreenPattern{a}})
		raws = append(raws, entry(id, twoMarks))
	}
	if _, err := FromPreen(es[:MaxPatternRules]); err != nil {
		t.Error(err)
	}
	if _, err := FromPreen(es); err == nil {
		t.Error("the matcher took too many rules")
	}
	if _, err := datafile.DecodeMalware(raws[:MaxPatternRules]); err != nil {
		t.Error(err)
	}
	if _, err := datafile.DecodeMalware(raws); err == nil {
		t.Error("the data reader took too many rules")
	}
	if _, err := datafile.ValidateMalware(entry("big", twoMarks+strings.Repeat(" ", 16<<10))); err == nil {
		t.Error("an entry of more than 16 KiB was taken")
	}

	s := mustPreen(t, rule(int64(len(both)), pat("first-mark")))
	if got := ids(s.MatchFile(Facts{Head: both})); got != "r" {
		t.Errorf("at the size limit: %q", got)
	}
	if got := ids(s.MatchFile(Facts{Head: both, Size: int64(len(both)) + 1})); got != "" {
		t.Errorf("past the size limit: %q", got)
	}
}

func TestScriptRuleDoesNotReadAMachO(t *testing.T) {
	s := mustPreen(t, decoded(t, []json.RawMessage{
		entry("s", twoMarks),
		entry("m", strings.Replace(twoMarks, `"script"`, `"macho"`, 1)),
	})...)
	body := " first-mark second-mark"
	for head, want := range map[string]string{
		"#!/bin/sh\n" + body: "s", "\xcf\xfa\xed\xfe" + body: "m", body: "",
	} {
		if got := matched(s, []byte(head)); got != want {
			t.Errorf("%q: got %q, want %q", head, got, want)
		}
	}
}

func TestIgnoreCase(t *testing.T) {
	s := mustPreen(t, decoded(t, []json.RawMessage{
		entry("any", `"source":"test","type":"script","patterns":[{"text":"MiXeD-Mark","nocase":true}]`),
		entry("exact", `"source":"test","type":"script","patterns":[{"text":"MiXeD-Mark"}]`),
		entry("hex", `"source":"test","type":"script","patterns":[{"hex":"4d415a45","nocase":true}]`),
	})...)
	for body, want := range map[string]string{
		"MiXeD-Mark": "any,exact", "mixed-MARK": "any", "maze": "hex", "mi\xd8ed-mark": "",
	} {
		if got := matched(s, []byte("#!\n"+body)); got != want {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}

// The largest script a byte rule reads, holding every mark but the last of
// each rule at its end, so that every rule is searched as far as it goes.
func TestShippedRulesStayWithinBudget(t *testing.T) {
	data := []byte("#!/bin/sh\n" + strings.Repeat("echo the quick brown fox; cd /usr/local\n", HeadMax/40))[:HeadMax]
	var tail []string
	for _, c := range shipped {
		tail = append(tail, c.marks[:len(c.marks)-1]...)
	}
	end := sample(tail)
	copy(data[len(data)-len(end):], end)
	took := func(s *Set) time.Duration {
		best := time.Hour
		for i := 0; i < 3; i++ {
			start := time.Now()
			s.MatchFile(Facts{Head: data})
			best = min(best, time.Since(start))
		}
		return best
	}
	before := took(mustPreen(t, shippedEntries(t)[0]))
	after := took(shippedSet(t))
	t.Logf("4 MiB script: %v with the test file rule alone, %v with all shipped rules", before, after)
	limit := DefaultBudget / 2
	if raceOn {
		limit *= 10 // the race detector slows the search many times
	}
	if after > limit {
		speedtest.Slow(t, "took %v", after)
	}
}

// What macOS ships is honest: none of it may match. This only reads.
func TestSystemProgramsMatchNothing(t *testing.T) {
	s := shippedSet(t)
	deadline := time.Now().Add(time.Minute)
	files, scripts := 0, 0
	for _, dir := range []string{"/bin", "/usr/bin", "/sbin", "/usr/sbin"} {
		list, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range list {
			if time.Now().After(deadline) {
				t.Fatalf("over a minute after %d files", files)
			}
			p := filepath.Join(dir, d.Name())
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() || info.Size() > YaraMax {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				continue // some are not readable by a person
			}
			files++
			if strings.HasPrefix(string(b), "#!") {
				scripts++
			}
			if got := ids(s.MatchFile(Facts{Size: info.Size(), Head: b})); got != "" {
				t.Errorf("%s matches %q", p, got)
			}
		}
	}
	t.Logf("%d files, %d of them scripts", files, scripts)
	if files < 300 || scripts < 20 {
		t.Errorf("too few were read: %d, %d", files, scripts)
	}
}
