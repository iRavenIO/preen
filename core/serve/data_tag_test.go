//go:build preentest

package serve

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/dataindex"
	"github.com/iRavenIO/preen/core/netview"
)

func TestDataInstallAndState(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(datafile.SetForTest(pub, ""))

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(root, "Preen", "data")
	prev := dataPlaces
	dataPlaces = func(string) datafile.Places { return datafile.Places{Slot: slot} }
	t.Cleanup(func() { dataPlaces = prev })
	incoming := filepath.Join(root, "Preen", "incoming")

	s := netServer(t, &fakeNet{})
	loads := 0
	real := &realNet{version: s.version, loadGeo: func(string) netview.Geo { loads++; return netview.Geo{} }}
	s.net = real
	c := start(t, s)
	c.hello()

	c.send(`{"type":"data_state","request_id":"s"}`)
	if e := c.next(); e.str("incoming") != incoming {
		t.Fatalf("state: %v", e)
	}
	if st, err := os.Stat(incoming); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("incoming: %v %v", st, err)
	}

	file := func(name string, version int64, k ed25519.PrivateKey) {
		raw, err := datafile.Encode(datafile.Header{Kind: datafile.MalwareKind, Version: version,
			Created: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), MinPreen: "0.1.0"}, nil, k)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(incoming, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file("new", 5, key)
	file("old", 4, key)
	file("forged", 9, other)
	if err := os.Symlink("new", filepath.Join(incoming, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(incoming, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}

	install := func(kind, name string) event {
		c.send(fmt.Sprintf(`{"type":"data_install","request_id":"i","kind":%q,"file":%q}`, kind, name))
		return c.next()
	}
	real.load()
	if e := install("malware", "new"); e.str("type") != "data_install" {
		t.Fatalf("install: %v", e)
	}
	real.load()
	if loads != 2 {
		t.Errorf("geo data loaded %d times, want 2", loads)
	}
	installed, err := os.ReadFile(filepath.Join(slot, "malware.pdat"))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ kind, file, code string }{
		{"malware", "old", "not-newer"},
		{"malware", "new", "not-newer"},
		{"geoip", "new", "wrong-kind"},
		{"malware", "forged", "bad-signature"},
		{"malware", "link", codeDataNotPlain},
		{"malware", "pipe", codeDataNotPlain},
		{"malware", "none", codeDataNoFile},
		{"malware", "../data/malware.pdat", codeDataBadName},
		{"malware", filepath.Join(incoming, "new"), codeDataBadName},
		{"nothing", "new", codeDataUnknownKind},
	} {
		if e := install(tc.kind, tc.file); e.str("code") != tc.code {
			t.Errorf("%s %s: %v, want %s", tc.kind, tc.file, e, tc.code)
		}
	}
	c.send(`{"type":"data_install","request_id":"x","kind":"malware","file":"new","path":"/x"}`)
	if e := c.next(); e.str("code") != codeBadRequest {
		t.Errorf("unknown field: %v", e)
	}
	if err := os.Chmod(incoming, 0o755); err != nil {
		t.Fatal(err)
	}
	if e := install("malware", "new"); e.str("code") != "unsafe-place" {
		t.Errorf("open folder: %v", e)
	}
	if now, err := os.ReadFile(filepath.Join(slot, "malware.pdat")); err != nil || string(now) != string(installed) {
		t.Errorf("the installed file changed: %v", err)
	}

	// A file that is there and cannot be used is named, not shown as missing.
	if err := os.WriteFile(filepath.Join(slot, datafile.GeoIPKind+".pdat"), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.send(`{"type":"data_state","request_id":"d"}`)
	damaged, _ := c.next()["kinds"].([]any)
	for _, k := range damaged {
		m, _ := k.(map[string]any)
		ignored, _ := m["ignored"].(string)
		if m["kind"] == datafile.GeoIPKind && (m["source"] != sourceNone || ignored != "The update file is damaged.") {
			t.Errorf("damaged: %v", m)
		}
		if m["kind"] != datafile.GeoIPKind && ignored != "" {
			t.Errorf("not damaged: %v", m)
		}
	}
	if err := os.Remove(filepath.Join(slot, datafile.GeoIPKind+".pdat")); err != nil {
		t.Fatal(err)
	}

	c.send(`{"type":"data_state","request_id":"t"}`)
	e := c.next()
	kinds, _ := e["kinds"].([]any)
	first, _ := kinds[0].(map[string]any)
	if len(kinds) != len(datafile.Kinds()) || first["version"] != float64(5) || first["source"] != datafile.SourceUpdate || first["date"] != "2026-12-24" {
		t.Errorf("state: %v", e)
	}
	for _, k := range kinds[1:] {
		m, _ := k.(map[string]any)
		if m["source"] != sourceNone || m["version"] != nil || m["date"] != nil {
			t.Errorf("a kind with no data: %v", m)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// TestDataIndex asks which kinds of a server's index are newer than what is
// in use, and sees that a bad index is refused without its words.
func TestDataIndex(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(datafile.SetForTest(pub, ""))
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(root, "Preen", "data")
	prev := dataPlaces
	dataPlaces = func(string) datafile.Places { return datafile.Places{Slot: slot} }
	t.Cleanup(func() { dataPlaces = prev })

	raw, err := datafile.Encode(datafile.Header{Kind: datafile.MalwareKind, Version: 5,
		Created: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), MinPreen: "0.1.0"}, nil, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(slot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slot, "malware.pdat"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	c := start(t, netServer(t, &fakeNet{}))
	c.hello()
	ask := func(index string) event {
		line, _ := json.Marshal(map[string]string{"type": "data_index", "request_id": "n", "index": index})
		c.send(string(line))
		return c.next()
	}
	entry := func(kind string, version int) string {
		return fmt.Sprintf(`{"kind":%q,"version":%d,"file":"%s-%d.pdat","size":7}`, kind, version, kind, version)
	}
	index := func(entries ...string) string {
		return `{"format":1,"kinds":[` + strings.Join(entries, ",") + `]}`
	}
	kinds := func(e event) string {
		list, ok := e["newer"].([]any)
		if e.str("type") != "data_index" || !ok {
			t.Fatalf("answer: %v", e)
		}
		var out []string
		for _, v := range list {
			m := v.(map[string]any)
			out = append(out, fmt.Sprintf("%v %v %v %v", m["kind"], m["version"], m["file"], m["size"]))
		}
		return strings.Join(out, ";")
	}

	if got := kinds(ask(index(entry("malware", 6)))); got != "malware 6 malware-6.pdat 7" {
		t.Errorf("newer: %q", got)
	}
	for _, v := range []int{5, 4} {
		if got := kinds(ask(index(entry("malware", v)))); got != "" {
			t.Errorf("version %d: %q", v, got)
		}
	}
	if got := kinds(ask(index(entry("unheard-of", 9)))); got != "" {
		t.Errorf("unknown kind: %q", got)
	}
	// A field the engine does not know, at either level, refuses nothing.
	more := `{"format":1,"later":{"a":1},"kinds":[{"kind":"malware","version":6,"file":"malware-6.pdat","size":7,"later":true}]}`
	if got := kinds(ask(more)); got != "malware 6 malware-6.pdat 7" {
		t.Errorf("extra field: %q", got)
	}
	// A kind with no data counts as 0. The order is the engine's.
	all := datafile.Kinds()
	got := kinds(ask(index(entry(all[1], 1), entry(all[0], 6))))
	if !strings.HasPrefix(got, all[0]+" ") || !strings.Contains(got, ";"+all[1]+" 1 ") {
		t.Errorf("order: %q", got)
	}

	for name, bad := range map[string]string{
		"not json":    "secret-word",
		"double key":  `{"format":1,"format":1,"kinds":[]}`,
		"double kind": index(entry("malware", 6), entry("malware", 7)),
		"version":     index(entry("malware", 0)),
		"size":        index(`{"kind":"malware","version":9,"file":"malware-9.pdat","size":999999999999}`),
		"path":        index(`{"kind":"malware","version":9,"file":"../secret-word","size":7}`),
		"too large":   index() + strings.Repeat(" ", dataindex.MaxBytes),
	} {
		e := ask(bad)
		if e.str("code") != codeDataBadIndex || strings.Contains(fmt.Sprint(e), "secret-word") {
			t.Errorf("%s: %v", name, e)
		}
	}
	for _, line := range []string{
		`{"type":"data_index","request_id":"x"}`,
		`{"type":"data_index","request_id":"x","index":1}`,
		`{"type":"data_index","request_id":"x","index":"{}","path":"/x"}`,
	} {
		c.send(line)
		if e := c.next(); e.str("code") != codeBadRequest {
			t.Errorf("%s: %v", line, e)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
