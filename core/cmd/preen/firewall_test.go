//go:build preentest

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
)

// fwWorld points the rule file and the pf folder at a temp folder. As the
// tests do not run as root, Load skips its owner check.
func fwWorld(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	oldFile, oldDir, oldPlaces := fwFile, fwDir, fwListPlaces
	fwFile = filepath.Join(dir, "Preen", "firewall.json")
	fwDir = filepath.Join(dir, "Preen", "firewall")
	data := filepath.Join(dir, "data")
	fwListPlaces = func(kind string) datafile.Places {
		return datafile.Places{BuiltIn: filepath.Join(data, kind+".pdat")}
	}
	t.Cleanup(func() { fwFile, fwDir, fwListPlaces = oldFile, oldDir, oldPlaces })
}

func fwSave(t *testing.T, st firewall.State) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(fwFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := firewall.Save(fwFile, st); err != nil {
		t.Fatal(err)
	}
}

func fwLoaded(t *testing.T) firewall.State {
	t.Helper()
	st, err := firewall.Load(fwFile)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

const fwRuleID = "0123456789abcdef"

func fwOneRule() firewall.State {
	return firewall.State{Version: 1, Enabled: true, Lists: map[string]bool{"trackers": true},
		Rules: []firewall.Rule{{ID: fwRuleID, Action: firewall.Block, Kind: firewall.KindDomain, Value: "example.org",
			Direction: firewall.Out, Note: "ads"}}}
}

func TestFirewallStatusNeedsSudo(t *testing.T) {
	fwWorld(t)
	for _, args := range [][]string{{"firewall", "status"}, {"firewall", "list"}, {"firewall", "remove", fwRuleID},
		{"firewall", "on", "--apply"}, {"firewall", "add", "--action", "block", "--kind", "ip", "--value", "203.0.113.7", "--apply"}} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "needs root") || !strings.Contains(r.err, "sudo preen firewall") || r.stdout != "" {
			t.Errorf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
	if _, err := os.Lstat(filepath.Dir(fwFile)); !os.IsNotExist(err) {
		t.Errorf("a command without root made the folder: %v", err)
	}
}

func TestFirewallStatusPrintsState(t *testing.T) {
	fwWorld(t)
	r := runCmd(t, opts{root: true}, "firewall", "status")
	want := "Firewall: off\nEnforced by pf: no\nRules: 0\nLists on: malware, phishing, cryptomining, geo-kp, geo-ir\nmalware (security): on, not enforced. Waiting for data. Sign in to get it.\nphishing (security): on, not enforced. Waiting for data. Sign in to get it.\ncryptomining (security): on, not enforced. Waiting for data. Sign in to get it.\ntrackers (ads): off, no data yet\nsocial (content): off, no data yet\ngambling (content): off, no data yet\nadult (content): off, no data yet\nfakenews (content): off, no data yet\ngeo-kp (geography): on, the country KP, not enforced. Waiting for data. Sign in to get it.\ngeo-ir (geography): on, the country IR, not enforced. Waiting for data. Sign in to get it.\n"
	if r.code != exitOK || r.stdout != want {
		t.Fatalf("empty: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	fwSave(t, fwOneRule())
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		t.Fatal(err)
	}
	r = runCmd(t, opts{root: true}, "firewall", "status")
	if r.code != exitOK || !strings.Contains(r.stdout, "Firewall: on\n") || !strings.Contains(r.stdout, "Rules: 1\n") ||
		!strings.Contains(r.stdout, "Lists on: malware, phishing, cryptomining, trackers, geo-kp, geo-ir\n") {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{root: true}, "firewall", "status", "--json")
	if r.code != exitOK || !strings.Contains(r.stdout, `"enabled": true`) || !strings.Contains(r.stdout, `"rules": 1`) {
		t.Fatalf("json: code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

// The word on pf covers no rule for an app, so the status says who applies those.
func TestFirewallStatusTellsOfAppRules(t *testing.T) {
	fwWorld(t)
	st := fwOneRule()
	fwSave(t, st)
	if r := runCmd(t, opts{root: true}, "firewall", "status"); strings.Contains(r.stdout, "Rules for apps") {
		t.Fatalf("no rule names an app: %q", r.stdout)
	}
	mail := &firewall.App{BundleID: "com.example.mail", Name: "Mail"}
	st.Rules = append(st.Rules,
		firewall.Rule{ID: "0123456789abcde0", Action: firewall.Block, Kind: firewall.KindApp, Direction: firewall.Both, App: mail},
		firewall.Rule{ID: "0123456789abcde1", Action: firewall.Block, Kind: firewall.KindApp, Direction: firewall.Both,
			App: &firewall.App{BundleID: "com.example.off", Name: "Off"}, Off: true})
	fwSave(t, st)
	r := runCmd(t, opts{root: true}, "firewall", "status")
	if r.code != exitOK || !strings.Contains(r.stdout, "Rules for apps: 1 (not by pf: the network filter applies them while it is on;") {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestFirewallListPrintsRules(t *testing.T) {
	fwWorld(t)
	r := runCmd(t, opts{root: true}, "firewall", "list")
	if r.code != exitOK || r.stdout != "No rules.\nmalware (security): on, not enforced. Waiting for data. Sign in to get it.\nphishing (security): on, not enforced. Waiting for data. Sign in to get it.\ncryptomining (security): on, not enforced. Waiting for data. Sign in to get it.\ntrackers (ads): off, no data yet\nsocial (content): off, no data yet\ngambling (content): off, no data yet\nadult (content): off, no data yet\nfakenews (content): off, no data yet\ngeo-kp (geography): on, the country KP, not enforced. Waiting for data. Sign in to get it.\ngeo-ir (geography): on, the country IR, not enforced. Waiting for data. Sign in to get it.\n" {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	fwSave(t, fwOneRule())
	r = runCmd(t, opts{root: true}, "firewall", "list")
	if r.code != exitOK || !strings.Contains(r.stdout, fwRuleID+"  block  domain  example.org  out") || !strings.Contains(r.stdout, `"ads"`) {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestFirewallAddIsADryRunWithoutApply(t *testing.T) {
	fwWorld(t)
	r := runCmd(t, opts{}, "firewall", "add", "--action", "block", "--kind", "domain", "--value", "Example.ORG")
	if r.code != exitOK || r.stdout != "Would add: block domain example.org out\n"+fwNothingChanged+"\n" {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if _, err := os.Lstat(filepath.Dir(fwFile)); !os.IsNotExist(err) {
		t.Fatalf("a dry run made the folder: %v", err)
	}
}

func TestFirewallAddSaves(t *testing.T) {
	fwWorld(t)
	r := runCmd(t, opts{root: true}, "firewall", "add", "--action", "block", "--kind", "ip", "--value", "203.0.113.7",
		"--direction", "both", "--note", "test", "--apply")
	st := fwLoaded(t)
	if r.code != exitOK || len(st.Rules) != 1 || st.Rules[0].Value != "203.0.113.7" || st.Rules[0].Direction != firewall.Both {
		t.Fatalf("code %d out %q err %q, state %+v", r.code, r.stdout, r.err, st)
	}
	if r.stdout != "Added "+st.Rules[0].ID+".\n"+fwSavedLater+"\n" {
		t.Errorf("out %q", r.stdout)
	}
	// The same rule again is refused by the store, and nothing changes.
	r = runCmd(t, opts{root: true}, "firewall", "add", "--action", "block", "--kind", "ip", "--value", "203.0.113.7",
		"--direction", "both", "--apply")
	if r.code == exitOK || len(fwLoaded(t).Rules) != 1 {
		t.Fatalf("a second same rule: code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestFirewallAddRefusesABadRule(t *testing.T) {
	fwWorld(t)
	for _, args := range [][]string{
		{"--action", "drop", "--kind", "ip", "--value", "203.0.113.7"},
		{"--action", "block", "--kind", "ip", "--value", "127.0.0.1"},
		{"--action", "block", "--kind", "ip", "--value", "203.0.113.7", "--direction", "up"},
		{"--action", "block", "--kind", "app", "--value", "x"},
	} {
		r := runCmd(t, opts{root: true}, append(append([]string{"firewall", "add"}, args...), "--apply")...)
		if r.code != exitUsage || r.stdout != "" || strings.Contains(r.err, "firewall: ") {
			t.Errorf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
	if _, err := os.Lstat(fwFile); !os.IsNotExist(err) {
		t.Fatalf("a refused rule wrote the file: %v", err)
	}
}

func TestFirewallRemoveUnknownID(t *testing.T) {
	fwWorld(t)
	fwSave(t, fwOneRule())
	before, _ := os.ReadFile(fwFile)
	for _, apply := range []bool{false, true} {
		args := []string{"firewall", "remove", "fedcba9876543210"}
		if apply {
			args = append(args, "--apply")
		}
		r := runCmd(t, opts{root: true}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "no rule has the id fedcba9876543210; nothing was changed") {
			t.Errorf("apply %v: code %d out %q err %q", apply, r.code, r.stdout, r.err)
		}
	}
	if after, _ := os.ReadFile(fwFile); string(after) != string(before) {
		t.Fatal("the file changed")
	}
}

func TestFirewallRemoveSaves(t *testing.T) {
	fwWorld(t)
	fwSave(t, fwOneRule())
	r := runCmd(t, opts{root: true}, "firewall", "remove", fwRuleID)
	if r.code != exitOK || r.stdout != "Would remove: "+fwRuleID+` block domain example.org out "ads"`+"\n"+fwNothingChanged+"\n" {
		t.Fatalf("dry: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if len(fwLoaded(t).Rules) != 1 {
		t.Fatal("the dry run removed the rule")
	}
	r = runCmd(t, opts{root: true}, "firewall", "remove", fwRuleID, "--apply")
	if r.code != exitOK || r.stdout != "Removed "+fwRuleID+".\n"+fwSavedLater+"\n" || len(fwLoaded(t).Rules) != 0 {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestFirewallOnOffSave(t *testing.T) {
	fwWorld(t)
	r := runCmd(t, opts{}, "firewall", "on")
	if r.code != exitOK || r.stdout != "With --apply this turns the firewall on.\n"+fwNothingChanged+"\n" {
		t.Fatalf("dry: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if _, err := os.Lstat(fwFile); !os.IsNotExist(err) {
		t.Fatal("the dry run wrote the file")
	}
	r = runCmd(t, opts{root: true}, "firewall", "on", "--apply")
	if r.code != exitOK || r.stdout != "The firewall is on.\n"+fwSavedLater+"\n" || !fwLoaded(t).Enabled {
		t.Fatalf("on: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{root: true}, "firewall", "off", "--apply")
	if r.code != exitOK || r.stdout != "The firewall is off.\n"+fwSavedLater+"\n" || fwLoaded(t).Enabled {
		t.Fatalf("off: code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestFirewallOnAlreadyOn(t *testing.T) {
	fwWorld(t)
	fwSave(t, fwOneRule())
	fi, err := os.Stat(fwFile)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(fwFile)
	r := runCmd(t, opts{root: true}, "firewall", "on", "--apply")
	if r.code != exitOK || r.stdout != "The firewall is already on.\n" {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	after, err := os.Stat(fwFile)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(fwFile); string(b) != string(before) || !os.SameFile(fi, after) {
		t.Fatal("the file was saved again")
	}
}

func TestFirewallRunsNoProgram(t *testing.T) {
	b, err := os.ReadFile("firewall.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"os/exec"`, `"syscall"`, "pfctl\"", "core/root\""} {
		if strings.Contains(string(b), bad) {
			t.Errorf("firewall.go holds %s", bad)
		}
	}
}

func TestFirewallStatusPrintsLists(t *testing.T) {
	fwWorld(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(datafile.SetForTest(pub, ""))
	// Names in canonical, sorted form.
	names := make([]string, 12345)
	for i := range names {
		names[i] = fmt.Sprintf(`"d%05d.example"`, i)
	}
	body := `{"name":"Trackers and ads","source":"Example hosts","licence":"MIT","domains":[` + strings.Join(names, ",") + `]}`
	h := datafile.Header{Kind: datafile.BlocklistTrackersKind, Version: 202612051200, Created: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), MinPreen: "0.0.0"}
	raw, err := datafile.EncodeRaw(h, []byte(body), priv)
	if err != nil {
		t.Fatal(err)
	}
	p := fwListPlaces(datafile.BlocklistTrackersKind).BuiltIn
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	fwSave(t, fwOneRule())
	for _, args := range [][]string{{"firewall", "status"}, {"firewall", "list"}} {
		r := runCmd(t, opts{root: true}, args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "trackers (ads): on, 12,345 names (Trackers and ads, MIT)\n") ||
			!strings.Contains(r.stdout, "malware (security): on, not enforced. Waiting for data. Sign in to get it.\n") {
			t.Fatalf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
	r := runCmd(t, opts{root: true}, "firewall", "status", "--json")
	if r.code != exitOK || !strings.Contains(r.stdout, `"domains": 12345`) || !strings.Contains(r.stdout, `"licence": "MIT"`) {
		t.Fatalf("json: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	// A file signed by another key gives no data, not an error.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ = datafile.EncodeRaw(h, []byte(body), other)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	r = runCmd(t, opts{root: true}, "firewall", "status")
	if r.code != exitOK || !strings.Contains(r.stdout, "trackers (ads): on, not enforced. The data file is damaged. Sign in to get it anew.\n") {
		t.Fatalf("bad key: code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestGroupDigits(t *testing.T) {
	for n, want := range map[int]string{0: "0", 12: "12", 999: "999", 1000: "1,000", 12345: "12,345", 300000: "300,000", 1234567: "1,234,567"} {
		if got := groupDigits(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

func TestFirewallAddFor(t *testing.T) {
	fwWorld(t)
	now := time.Now().Truncate(time.Second)
	old := fwNow
	fwNow = func() time.Time { return now }
	t.Cleanup(func() { fwNow = old })
	until := now.Add(2 * time.Hour).Unix()
	shown := "until " + time.Unix(until, 0).Local().Format("2006-01-02 15:04")

	// A dry run says the end time and saves nothing.
	r := runCmd(t, opts{}, "firewall", "add", "--action", "allow", "--kind", "domain", "--value", "example.org", "--for", "2h")
	if r.code != exitOK || r.stdout != "Would add: allow domain example.org out "+shown+"\n"+fwNothingChanged+"\n" {
		t.Fatalf("dry run: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	// Out of 30m to 24h, or on another kind or action, is refused before
	// anything is written.
	for _, args := range [][]string{
		{"--action", "allow", "--kind", "domain", "--value", "example.org", "--for", "29m"},
		{"--action", "allow", "--kind", "domain", "--value", "example.org", "--for", "24h1s"},
		{"--action", "allow", "--kind", "domain", "--value", "example.org", "--for", "-1h"},
		{"--action", "block", "--kind", "domain", "--value", "example.org", "--for", "1h"},
		{"--action", "allow", "--kind", "range", "--value", "203.0.113.0/24", "--for", "1h"},
		{"--action", "allow", "--kind", "country", "--value", "SE", "--for", "1h"},
		{"--action", "allow", "--kind", "domain", "--value", "example.org", "--app", "com.example.a", "--app-name", "A", "--for", "1h"},
	} {
		r := runCmd(t, opts{root: true}, append(append([]string{"firewall", "add"}, args...), "--apply")...)
		if r.code != exitUsage || r.stdout != "" {
			t.Errorf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
	if r := runCmd(t, opts{root: true}, "firewall", "add", "--action", "block", "--kind", "ip", "--value", "203.0.113.7", "--for", "1h", "--apply"); !strings.Contains(r.err, firewall.TextUntilShape) {
		t.Errorf("words: %q", r.err)
	}
	if r := runCmd(t, opts{root: true}, "firewall", "add", "--action", "allow", "--kind", "ip", "--value", "203.0.113.7", "--for", "10m", "--apply"); !strings.Contains(r.err, "--for is 30m to 24h") {
		t.Errorf("words: %q", r.err)
	}
	if _, err := os.Lstat(fwFile); !os.IsNotExist(err) {
		t.Fatalf("a refused rule wrote the file: %v", err)
	}
	// The edges and an address are taken, and list shows the end time.
	for _, args := range [][]string{
		{"--action", "allow", "--kind", "domain", "--value", "example.org", "--for", "2h"},
		{"--action", "allow", "--kind", "ip", "--value", "203.0.113.7", "--for", "30m"},
		{"--action", "allow", "--kind", "ip", "--value", "203.0.113.8", "--for", "24h"},
	} {
		r := runCmd(t, opts{root: true}, append(append([]string{"firewall", "add"}, args...), "--apply")...)
		if r.code != exitOK {
			t.Fatalf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
	st := fwLoaded(t)
	if len(st.Rules) != 3 || st.Rules[0].Until != until || st.Rules[1].Until != now.Add(30*time.Minute).Unix() ||
		st.Rules[2].Until != now.Add(24*time.Hour).Unix() {
		t.Fatalf("rules %+v", st.Rules)
	}
	r = runCmd(t, opts{root: true}, "firewall", "list")
	if r.code != exitOK || !strings.Contains(r.stdout, "example.org  out") || !strings.Contains(r.stdout, shown+"\n") {
		t.Fatalf("list: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	// A rule without --for has no end time.
	r = runCmd(t, opts{root: true}, "firewall", "add", "--action", "allow", "--kind", "ip", "--value", "203.0.113.9", "--apply")
	if st := fwLoaded(t); r.code != exitOK || st.Rules[3].Until != 0 {
		t.Fatalf("code %d err %q rules %+v", r.code, r.err, st.Rules)
	}
}

// After a save the command says when the rule applies, in these words, and
// with --json adds nothing but the id and saved:true.
func TestCLISaveSaysWhenTheRuleApplies(t *testing.T) {
	fwWorld(t)
	const words = "Saved. A running Preen helper uses this rule within 15 seconds. Otherwise the firewall uses it when the helper next starts."
	if fwSavedLater != words {
		t.Fatalf("words %q", fwSavedLater)
	}
	r := runCmd(t, opts{root: true}, "firewall", "add", "--action", "block", "--kind", "ip", "--value", "203.0.113.7", "--apply")
	st := fwLoaded(t)
	if r.code != exitOK || len(st.Rules) != 1 || r.stdout != "Added "+st.Rules[0].ID+".\n"+words+"\n" {
		t.Fatalf("code %d out %q", r.code, r.stdout)
	}
	r = runCmd(t, opts{root: true}, "firewall", "remove", st.Rules[0].ID, "--apply", "--json")
	if r.code != exitOK || len(fwLoaded(t).Rules) != 0 || r.stdout != `{"id":"`+st.Rules[0].ID+`","saved":true}`+"\n" {
		t.Fatalf("json: code %d out %q", r.code, r.stdout)
	}
	r = runCmd(t, opts{root: true}, "firewall", "on", "--apply", "--json")
	if r.code != exitOK || r.stdout != `{"saved":true}`+"\n" {
		t.Fatalf("on: code %d out %q", r.code, r.stdout)
	}
	// A dry run saves nothing and does not say it applies.
	r = runCmd(t, opts{root: true}, "firewall", "off")
	if r.code != exitOK || strings.Contains(r.stdout, "Saved.") {
		t.Fatalf("dry run: %q", r.stdout)
	}
}

// The saved message names the helper's tick: 15 seconds.
func TestCLISaveSaysFifteenSeconds(t *testing.T) {
	const words = "Saved. A running Preen helper uses this rule within 15 seconds. Otherwise the firewall uses it when the helper next starts."
	if fwSavedLater != words {
		t.Fatalf("words %q", fwSavedLater)
	}
}

func TestCLIPrintsSkippedNames(t *testing.T) {
	if got := skippedNamesLine(0, []string{"x"}); got != "" {
		t.Fatalf("n 0 printed %q", got)
	}
	got := skippedNamesLine(7, []string{"b\u00fccher.example", "a\u202eb.example", "c\u2028d"})
	want := "Skipped 7 names Preen could not read, for example: b\u00fccher.example, ab.example, cd."
	if got != want {
		t.Fatalf("got %q", got)
	}
}
