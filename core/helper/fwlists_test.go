//go:build preentest

package helper

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/firewall"
)

func TestFwStateListFields(t *testing.T) {
	v := firewall.View{
		State: firewall.State{Version: 1, Lists: map[string]bool{"trackers": true}},
		Lists: map[string]firewall.ListInfo{
			"trackers": {Available: true, Name: "Trackers and ads", Source: "Example hosts", Licence: "MIT", Domains: 12345, Version: 202612051200},
			"malware":  {},
		},
	}
	got := string(fwStateReply("r1", v))
	want := `"lists":[{"id":"malware","on":false,"available":false,"name":"","source":"","licence":"","domains":0,"version":0},` +
		`{"id":"trackers","on":true,"available":true,"name":"Trackers and ads","source":"Example hosts","licence":"MIT","domains":12345,"version":202612051200}]`
	if !strings.Contains(got, want) {
		t.Fatalf("reply\n got %s\nwant %s", got, want)
	}
	// A view without list data says every list is unavailable.
	got = string(fwStateReply("r2", firewall.View{}))
	if strings.Count(got, `"available":false,"name":"","source":"","licence":"","domains":0,"version":0`) != 2 {
		t.Fatalf("reply %s", got)
	}
}

func TestFirewallListKindsMatchListIDs(t *testing.T) {
	var ids []string
	for id := range FirewallListKinds {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if !slices.Equal(ids, firewall.ListIDs()) {
		t.Fatalf("%v and %v", ids, firewall.ListIDs())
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
	load := FirewallLists(places, "0.3.0")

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
