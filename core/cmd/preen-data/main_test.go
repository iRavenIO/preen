package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/datafile"
)

type env struct {
	t    *testing.T
	pub  ed25519.PublicKey
	seed string
	dir  string
}

func newEnv(t *testing.T) *env {
	seed := make([]byte, ed25519.SeedSize)
	rand.Read(seed)
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	return &env{t, pub, base64.StdEncoding.EncodeToString(seed) + "\n", t.TempDir()}
}

func (e *env) run(stdin string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	tl := &tool{stdin: strings.NewReader(stdin), stdout: &out, stderr: &errb, pub: e.pub,
		now: func() time.Time { return time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) }}
	return tl.run(args), out.String(), errb.String()
}

func (e *env) file(name, content string) string {
	p := filepath.Join(e.dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

const rulesJSON = `[
 {"id":"zz-rule","family":"Z","severity":"adware","desc":"Zed.","team":"ABCDE12345"},
 {"id":"preen-test-sample","family":"Preen test file","severity":"malware","desc":"Preen's harmless test file. Safe to remove.","hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
]`

func TestBuildAndVerify(t *testing.T) {
	e := newEnv(t)
	rules := e.file("rules.json", rulesJSON)
	csv, _ := filepath.Abs("testdata/bazaar.csv")
	out := filepath.Join(e.dir, "sub", "malware.pdat")
	code, stdout, stderr := e.run(e.seed, "build", "--kind", "malware", "--version", "5", "--min-preen", "0.3.0",
		"--rules", rules, "--bazaar", csv, "--out", out)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "6 entries") {
		t.Fatalf("stdout %q", stdout)
	}
	if strings.Contains(stdout+stderr, strings.TrimSpace(e.seed)) {
		t.Fatal("the seed was printed")
	}
	raw, err := datafile.ReadSource(out)
	if err != nil {
		t.Fatal(err)
	}
	h, ents, err := datafile.Decode(raw, "malware", e.pub, "v0.3.0")
	if err != nil || h.Version != 5 || h.Count != 6 || !h.Created.Equal(time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", h, err)
	}
	list, err := datafile.DecodeMalware(ents)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range list {
		ids = append(ids, m.ID)
	}
	want := []string{"mb-aaaaaaaaaaaaaaaa", "mb-bbbbbbbbbbbbbbbb", "mb-dddddddddddddddd", "mb-eeeeeeeeeeeeeeee", "preen-test-sample", "zz-rule"}
	// Rows: macho (kept), dmg (kept), exe (dropped), mach-binary mime (kept),
	// duplicate hash (merged), short hash (skipped), app (kept).
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	if list[0].Family != "AMOS" || list[1].Family != "Unknown" || list[3].Family != "Unknown" {
		t.Fatalf("families %+v", list)
	}
	if list[0].Hash != strings.ToLower("AAAAAAAAAAAAAAAA1111111111111111111111111111111111111111aaaaaaaa") || list[0].Severity != "malware" ||
		list[0].Desc != "Known malware sample (MalwareBazaar)." {
		t.Fatalf("%+v", list[0])
	}

	code, stdout, stderr = e.run("", "verify", out, "--kind", "malware")
	if code != 0 || !strings.Contains(stdout, "version: 5") || !strings.Contains(stdout, "count: 6") {
		t.Fatalf("verify %d %q %q", code, stdout, stderr)
	}
	if code, _, _ = e.run("", "verify", out, "--kind", "geoip"); code == 0 {
		t.Fatal("wrong kind verified")
	}
	// Verify with a different key fails.
	other := newEnv(t)
	other.dir = e.dir
	if code, _, _ = other.run("", "verify", out, "--kind", "malware"); code == 0 {
		t.Fatal("verified with another key")
	}
}

func TestBuildRefusals(t *testing.T) {
	e := newEnv(t)
	rules := e.file("rules.json", rulesJSON)
	out := filepath.Join(e.dir, "o.pdat")
	base := []string{"build", "--kind", "malware", "--version", "1", "--min-preen", "0.3.0", "--rules", rules, "--out", out}
	other := newEnv(t)
	cases := map[string]struct {
		stdin string
		args  []string
	}{
		"seed of another key": {other.seed, base},
		"no seed":             {"", base},
		"short seed":          {"AAAA\n", base},
		"duplicate ids": {e.seed, append(append([]string{}, base[:8]...), "--rules", e.file("dup.json",
			`[{"id":"a","family":"F","severity":"pup","desc":"d","team":"ABCDE12345"},{"id":"a","family":"F","severity":"pup","desc":"d","team":"ABCDE12346"}]`), "--out", out)},
		"invalid entry": {e.seed, append(append([]string{}, base[:8]...), "--rules", e.file("bad.json",
			`[{"id":"a","family":"F","severity":"pup","desc":"d","team":"x"}]`), "--out", out)},
		"seed as flag": {e.seed, append(append([]string{}, base...), "--seed", strings.TrimSpace(e.seed))},
		"version zero": {e.seed, []string{"build", "--kind", "malware", "--version", "0", "--min-preen", "0.3.0", "--rules", rules, "--out", out}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := e.run(tc.stdin, tc.args...)
			if code == 0 {
				t.Fatal("accepted")
			}
			if strings.Contains(stderr, strings.TrimSpace(e.seed)) {
				t.Fatal("seed printed")
			}
			if _, err := os.Stat(out); err == nil {
				t.Fatal("a file was written")
			}
		})
	}
}
