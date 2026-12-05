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

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/firewall"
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
	want := "Firewall: off\nEnforced by pf: no\nRules: 0\nLists on: malware, phishing, cryptomining\nmalware (security): on, no data yet\nphishing (security): on, no data yet\ncryptomining (security): on, no data yet\ntrackers (ads): off, no data yet\nsocial (content): off, no data yet\ngambling (content): off, no data yet\nadult (content): off, no data yet\nfakenews (content): off, no data yet\ngeo-kp (geography): off, the country KP\n"
	if r.code != exitOK || r.stdout != want {
		t.Fatalf("empty: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	fwSave(t, fwOneRule())
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		t.Fatal(err)
	}
	r = runCmd(t, opts{root: true}, "firewall", "status")
	if r.code != exitOK || !strings.Contains(r.stdout, "Firewall: on\n") || !strings.Contains(r.stdout, "Rules: 1\n") ||
		!strings.Contains(r.stdout, "Lists on: malware, phishing, cryptomining, trackers\n") {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{root: true}, "firewall", "status", "--json")
	if r.code != exitOK || !strings.Contains(r.stdout, `"enabled": true`) || !strings.Contains(r.stdout, `"rules": 1`) {
		t.Fatalf("json: code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestFirewallListPrintsRules(t *testing.T) {
	fwWorld(t)
	r := runCmd(t, opts{root: true}, "firewall", "list")
	if r.code != exitOK || r.stdout != "No rules.\nmalware (security): on, no data yet\nphishing (security): on, no data yet\ncryptomining (security): on, no data yet\ntrackers (ads): off, no data yet\nsocial (content): off, no data yet\ngambling (content): off, no data yet\nadult (content): off, no data yet\nfakenews (content): off, no data yet\ngeo-kp (geography): off, the country KP\n" {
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
	if r.stdout != "Added "+st.Rules[0].ID+".\n"+fwHelperApplies+"\n" {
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
	if r.code != exitOK || r.stdout != "Removed "+fwRuleID+".\n"+fwHelperApplies+"\n" || len(fwLoaded(t).Rules) != 0 {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestFirewallOnOffSave(t *testing.T) {
	fwWorld(t)
	r := runCmd(t, opts{}, "firewall", "on")
	if r.code != exitOK || r.stdout != "Would turn the firewall on.\n"+fwNothingChanged+"\n" {
		t.Fatalf("dry: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if _, err := os.Lstat(fwFile); !os.IsNotExist(err) {
		t.Fatal("the dry run wrote the file")
	}
	r = runCmd(t, opts{root: true}, "firewall", "on", "--apply")
	if r.code != exitOK || r.stdout != "The firewall is on.\n"+fwHelperApplies+"\n" || !fwLoaded(t).Enabled {
		t.Fatalf("on: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{root: true}, "firewall", "off", "--apply")
	if r.code != exitOK || r.stdout != "The firewall is off.\n"+fwHelperApplies+"\n" || fwLoaded(t).Enabled {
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
			!strings.Contains(r.stdout, "malware (security): on, no data yet\n") {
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
	if r.code != exitOK || !strings.Contains(r.stdout, "trackers (ads): on, no data yet\n") {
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
