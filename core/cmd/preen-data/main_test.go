package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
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

// geoIPSource is a small valid geoip table; geoMapSource a small valid map.
func geoIPSource() []byte {
	b := []byte("AVGI\x01" + "2026-12 ")
	b = binary.BigEndian.AppendUint16(b, 2)
	b = append(b, "ZZUS"...)
	b = binary.BigEndian.AppendUint32(b, 2)
	b = binary.BigEndian.AppendUint32(b, 1)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, 0x08080000)
	b = append(b, 0, 1)
	b = binary.BigEndian.AppendUint64(b, 0)
	return append(b, 0)
}

func geoMapSource() []byte {
	b := []byte("AVGM\x01")
	b = binary.BigEndian.AppendUint16(b, 1)
	b = append(b, "US"...)
	b = append(b, 3)
	b = append(b, "USA"...)
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint32(b, 1)
	b = binary.BigEndian.AppendUint16(b, 3)
	for _, v := range []uint16{0, 0, 100, 0, 100, 100} {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return b
}

func (e *env) bytesFile(name string, b []byte) string {
	return e.file(name, string(b))
}

func TestBuildGeoRoundTrip(t *testing.T) {
	e := newEnv(t)
	for kind, src := range map[string][]byte{"geoip": geoIPSource(), "geomap": geoMapSource()} {
		in := e.bytesFile(kind+".bin", src)
		out := filepath.Join(e.dir, "o", kind+".pdat")
		code, stdout, stderr := e.run(e.seed, "build", "--kind", kind, "--version", "7", "--min-preen", "0.3.0", "--source", in, "--out", out)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", kind, code, stderr)
		}
		if strings.Contains(stdout+stderr, strings.TrimSpace(e.seed)) {
			t.Fatal("the seed was printed")
		}
		raw, err := datafile.ReadSource(out)
		if err != nil {
			t.Fatal(err)
		}
		h, body, err := datafile.DecodeRaw(raw, kind, e.pub, "v0.3.0")
		if err != nil || h.Version != 7 || h.Kind != kind || !bytes.Equal(body, src) {
			t.Fatalf("%s: %+v %v", kind, h, err)
		}
		if spec, _ := datafile.SpecOf(kind); spec.Raw(body) != nil {
			t.Fatalf("%s: the body does not pass its check", kind)
		}
		if code, so, se := e.run("", "verify", out, "--kind", kind); code != 0 || !strings.Contains(so, "version: 7") {
			t.Fatalf("verify %s: %d %q %q", kind, code, so, se)
		}
		other := "geomap"
		if kind == "geomap" {
			other = "geoip"
		}
		if code, _, _ := e.run("", "verify", out, "--kind", other); code == 0 {
			t.Fatal("verified under the other kind")
		}
	}
}

func TestBuildGeoRefusals(t *testing.T) {
	e := newEnv(t)
	ip, mp := geoIPSource(), geoMapSource()
	out := filepath.Join(e.dir, "o.pdat")
	other := newEnv(t)
	cases := map[string]struct {
		stdin string
		kind  string
		src   []byte
		extra []string
	}{
		"geoip truncated":     {e.seed, "geoip", ip[:len(ip)-1], nil},
		"geoip trailing":      {e.seed, "geoip", append(append([]byte{}, ip...), 1), nil},
		"geoip bad magic":     {e.seed, "geoip", append([]byte("XXXX"), ip[4:]...), nil},
		"geoip empty":         {e.seed, "geoip", nil, nil},
		"geomap truncated":    {e.seed, "geomap", mp[:len(mp)-1], nil},
		"geomap trailing":     {e.seed, "geomap", append(append([]byte{}, mp...), 1), nil},
		"geomap as geoip":     {e.seed, "geoip", mp, nil},
		"geoip as geomap":     {e.seed, "geomap", ip, nil},
		"seed of another key": {other.seed, "geoip", ip, nil},
		"no seed":             {"", "geoip", ip, nil},
		"rules with geoip":    {e.seed, "geoip", ip, []string{"--rules", "x.json"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			in := e.bytesFile("src.bin", tc.src)
			out := filepath.Join(e.dir, strings.ReplaceAll(name, " ", "-")+".pdat")
			args := append([]string{"build", "--kind", tc.kind, "--version", "1", "--min-preen", "0.3.0", "--source", in, "--out", out}, tc.extra...)
			code, _, stderr := e.run(tc.stdin, args...)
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
	// Missing source and a source that is not there.
	args := []string{"build", "--kind", "geoip", "--version", "1", "--min-preen", "0.3.0", "--out", out}
	if code, _, _ := e.run(e.seed, args...); code == 0 {
		t.Fatal("no --source accepted")
	}
	if code, _, _ := e.run(e.seed, append(args, "--source", filepath.Join(e.dir, "none.bin"))...); code == 0 {
		t.Fatal("missing source accepted")
	}
	// --source with the malware kind.
	if code, _, _ := e.run(e.seed, "build", "--kind", "malware", "--version", "1", "--min-preen", "0.3.0",
		"--rules", e.file("r.json", rulesJSON), "--source", e.bytesFile("s.bin", ip), "--out", out); code == 0 {
		t.Fatal("--source accepted for malware")
	}
}

func TestBuildGeoRefusesNonRegularSource(t *testing.T) {
	e := newEnv(t)
	out := filepath.Join(e.dir, "o.pdat")
	args := func(src string) []string {
		return []string{"build", "--kind", "geoip", "--version", "1", "--min-preen", "0.3.0", "--source", src, "--out", out}
	}
	if code, _, _ := e.run(e.seed, args(e.dir)...); code == 0 {
		t.Fatal("a folder was accepted as source")
	}
	fifo := filepath.Join(e.dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		code, _, _ := e.run(e.seed, args(fifo)...)
		done <- code
	}()
	select {
	case code := <-done:
		if code == 0 {
			t.Fatal("a FIFO was accepted as source")
		}
	case <-time.After(3 * time.Second):
		if f, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
			f.Close()
		}
		t.Fatal("a FIFO blocked the build")
	}
}

// The rules Preen ships pass the builder: what make data signs is taken whole.
func TestShippedRulesBuild(t *testing.T) {
	e := newEnv(t)
	rules, _ := filepath.Abs("../../../data/malware-rules.json")
	out := filepath.Join(e.dir, "malware.pdat")
	code, _, stderr := e.run(e.seed, "build", "--kind", "malware", "--version", "1", "--min-preen", "0.13.0",
		"--rules", rules, "--out", out)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	raw, err := datafile.ReadSource(out)
	if err != nil {
		t.Fatal(err)
	}
	// An older Preen refuses the whole file for its new rule form, so the file
	// must say that it is too new for it.
	if _, _, err := datafile.Decode(raw, "malware", e.pub, "v0.12.1"); err == nil {
		t.Fatal("an older Preen would take the file")
	}
	h, ents, err := datafile.Decode(raw, "malware", e.pub, "v0.13.0")
	if err != nil {
		t.Fatal(err)
	}
	list, err := datafile.DecodeMalware(ents)
	if err != nil || len(list) != h.Count || len(list) != 76 {
		t.Fatalf("%d of %d rules: %v", len(list), h.Count, err)
	}
}

func TestFlagErrors(t *testing.T) {
	for _, cmd := range []string{"build", "verify", "publish"} {
		var out, errb bytes.Buffer
		tl := &tool{stdin: strings.NewReader(""), stdout: &out, stderr: &errb}
		if code := tl.run([]string{cmd, "-h"}); code != 0 || strings.Contains(errb.String(), "help requested") {
			t.Errorf("%s -h: %d %q", cmd, code, errb.String())
		}
		errb.Reset()
		if code := tl.run([]string{cmd, "--nope"}); code != 2 || strings.Count(errb.String(), "not defined") != 1 {
			t.Errorf("%s --nope: %d %q", cmd, code, errb.String())
		}
	}
}
