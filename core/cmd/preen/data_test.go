//go:build preentest

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/datafile"
)

type dataEnv struct {
	home, builtDir string
	priv           ed25519.PrivateKey
}

func newDataEnv(t *testing.T) *dataEnv {
	t.Helper()
	home := fakeHome(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Cleanup(datafile.SetForTest(pub, dir))
	return &dataEnv{home: home, builtDir: dir, priv: priv}
}

func (d *dataEnv) file(t *testing.T, path string, version int64, minPreen string, key ed25519.PrivateKey) {
	t.Helper()
	if key == nil {
		key = d.priv
	}
	h := datafile.Header{Kind: "malware", Version: version, Created: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), MinPreen: minPreen, Count: 1}
	raw, err := datafile.Encode(h, []json.RawMessage{json.RawMessage(`{"id":"a","family":"F","severity":"malware","desc":"d","hash":"` + strings.Repeat("ab", 32) + `"}`)}, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (d *dataEnv) built(t *testing.T, version int64) {
	d.file(t, filepath.Join(d.builtDir, "malware.pdat"), version, "0.0.0", nil)
}

func (d *dataEnv) slot() string {
	return filepath.Join(d.home, "Library/Application Support/Preen/data/malware.pdat")
}

func TestDataStatusBuiltIn(t *testing.T) {
	d := newDataEnv(t)
	d.built(t, 10)
	r := runCmd(t, opts{}, "data", "status")
	if r.code != 0 || r.stdout != "malware: version 10, 2026-12-03, 1 entries, built-in\n" {
		t.Fatalf("%d %q %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "data", "status", "--json")
	var got []dataStatus
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil || len(got) != 1 || got[0].Version != 10 || got[0].Source != "built-in" {
		t.Fatalf("%q %v", r.stdout, err)
	}
}

func TestDataStatusNoData(t *testing.T) {
	newDataEnv(t)
	r := runCmd(t, opts{}, "data", "status")
	if r.code == 0 || !strings.Contains(r.stdout, "No malware data. Reinstall Preen.") {
		t.Fatalf("%d %q", r.code, r.stdout)
	}
}

func TestDataInstallRoundTrip(t *testing.T) {
	d := newDataEnv(t)
	d.built(t, 10)
	src := filepath.Join(t.TempDir(), "new.pdat")
	d.file(t, src, 11, "0.0.0", nil)
	r := runCmd(t, opts{}, "data", "install", src)
	if r.code != 0 || r.stdout != "Installed malware data version 11.\n" {
		t.Fatalf("%d %q %q", r.code, r.stdout, r.err)
	}
	if _, err := os.Stat(d.slot()); err != nil {
		t.Fatal(err)
	}
	r = runCmd(t, opts{}, "data", "status")
	if !strings.Contains(r.stdout, "version 11") || !strings.Contains(r.stdout, "update") {
		t.Fatalf("%q", r.stdout)
	}
}

// Security: a file that is not signed with Preen's key is never installed,
// and a planted slot file that is not signed is not used.
func TestDataInstallRefusals(t *testing.T) {
	d := newDataEnv(t)
	d.built(t, 10)
	dir := t.TempDir()
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	cases := map[string]struct {
		version int64
		min     string
		key     ed25519.PrivateKey
		want    string
	}{
		"unsigned by Preen": {99, "0.0.0", other, "not signed by Preen"},
		"equal version":     {10, "0.0.0", nil, "not newer"},
		"older version":     {3, "0.0.0", nil, "not newer"},
		"needs newer Preen": {99, "9.0.0", nil, "needs a newer Preen"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			src := filepath.Join(dir, "x.pdat")
			d.file(t, src, tc.version, tc.min, tc.key)
			r := runCmd(t, opts{}, "data", "install", src)
			if r.code == 0 || !strings.Contains(r.err, tc.want) || r.stdout != "" {
				t.Fatalf("%d %q %q", r.code, r.stdout, r.err)
			}
			if _, err := os.Stat(d.slot()); err == nil {
				t.Fatal("slot file written")
			}
		})
	}
	// A symlink as the file, and a missing file.
	src := filepath.Join(dir, "real.pdat")
	d.file(t, src, 99, "0.0.0", nil)
	link := filepath.Join(dir, "link.pdat")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if r := runCmd(t, opts{}, "data", "install", link); r.code == 0 {
		t.Fatal("symlink installed")
	}
	if r := runCmd(t, opts{}, "data", "install", filepath.Join(dir, "none")); r.code == 0 {
		t.Fatal("missing file installed")
	}
	if r := runCmd(t, opts{}, "data", "install"); r.code != exitUsage {
		t.Fatalf("code %d", r.code)
	}
}

func TestDataStatusIgnoresPlantedSlotFile(t *testing.T) {
	d := newDataEnv(t)
	d.built(t, 10)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	d.file(t, d.slot(), 99, "0.0.0", other)
	r := runCmd(t, opts{}, "data", "status")
	if r.code != 0 || !strings.Contains(r.stdout, "version 10") || !strings.Contains(r.stdout, "The update file is not signed by Preen.") {
		t.Fatalf("%d %q", r.code, r.stdout)
	}
}
