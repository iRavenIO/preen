//go:build preentest

package fwlists

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/firewall"
)

func TestKindsMatchListIDs(t *testing.T) {
	var ids []string
	for id := range Kinds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	want := firewall.DataListIDs()
	sort.Strings(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("%v and %v", ids, firewall.DataListIDs())
	}
}

func signedList(t *testing.T, priv ed25519.PrivateKey, kind, body string, version int64) []byte {
	t.Helper()
	h := datafile.Header{Kind: kind, Version: version, Created: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), MinPreen: "0.3.0"}
	b, err := datafile.EncodeRaw(h, []byte(body), priv)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestHelperBadBlocklistIsAbsent(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	restore := datafile.SetForTest(pub, "")
	defer restore()
	dir := t.TempDir()
	places := func(kind string) datafile.Places {
		return datafile.Places{BuiltIn: filepath.Join(dir, kind+".pdat")}
	}
	write := func(kind string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, kind+".pdat"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	good := `{"name":"Trackers and ads","source":"Example hosts","licence":"MIT","domains":["a.example","b.example"]}`
	load := Lists(places, "0.3.0")

	// No file at all: both absent, no error.
	if got := load(); len(got) != 0 {
		t.Fatalf("no files: %+v", got)
	}
	cases := map[string][]byte{
		"signed by another key": signedList(t, other, datafile.BlocklistMalwareKind, good, 2),
		"bad body":              signedList(t, priv, datafile.BlocklistMalwareKind, `{"name":"x"}`, 2),
		"wrong kind":            signedList(t, priv, datafile.BlocklistTrackersKind, good, 2),
		"cut short":             signedList(t, priv, datafile.BlocklistMalwareKind, good, 2)[:10],
	}
	write(datafile.BlocklistTrackersKind, signedList(t, priv, datafile.BlocklistTrackersKind, good, 7))
	for name, b := range cases {
		write(datafile.BlocklistMalwareKind, b)
		got := load()
		if _, ok := got["malware"]; ok {
			t.Errorf("%s: the malware list was loaded", name)
		}
		tr, ok := got["trackers"]
		if !ok || tr.Version != 7 || tr.Name != "Trackers and ads" || tr.Licence != "MIT" || len(tr.Domains) != 2 {
			t.Errorf("%s: trackers %+v", name, tr)
		}
	}
	// A good malware file loads too.
	write(datafile.BlocklistMalwareKind, signedList(t, priv, datafile.BlocklistMalwareKind, good, 3))
	if got := load(); got["malware"].Version != 3 {
		t.Fatalf("good malware list: %+v", got)
	}
}
