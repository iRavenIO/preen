package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/protect/ignore"
	"gitlab.com/koushamad/preen/core/protect/rules"
)

func TestHashRuleFindsFile(t *testing.T) {
	x := newFx(t)
	data := macho("hash-sample")
	x.put(testHome+"/Downloads/sample", data, 0o644)
	x.put(testHome+"/Downloads/other", macho("not-a-sample"), 0o644)
	r := x.scan(x.opts(hashRule("test.hash", string(data))))
	f := find(r, testHome+"/Downloads/sample")
	if f == nil {
		t.Fatalf("no finding: %+v", r)
	}
	if f.Group != GroupMalware || f.Source != SourcePreen || f.RuleID != "test.hash" || f.Family != "TestFamily" ||
		f.Severity != "malware" || f.SHA256 != sum(data) || f.Size != int64(len(data)) || f.ID == "" {
		t.Errorf("finding = %+v", f)
	}
	if len(r.Findings) != 1 || r.Verdict != VerdictFound {
		t.Errorf("findings %d, verdict %s", len(r.Findings), r.Verdict)
	}
}

// Team and cdhash rules reach the programs that a launch item or a running
// process names. Walked files are not checked against them (too many to read
// signatures one by one).
func TestTeamRuleFindsItemProgram(t *testing.T) {
	x := newFx(t)
	x.put("/opt/t/signed", macho("team-sample"), 0o755)
	x.put(testHome+"/Library/LaunchAgents/t.plist", launchPlist("com.test.t", "/opt/t/signed", true), 0o644)
	o := x.opts(rules.PreenEntry{ID: "test.team", Family: "F", Severity: "adware", Desc: "d", Team: "TEAMID1234"})
	o.Signer = signs{"/opt/t/signed": {Kind: codesig.DeveloperID, Valid: true, Team: "TEAMID1234", CDHash: strings.Repeat("ab", 20)}}.signer()
	f := find(x.scan(o), "/opt/t/signed")
	if f == nil || f.RuleID != "test.team" || f.Group != GroupAdware {
		t.Fatalf("finding = %+v", f)
	}
	o.Signer = signs{"/opt/t/signed": {Kind: codesig.DeveloperID, Valid: true, Team: "OTHERTEAM1"}}.signer()
	if r := x.scan(o); len(r.Findings) != 0 {
		t.Errorf("another team matched: %+v", r.Findings)
	}
}

func TestWalkedFilesAreNotMatchedByTeam(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Downloads/signed", macho("team-sample"), 0o644)
	o := x.opts(rules.PreenEntry{ID: "test.team", Family: "F", Severity: "adware", Desc: "d", Team: "TEAMID1234"})
	o.Signer = signs{"Downloads/signed": {Kind: codesig.DeveloperID, Valid: true, Team: "TEAMID1234"}}.signer()
	r := x.scan(o)
	if len(r.Findings) != 0 || r.Counts.Signatures != 0 {
		t.Errorf("findings %+v, signature reads %d", r.Findings, r.Counts.Signatures)
	}
}

func TestCDHashRuleFindsItemProgram(t *testing.T) {
	x := newFx(t)
	x.put("/opt/t/cd", macho("cd-sample"), 0o755)
	x.put(testHome+"/Library/LaunchAgents/cd.plist", launchPlist("com.test.cd", "/opt/t/cd", true), 0o644)
	cd := strings.Repeat("0f", 20)
	o := x.opts(rules.PreenEntry{ID: "test.cd", Family: "F", Severity: "pup", Desc: "d", CDHash: cd})
	o.Signer = signs{"/opt/t/cd": {Kind: codesig.AdHoc, CDHash: cd}}.signer()
	if f := find(x.scan(o), "/opt/t/cd"); f == nil || f.RuleID != "test.cd" {
		t.Fatalf("finding = %+v", f)
	}
}

func TestNameRuleFindsAppByBundleID(t *testing.T) {
	x := newFx(t)
	app := "/Applications/Evil.app/Contents"
	x.put(app+"/Info.plist", bundlePlist("com.example.badapp"), 0o644)
	x.put(app+"/MacOS/Evil", macho("name-sample"), 0o755)
	x.put("/Applications/Good.app/Contents/MacOS/Good", macho("fine"), 0o755)
	r := x.scan(x.opts(rules.PreenEntry{ID: "test.name", Family: "F", Severity: "malware", Desc: "d", Name: "com.example.badapp"}))
	f := find(r, app+"/MacOS/Evil")
	if f == nil || f.RuleID != "test.name" {
		t.Fatalf("finding = %+v (all %+v)", f, r.Findings)
	}
	if len(r.Findings) != 1 {
		t.Errorf("findings = %+v", r.Findings)
	}
}

func TestPathRuleFindsFile(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Library/Application Support/EvilCo/dropper", macho("path-sample"), 0o644)
	x.put(testHome+"/Library/Application Support/Fine/dropper", macho("path-sample"), 0o644)
	r := x.scan(x.opts(rules.PreenEntry{ID: "test.path", Family: "F", Severity: "malware", Desc: "d", Path: "~/Library/Application Support/EvilCo/*"}))
	if len(r.Findings) != 1 || r.Findings[0].Path != testHome+"/Library/Application Support/EvilCo/dropper" {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestBytesRuleFindsFile(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Desktop/bytes", macho("....unique-byte-run...."), 0o644)
	x.put(testHome+"/Desktop/plain.txt", []byte("....unique-byte-run...."), 0o644) // not a program: not read
	pat := ""
	for _, c := range []byte("unique-byte-run") {
		pat += string("0123456789abcdef"[c>>4]) + string("0123456789abcdef"[c&15])
	}
	r := x.scan(x.opts(rules.PreenEntry{ID: "test.bytes", Family: "F", Severity: "malware", Desc: "d", Bytes: []string{pat}}))
	if len(r.Findings) != 1 || r.Findings[0].Path != testHome+"/Desktop/bytes" {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestScriptWithShebangIsRead(t *testing.T) {
	x := newFx(t)
	script := "#!/bin/sh\necho harmless-script-sample\n"
	x.put(testHome+"/Downloads/run.sh", []byte(script), 0o644)
	r := x.scan(x.opts(hashRule("test.script", script)))
	if len(r.Findings) != 1 {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestXProtectRuleFindsFile(t *testing.T) {
	if !tagged {
		t.Skip("needs a test XProtect folder (test build)")
	}
	x := newFx(t)
	x.put(testHome+"/Downloads/xp", macho("..."+xpMarker+"..."), 0o644)
	r := x.scan(x.opts())
	f := find(r, testHome+"/Downloads/xp")
	if f == nil || f.Source != SourceXProtect || f.Group != GroupMalware {
		t.Fatalf("finding = %+v notes %v", f, r.Notes)
	}
	if r.XProtectRules == 0 {
		t.Error("no XProtect rule counted")
	}
}

func TestNoXProtectIsNeverClean(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Downloads/fine", macho("fine"), 0o644)
	o := x.opts()
	o.XProtectDir = t.TempDir() // holds no rule files
	r := x.scan(o)
	if r.Verdict == VerdictClean {
		t.Fatal("a scan without XProtect rules said clean")
	}
	if r.Verdict != VerdictIncomplete {
		t.Errorf("verdict = %s", r.Verdict)
	}
	found := false
	for _, n := range r.Notes {
		if strings.Contains(n, "XProtect rules could not be read") {
			found = true
		}
	}
	if !found {
		t.Errorf("no plain line about XProtect: %v", r.Notes)
	}
	if r.XProtectRules != 0 {
		t.Errorf("XProtectRules = %d", r.XProtectRules)
	}
}

func TestCleanNeedsEverythingChecked(t *testing.T) {
	if !tagged {
		t.Skip("needs a test XProtect folder (test build)")
	}
	x := newFx(t)
	x.put(testHome+"/Downloads/fine", macho("fine"), 0o644)
	r := x.scan(x.opts())
	if r.Verdict != VerdictClean || len(r.Findings) != 0 {
		t.Fatalf("verdict %s, %+v %v", r.Verdict, r.Findings, r.Notes)
	}
}

func TestPreenDataMissingIsAPlainLineAndScanRuns(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Downloads/fine", macho("fine"), 0o644)
	o := x.opts()
	o.PreenEntries = nil
	o.DataPlaces = datafile.Places{Slot: t.TempDir()}
	r := x.scan(o)
	if r.Counts.Files != 1 || r.Counts.Read != 1 {
		t.Errorf("the scan did not run: %+v", r.Counts)
	}
	has := false
	for _, n := range r.Notes {
		if strings.Contains(n, "Preen's own malware data is missing") {
			has = true
		}
	}
	if !has {
		t.Errorf("notes = %v", r.Notes)
	}
	if r.Verdict == VerdictClean {
		t.Error("said clean without Preen's data")
	}
}

func TestSymlinksAreNotFollowed(t *testing.T) {
	x := newFx(t)
	data := macho("link-sample")
	x.put("/opt/outside/sample", data, 0o644) // not in any scanned place
	x.link(testHome+"/Downloads/filelink", x.disk("/opt/outside/sample"))
	x.link(testHome+"/Downloads/dirlink", x.disk("/opt/outside"))
	x.link(testHome+"/Downloads/rel", "../../../opt/outside/sample")
	// A link inside a place to a file that is in the same place: one finding only.
	x.put(testHome+"/Desktop/real", data, 0o644)
	x.link(testHome+"/Desktop/alias", "real")
	// A place that is itself a link.
	x.link(testHome+"/Applications", x.disk("/opt/outside"))
	r := x.scan(x.opts(hashRule("test.link", string(data))))
	if len(r.Findings) != 1 || r.Findings[0].Path != testHome+"/Desktop/real" {
		t.Fatalf("findings = %+v", r.Findings)
	}
	listed := false
	for _, n := range r.NotRead {
		if strings.HasPrefix(n, testHome+"/Applications") && strings.Contains(n, "link") {
			listed = true
		}
	}
	if !listed {
		t.Errorf("the linked place is not listed: %v", r.NotRead)
	}
}

func TestOtherDeviceIsNotCrossed(t *testing.T) {
	x := newFx(t)
	data := macho("device-sample")
	x.put(testHome+"/Downloads/top", data, 0o644)
	x.put(testHome+"/Downloads/mount/inner", data, 0o644)
	old := sameDevice
	sameDevice = func(a, b uint64) bool { return false } // every sub folder looks like another volume
	t.Cleanup(func() { sameDevice = old })
	r := x.scan(x.opts(hashRule("test.dev", string(data))))
	if len(r.Findings) != 1 || r.Findings[0].Path != testHome+"/Downloads/top" {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestUnreadableFolderAndPlaceAreListed(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Downloads/locked/inner", macho("x"), 0o644)
	x.put(testHome+"/Desktop/inner", macho("x"), 0o644)
	for _, p := range []string{testHome + "/Downloads/locked", testHome + "/Desktop"} {
		if err := os.Chmod(x.disk(p), 0); err != nil {
			t.Fatal(err)
		}
		d := x.disk(p)
		t.Cleanup(func() { os.Chmod(d, 0o755) })
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	r := x.scan(x.opts())
	want := map[string]bool{testHome + "/Downloads/locked": false, testHome + "/Desktop": false}
	for _, n := range r.NotRead {
		for k := range want {
			if strings.HasPrefix(n, k+" ") {
				want[k] = true
			}
		}
	}
	for k, ok := range want {
		if !ok {
			t.Errorf("%s is not listed: %v", k, r.NotRead)
		}
	}
	if r.Verdict == VerdictClean {
		t.Error("clean with places not read")
	}
}

func TestCutFileIsIncompleteNeverClean(t *testing.T) {
	x := newFx(t)
	data := macho(strings.Repeat("c", 3*sniffBytes))
	x.put(testHome+"/Downloads/cut", data, 0o644)
	now := time.Now()
	old := clock
	clock = func() time.Time { now = now.Add(PerFileTimeout + time.Second); return now }
	t.Cleanup(func() { clock = old })
	r := x.scan(x.opts(hashRule("test.cut", string(data))))
	if len(r.Incomplete) != 1 || r.Incomplete[0] != testHome+"/Downloads/cut" {
		t.Fatalf("incomplete = %v", r.Incomplete)
	}
	if r.Verdict == VerdictClean || len(r.Findings) != 0 {
		t.Errorf("verdict %s findings %v", r.Verdict, r.Findings)
	}
}

func TestDocumentsOnlyExecutablesAndInstallers(t *testing.T) {
	x := newFx(t)
	data := macho("doc-sample")
	pkg := "pkg-sample-bytes"
	x.put(testHome+"/Documents/data.bin", data, 0o644)
	x.put(testHome+"/Documents/prog", data, 0o755)
	x.put(testHome+"/Documents/setup.pkg", []byte(pkg), 0o644)
	x.put(testHome+"/Documents/image.dmg", []byte(pkg), 0o644)
	x.put(testHome+"/Documents/arch.zip", []byte(pkg), 0o644)
	r := x.scan(x.opts(hashRule("test.doc", string(data)), hashRule("test.pkg", pkg)))
	got := map[string]bool{}
	for _, f := range r.Findings {
		got[f.Path] = true
	}
	for _, p := range []string{"/prog", "/setup.pkg", "/image.dmg"} {
		if !got[testHome+"/Documents"+p] {
			t.Errorf("%s was not found: %v", p, got)
		}
	}
	for _, p := range []string{"/data.bin", "/arch.zip"} {
		if got[testHome+"/Documents"+p] {
			t.Errorf("%s was read", p)
		}
	}
}

func TestZipIsSkippedEverywhere(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Downloads/a.zip", macho("zip-sample"), 0o644)
	r := x.scan(x.opts(hashRule("test.zip", string(macho("zip-sample")))))
	if len(r.Findings) != 0 {
		t.Errorf("zip was read: %+v", r.Findings)
	}
}

func TestBigFileOnlyWhenAHashRuleCouldMatch(t *testing.T) {
	old := bigFile
	bigFile = 1024
	t.Cleanup(func() { bigFile = old })
	x := newFx(t)
	data := macho(strings.Repeat("B", 2048))
	x.put(testHome+"/Downloads/big", data, 0o644)
	// With a hash rule the big file is hashed.
	r := x.scan(x.opts(hashRule("test.big", string(data))))
	if len(r.Findings) != 1 {
		t.Fatalf("a hash rule did not find the big file: %+v", r)
	}
	// With only a bytes rule it is not read at all.
	r = x.scan(x.opts(rules.PreenEntry{ID: "test.b", Family: "F", Severity: "malware", Desc: "d", Bytes: []string{"4242424242"}}))
	if len(r.Findings) != 0 || r.Counts.TooLarge != 1 {
		t.Errorf("findings %v, too large %d", r.Findings, r.Counts.TooLarge)
	}
}

func TestProcessMatchesThroughItsFile(t *testing.T) {
	x := newFx(t)
	data := macho("process-sample")
	x.put("/opt/bin/evil", data, 0o755)
	o := x.opts(hashRule("test.proc", string(data)))
	o.Processes = func() ([]Proc, int, error) {
		return []Proc{
			{PID: 1, PPID: 0, Exe: "/sbin/launchd", User: "root"},
			{PID: 500, PPID: 1, UID: 501, User: "tester", Exe: "/opt/bin/evil"},
			{PID: 501, PPID: 500, UID: 501, User: "tester", Exe: "/opt/bin/evil"},
		}, 2, nil
	}
	r := x.scan(o)
	f := find(r, "/opt/bin/evil")
	if f == nil || f.Group != GroupMalware || !f.Running || len(f.PIDs) != 2 || f.User != "tester" || f.Parent == "" {
		t.Fatalf("finding = %+v", f)
	}
	if r.Counts.Processes != 3 {
		t.Errorf("processes = %d", r.Counts.Processes)
	}
}

func TestProcessWithNoFileIsSuspiciousNeverMalware(t *testing.T) {
	x := newFx(t)
	o := x.opts(hashRule("test.none", "whatever"))
	o.Processes = func() ([]Proc, int, error) {
		return []Proc{{PID: 700, PPID: 1, User: "tester", Exe: "/opt/bin/vanished"}}, 0, nil
	}
	r := x.scan(o)
	f := find(r, "/opt/bin/vanished")
	if f == nil || f.Group != GroupSuspicious || f.Source != "" || f.RuleID != "" || !f.Running {
		t.Fatalf("finding = %+v", f)
	}
	if len(f.Reasons) < 2 {
		t.Errorf("reasons = %v", f.Reasons)
	}
	if len(r.Group(GroupMalware)) != 0 {
		t.Error("a process with no file was called malware")
	}
}

func TestProtectedProcessesAreNotJudged(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	o.Processes = func() ([]Proc, int, error) {
		return []Proc{{PID: 9, PPID: 1, Exe: "/System/Library/CoreServices/gone"}, {PID: 10, PPID: 1, Exe: "/usr/libexec/gone"}}, 0, nil
	}
	if r := x.scan(o); len(r.Findings) != 0 {
		t.Errorf("findings = %+v", r.Findings)
	}
}

func TestLaunchItemProgramIsScanned(t *testing.T) {
	x := newFx(t)
	data := macho("persist-sample")
	x.put("/opt/agent/evil", data, 0o755)
	x.put(testHome+"/Library/LaunchAgents/com.test.agent.plist", launchPlist("com.test.agent", "/opt/agent/evil", true), 0o644)
	x.put("/Library/LaunchDaemons/com.test.daemon.plist", launchPlist("com.test.daemon", "/opt/daemon/evil", true), 0o644)
	x.put("/opt/daemon/evil", data, 0o755)
	r := x.scan(x.opts(hashRule("test.persist", string(data))))
	if r.Counts.LaunchItems != 2 {
		t.Errorf("launch items = %d (%v)", r.Counts.LaunchItems, r.NotRead)
	}
	a := find(r, "/opt/agent/evil")
	d := find(r, "/opt/daemon/evil")
	if a == nil || d == nil {
		t.Fatalf("findings = %+v", r.Findings)
	}
	if !strings.Contains(a.StartedBy, "Launch agent com.test.agent") || !strings.Contains(d.StartedBy, "Launch daemon com.test.daemon") {
		t.Errorf("started by: %q, %q", a.StartedBy, d.StartedBy)
	}
}

func TestLaunchItemPlistMatchesByLabelAndPath(t *testing.T) {
	x := newFx(t)
	x.put("/opt/fine/prog", macho("fine"), 0o755)
	x.put("/Library/LaunchAgents/com.bad.label.plist", launchPlist("com.bad.label", "/opt/fine/prog", false), 0o644)
	x.put("/Library/LaunchAgents/com.other.plist", launchPlist("com.other", "/opt/fine/prog", false), 0o644)
	r := x.scan(x.opts(rules.PreenEntry{ID: "test.label", Family: "F", Severity: "adware", Desc: "d", Name: "com.bad.label"}))
	// The plist itself, and the program that item starts, match by the label.
	if len(r.Findings) != 2 || find(r, "/Library/LaunchAgents/com.bad.label.plist") == nil || find(r, "/opt/fine/prog") == nil {
		t.Fatalf("findings = %+v", r.Findings)
	}
	if find(r, "/Library/LaunchAgents/com.other.plist") != nil {
		t.Error("a clean label matched")
	}
}

func TestSuspiciousNeedsTwoReasons(t *testing.T) {
	x := newFx(t)
	prog := macho("susp-sample")
	for _, p := range []string{"one", "two", "none", "signed"} {
		x.put("/opt/"+p+"/prog", prog, 0o755)
	}
	// one reason: unsigned only (does not start at login)
	x.put(testHome+"/Library/LaunchAgents/one.plist", launchPlist("com.test.one", "/opt/one/prog", false), 0o644)
	// two reasons: unsigned and starts at login
	x.put(testHome+"/Library/LaunchAgents/two.plist", launchPlist("com.test.two", "/opt/two/prog", true), 0o644)
	// one reason: starts at login, but validly signed
	x.put(testHome+"/Library/LaunchAgents/signed.plist", launchPlist("com.test.signed", "/opt/signed/prog", true), 0o644)
	o := x.opts()
	o.Signer = signs{"/opt/signed/prog": valid}.signer()
	r := x.scan(o)
	if find(r, "/opt/one/prog") != nil {
		t.Error("one reason made a finding (unsigned)")
	}
	if find(r, "/opt/signed/prog") != nil {
		t.Error("one reason made a finding (login)")
	}
	f := find(r, "/opt/two/prog")
	if f == nil || f.Group != GroupSuspicious || len(f.Reasons) != 2 {
		t.Fatalf("finding = %+v", f)
	}
	if f.Reasons[0] != reasonNoSig || f.Reasons[1] != reasonLogin {
		t.Errorf("reasons = %v", f.Reasons)
	}
	if f.Source != "" || f.RuleID != "" {
		t.Error("a suspicious finding names a rule")
	}
}

// A walked file is reported only on a rule match, however it looks.
func TestWalkedFilesAreNeverSuspicious(t *testing.T) {
	x := newFx(t)
	x.put("/private/tmp/dropper", macho("tmp-sample"), 0o755)
	x.put(testHome+"/Library/Application Support/.tool/bin/prog", macho("hidden-sample"), 0o755)
	x.put(testHome+"/Downloads/.hidden/prog", macho("hidden2"), 0o755)
	r := x.scan(x.opts())
	if len(r.Findings) != 0 {
		t.Fatalf("walked files raised: %+v", r.Findings)
	}
}

// No signature plus a hidden or temporary folder is not enough: both are weak.
func TestWeakReasonsAloneAreNotEnough(t *testing.T) {
	x := newFx(t)
	x.put("/opt/.dev/prog", macho("weak"), 0o755)
	x.put(testHome+"/Library/LaunchAgents/weak.plist", launchPlist("com.test.weak", "/opt/.dev/prog", false), 0o644)
	if r := x.scan(x.opts()); len(r.Findings) != 0 {
		t.Fatalf("two weak reasons raised: %+v", r.Findings)
	}
	// The same program with a strong reason (it starts at login) is raised.
	x.put(testHome+"/Library/LaunchAgents/weak.plist", launchPlist("com.test.weak", "/opt/.dev/prog", true), 0o644)
	f := find(x.scan(x.opts()), "/opt/.dev/prog")
	if f == nil || len(f.Reasons) != 3 {
		t.Fatalf("finding = %+v", f)
	}
}

// A script is never signed, so it never gets the no-signature reason. Thin and
// fat Mach-O files do.
func TestNoSignatureCountsOnlyForMachO(t *testing.T) {
	x := newFx(t)
	x.put("/opt/s/script", []byte("#!/bin/sh\necho hi\n"), 0o755)
	x.put("/opt/s/thin", macho("thin"), 0o755)
	x.put("/opt/s/fat", []byte("\xca\xfe\xba\xbefat"), 0o755)
	for _, n := range []string{"script", "thin", "fat"} {
		x.put(testHome+"/Library/LaunchAgents/"+n+".plist", launchPlist("com.test."+n, "/opt/s/"+n, true), 0o644)
	}
	r := x.scan(x.opts())
	if find(r, "/opt/s/script") != nil {
		t.Errorf("a script was called unsigned: %+v", find(r, "/opt/s/script"))
	}
	for _, n := range []string{"thin", "fat"} {
		f := find(r, "/opt/s/"+n)
		if f == nil || !containsStr(f.Reasons, reasonNoSig) {
			t.Errorf("%s: %+v", n, f)
		}
	}
}

func TestImitatingAppleCountsAsAReason(t *testing.T) {
	x := newFx(t)
	x.put("/opt/x/prog", macho("imitate"), 0o755)
	x.put("/Library/LaunchDaemons/com.apple.fake.plist", launchPlist("com.apple.fake", "/opt/x/prog", false), 0o644)
	o := x.opts()
	o.Signer = signs{"/opt/x/prog": valid}.signer() // signed, so imitation is the only reason
	if r := x.scan(o); len(r.Findings) != 0 {
		t.Fatalf("one reason raised: %+v", r.Findings)
	}
	o.Signer = signs{}.signer() // unsigned: imitation plus no signature
	f := find(x.scan(o), "/opt/x/prog")
	if f == nil || !containsStr(f.Reasons, reasonImitate) {
		t.Fatalf("finding = %+v", f)
	}
}

func containsStr(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

type fakeIgnore map[[2]string]bool

func (m fakeIgnore) Has(sha, path string) bool { return m[[2]string{sha, path}] }

func TestIgnoredFindingIsDroppedAndCounted(t *testing.T) {
	x := newFx(t)
	data := macho("ignore-sample")
	x.put(testHome+"/Downloads/kept", data, 0o644)
	x.put(testHome+"/Downloads/copy", data, 0o644)
	o := x.opts(hashRule("test.ign", string(data)))
	o.Ignore = fakeIgnore{{sum(data), testHome + "/Downloads/kept"}: true}
	r := x.scan(o)
	if r.Ignored != 1 || len(r.Findings) != 1 || r.Findings[0].Path != testHome+"/Downloads/copy" {
		t.Fatalf("ignored %d, findings %+v", r.Ignored, r.Findings)
	}
	// The same path with another hash is raised again.
	o.Ignore = fakeIgnore{{strings.Repeat("0", 64), testHome + "/Downloads/kept"}: true}
	if r := x.scan(o); len(r.Findings) != 2 || r.Ignored != 0 {
		t.Errorf("a wrong hash hid a finding: %+v", r)
	}
}

func TestProgressAndCancel(t *testing.T) {
	x := newFx(t)
	for i := 0; i < 3*ProgressEvery; i++ {
		x.put(testHome+"/Downloads/f"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('A'+i/26%26))+string(rune('0'+i/676)), []byte("text"), 0o644)
	}
	var places []string
	calls := 0
	o := x.opts()
	o.Progress = func(p Progress) {
		calls++
		if len(places) == 0 || places[len(places)-1] != p.Place {
			places = append(places, p.Place)
		}
	}
	r := x.scan(o)
	if calls < 5 || len(places) < 5 || r.Counts.Files < ProgressEvery {
		t.Errorf("progress calls %d places %v files %d", calls, places, r.Counts.Files)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	oo := x.opts()
	r2, err := run(ctx, oo.Options, oo.seams)
	if err != nil || !r2.Cancelled || r2.Verdict == VerdictClean {
		t.Errorf("cancelled scan: %+v %v", r2, err)
	}
}

func TestBadOptionsAreRefused(t *testing.T) {
	for _, o := range []topts{{}, {Options: Options{Home: "relative"}}, {Options: Options{Home: "/Users/x"}, seams: seams{Root: "rel"}}} {
		if _, err := run(context.Background(), o.Options, o.seams); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
}

func TestAppBundleMainProgramOnly(t *testing.T) {
	x := newFx(t)
	data := macho("bundle-sample")
	x.put("/Applications/X.app/Contents/MacOS/X", macho("main"), 0o755)
	x.put("/Applications/X.app/Contents/Frameworks/lib.dylib", data, 0o644)
	r := x.scan(x.opts(hashRule("test.fw", string(data))))
	if len(r.Findings) != 0 {
		t.Errorf("inside of a bundle is not walked: %+v", r.Findings)
	}
	_ = filepath.Join
}

// The real ignore list, end to end: add, the next scan does not raise it,
// remove, it is raised again.
func TestIgnoreListEndToEnd(t *testing.T) {
	x := newFx(t)
	data := macho("keep-sample")
	x.put(testHome+"/Downloads/keep", data, 0o644)
	o := x.opts(hashRule("test.keep", string(data)))
	st, err := ignore.OpenAt(x.disk(testHome))
	if err != nil {
		t.Fatal(err)
	}
	run := func() Result {
		m, err := st.Matcher()
		if err != nil {
			t.Fatal(err)
		}
		o.Ignore = m
		return x.scan(o)
	}
	r := run()
	if len(r.Findings) != 1 {
		t.Fatalf("first scan: %+v", r.Findings)
	}
	e := ignore.Entry{SHA256: r.Findings[0].SHA256, Path: r.Findings[0].Path}
	if err := st.Add(e); err != nil {
		t.Fatal(err)
	}
	if r := run(); len(r.Findings) != 0 || r.Ignored != 1 {
		t.Fatalf("after add: %+v ignored %d", r.Findings, r.Ignored)
	}
	if ok, err := st.Remove(e); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if r := run(); len(r.Findings) != 1 || r.Ignored != 0 {
		t.Fatalf("after remove: %+v ignored %d", r.Findings, r.Ignored)
	}
}

// A scan turns off the downloading of cloud-only files for the process, so
// that reading a placeholder cannot start a download.
func TestScanStopsCloudDownloads(t *testing.T) {
	x := newFx(t)
	x.scan(x.opts())
	p := struct{ scope, iotype, policy int32 }{0, 3, 0}
	_, _, e := unix.Syscall(unix.SYS_IOPOLICYSYS, 1, uintptr(unsafe.Pointer(&p)), 0)
	if e != 0 {
		t.Fatal(e)
	}
	if p.policy&3 != 1 {
		t.Errorf("materialize policy = %d, want 1 (off)", p.policy)
	}
}
