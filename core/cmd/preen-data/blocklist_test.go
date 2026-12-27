package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/datafile"
)

const hostsSource = `# A hosts file
127.0.0.1 localhost
127.0.0.1 localhost.localdomain
255.255.255.255 broadcasthost
::1 localhost
0.0.0.0 local

0.0.0.0 Tracker.Example.
0.0.0.0 ads.example # an end comment
127.0.0.1 b.example c.example
bare.example
ads.example
`

// testShared names no host of the other tests' sources.
const testShared = "shared.invalid-host.test\n"

func (e *env) buildBlocklist(kind, source, out string) (int, string, string) {
	return e.buildShared(kind, source, e.file("shared.txt", testShared), out)
}

func (e *env) buildShared(kind, source, shared, out string) (int, string, string) {
	return e.run(e.seed, "build", "--kind", kind, "--shared-hosts", shared, "--name", "Test trackers", "--source-name", "Example hosts",
		"--licence", "MIT", "--source", source, "--version", "4", "--min-preen", "0.3.0", "--out", out)
}

func TestBuildBlocklistFromHostsFile(t *testing.T) {
	e := newEnv(t)
	src := e.file("hosts.txt", hostsSource)
	out := filepath.Join(e.dir, "built", "blocklist-trackers.pdat")
	code, stdout, stderr := e.buildBlocklist(datafile.BlocklistTrackersKind, src, out)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	// localhost, localhost.localdomain, broadcasthost (a line of another
	// form), the ::1 line and local are skipped.
	if !strings.Contains(stdout, "5 names kept, 5 skipped") {
		t.Fatalf("stdout %q", stdout)
	}
	if strings.Contains(stdout+stderr, strings.TrimSpace(e.seed)) {
		t.Fatal("the seed was printed")
	}
	raw, err := datafile.ReadSource(out)
	if err != nil {
		t.Fatal(err)
	}
	h, body, err := datafile.DecodeRaw(raw, datafile.BlocklistTrackersKind, e.pub, "dev")
	if err != nil || h.Version != 4 || h.MinPreen != "0.3.0" {
		t.Fatalf("%+v %v", h, err)
	}
	b, err := datafile.DecodeBlocklist(body)
	if err != nil {
		t.Fatal(err)
	}
	want := "ads.example b.example bare.example c.example tracker.example"
	if got := strings.Join(b.Domains, " "); got != want || b.Name != "Test trackers" || b.Source != "Example hosts" || b.Licence != "MIT" {
		t.Fatalf("got %q %+v", got, b)
	}
	// The malware kind builds the same way, under its own kind.
	out2 := filepath.Join(e.dir, "built", "blocklist-malware.pdat")
	if code, _, stderr := e.buildBlocklist(datafile.BlocklistMalwareKind, src, out2); code != 0 {
		t.Fatalf("malware: exit %d: %s", code, stderr)
	}
	raw, _ = datafile.ReadSource(out2)
	if _, _, err := datafile.DecodeRaw(raw, datafile.BlocklistTrackersKind, e.pub, "dev"); err == nil {
		t.Fatal("a malware list decoded as the trackers kind")
	}
}

func TestBuildBlocklistSkipsBadNames(t *testing.T) {
	names, skipped, err := parseBlocklistSource([]byte(strings.Join([]string{
		"0.0.0.0 example",           // one label
		"0.0.0.0 203.0.113.7",       // an IP address
		"2001:db8::1",               // an IP address
		"0.0.0.0 bad_name!.example", // not valid
		"0.0.0.0 bücher.example",    // not ASCII
		"0.0.0.0 a..example",        // an empty label
		"0.0.0.0 " + strings.Repeat("a", 64) + ".example",
		"192.168.1.1 router.example", // not a hosts block line
		"a.example b.example",        // two bare names
		"0.0.0.0 good.example",
		"0.0.0.0 GOOD.example.",
		"xn--bcher-kva.example",
		"   # only a comment",
		"",
	}, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, " ") != "good.example xn--bcher-kva.example" || skipped != 9 {
		t.Fatalf("names %v skipped %d", names, skipped)
	}
	// A source with no valid name builds nothing.
	e := newEnv(t)
	src := e.file("bad.txt", "0.0.0.0 localhost\nexample\n")
	out := filepath.Join(e.dir, "x.pdat")
	if code, _, stderr := e.buildBlocklist(datafile.BlocklistTrackersKind, src, out); code == 0 || !strings.Contains(stderr, "no domain") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("a file was written: %v", err)
	}
}

func TestBuildBlocklistRefusesURLSource(t *testing.T) {
	e := newEnv(t)
	out := filepath.Join(e.dir, "x.pdat")
	for _, src := range []string{"https://example.org/hosts", "http://example.org/hosts", "ftp://example.org/hosts", "HTTPS:example.org"} {
		code, _, stderr := e.buildBlocklist(datafile.BlocklistTrackersKind, src, out)
		if code == 0 || !strings.Contains(stderr, "not a URL") {
			t.Errorf("%s: exit %d: %s", src, code, stderr)
		}
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("a file was written: %v", err)
	}
	// The texts are required, and the malware flags do not belong.
	src := e.file("hosts.txt", hostsSource)
	if code, _, _ := e.run(e.seed, "build", "--kind", datafile.BlocklistTrackersKind, "--source", src, "--version", "1",
		"--min-preen", "0.3.0", "--out", out); code == 0 {
		t.Error("a list without name, source name and licence was built")
	}
	if code, _, _ := e.run(e.seed, "build", "--kind", "malware", "--name", "n", "--rules", src, "--version", "1",
		"--min-preen", "0.3.0", "--out", out); code == 0 {
		t.Error("--name was taken for the malware kind")
	}
}

func TestVerifyBlocklist(t *testing.T) {
	e := newEnv(t)
	src := e.file("hosts.txt", hostsSource)
	out := filepath.Join(e.dir, "blocklist-trackers.pdat")
	if code, _, stderr := e.buildBlocklist(datafile.BlocklistTrackersKind, src, out); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	code, stdout, stderr := e.run("", "verify", out, "--kind", datafile.BlocklistTrackersKind)
	if code != 0 || !strings.Contains(stdout, "version: 4") || !strings.Contains(stdout, "domains: 5") ||
		!strings.Contains(stdout, "licence: MIT") {
		t.Fatalf("verify %d %q %q", code, stdout, stderr)
	}
	if code, _, _ := e.run("", "verify", out, "--kind", datafile.BlocklistMalwareKind); code == 0 {
		t.Fatal("a trackers list verified as the malware list")
	}
	other := newEnv(t)
	if code, _, _ := other.run("", "verify", out, "--kind", datafile.BlocklistTrackersKind); code == 0 {
		t.Fatal("verified with another key")
	}
}

// built returns the names of the list in the file out.
func (e *env) built(out string) string {
	e.t.Helper()
	raw, err := datafile.ReadSource(out)
	if err != nil {
		e.t.Fatal(err)
	}
	_, body, err := datafile.DecodeRaw(raw, datafile.BlocklistTrackersKind, e.pub, "dev")
	if err != nil {
		e.t.Fatal(err)
	}
	b, err := datafile.DecodeBlocklist(body)
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.Join(b.Domains, " ")
}

func TestBuildBlocklistLeavesOutSharedHosts(t *testing.T) {
	e := newEnv(t)
	src := e.file("hosts.txt", strings.Join([]string{
		"pages.dev", "bad.pages.dev", "a.b.pages.dev", "notpages.dev",
		"x.blogspot.com", "blogspot.co.uk", "blogspot.tracker.example", "kept.example",
	}, "\n"))
	out := filepath.Join(e.dir, "x.pdat")
	shared := e.file("shared.txt", "# comment\npages.dev\nblogspot.*\n")
	code, stdout, stderr := e.buildShared(datafile.BlocklistTrackersKind, src, shared, out)
	if code != 0 || !strings.Contains(stdout, "3 names kept, 0 skipped, 5 left out") {
		t.Fatalf("exit %d %q %s", code, stdout, stderr)
	}
	if got, want := e.built(out), "blogspot.tracker.example kept.example notpages.dev"; got != want {
		t.Fatalf("got %q", got)
	}
	bad := e.file("bad-shared.txt", "pages.dev\n*.example\n")
	if code, _, stderr := e.buildShared(datafile.BlocklistTrackersKind, src, bad, out); code == 0 || !strings.Contains(stderr, "line 2") {
		t.Fatalf("a bad line was taken: exit %d: %s", code, stderr)
	}
}

// The file of the repository must drop the services that the phishing list held.
func TestShippedSharedHosts(t *testing.T) {
	raw, err := os.ReadFile("../../../data/shared-hosts.txt")
	if err != nil {
		t.Fatal(err)
	}
	h, err := parseSharedHosts(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"bit.ly", "pastebin.com", "telegra.ph", "x.pages.dev", "y.blogspot.com"} {
		if !h.covers(n) {
			t.Errorf("%s is not left out", n)
		}
	}
}

func TestBuildBlocklistRefusesWellKnownName(t *testing.T) {
	e := newEnv(t)
	out := filepath.Join(e.dir, "x.pdat")
	src := e.file("hosts.txt", "0.0.0.0 ads.example\n0.0.0.0 github.com\n")
	code, _, stderr := e.buildBlocklist(datafile.BlocklistTrackersKind, src, out)
	if code == 0 || !strings.Contains(stderr, "github.com, a well-known service") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("a file was written: %v", err)
	}
}

func TestBuildBlocklistFromFolder(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.dir, "trackers")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.file("trackers/one.txt", "0.0.0.0 b.example\n0.0.0.0 a.example\n")
	e.file("trackers/two.txt", "a.example\nc.example\n")
	out := filepath.Join(e.dir, "x.pdat")
	code, stdout, stderr := e.buildBlocklist(datafile.BlocklistTrackersKind, dir, out)
	if code != 0 || !strings.Contains(stdout, "3 names kept") {
		t.Fatalf("exit %d %q %s", code, stdout, stderr)
	}
	if got := e.built(out); got != "a.example b.example c.example" {
		t.Fatalf("got %q", got)
	}
	e.file("trackers/three.txt", "<html>not found</html>\n")
	if code, _, stderr := e.buildBlocklist(datafile.BlocklistTrackersKind, dir, out); code == 0 || !strings.Contains(stderr, "three.txt holds no domain") {
		t.Fatalf("a source with no name was taken: exit %d: %s", code, stderr)
	}
}
