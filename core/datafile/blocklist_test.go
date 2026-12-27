package datafile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodBlocklist = `{"name":"Test trackers","source":"example list","licence":"CC0-1.0","domains":["a.example","b.example"]}`

func TestBlocklistValidator(t *testing.T) {
	long := strings.Repeat("x", MaxBlocklistText+1)
	many := make([]string, MaxBlocklistDomains+1)
	for i := range many {
		many[i] = fmt.Sprintf(`"d%07d.example"`, i)
	}
	label := strings.Repeat("a", 64)
	long253 := strings.Repeat(strings.Repeat("a", 62)+".", 4) + "ab" // 254 bytes
	body := func(name, source, licence, domains string) string {
		return `{"name":"` + name + `","source":"` + source + `","licence":"` + licence + `","domains":[` + domains + `]}`
	}
	cases := map[string]string{
		"not json":          `{`,
		"unknown field":     `{"name":"n","source":"s","licence":"l","domains":["a.example"],"extra":1}`,
		"trailing":          goodBlocklist + `{}`,
		"missing name":      `{"source":"s","licence":"l","domains":["a.example"]}`,
		"missing source":    `{"name":"n","licence":"l","domains":["a.example"]}`,
		"missing licence":   `{"name":"n","source":"s","domains":["a.example"]}`,
		"missing domains":   `{"name":"n","source":"s","licence":"l"}`,
		"empty name":        body("", "s", "l", `"a.example"`),
		"empty source":      body("n", "", "l", `"a.example"`),
		"empty licence":     body("n", "s", "", `"a.example"`),
		"long name":         body(long, "s", "l", `"a.example"`),
		"long source":       body("n", long, "l", `"a.example"`),
		"long licence":      body("n", "s", long, `"a.example"`),
		"control name":      body("n\\u0007", "s", "l", `"a.example"`),
		"control source":    body("n", "s\\n", "l", `"a.example"`),
		"control licence":   body("n", "s", "l\\u0000", `"a.example"`),
		"no domain":         body("n", "s", "l", ``),
		"too many":          body("n", "s", "l", strings.Join(many, ",")),
		"upper case":        body("n", "s", "l", `"A.example"`),
		"one label":         body("n", "s", "l", `"example"`),
		"trailing dot":      body("n", "s", "l", `"a.example."`),
		"ipv4":              body("n", "s", "l", `"203.0.113.7"`),
		"ipv6":              body("n", "s", "l", `"2001:db8::1"`),
		"unicode":           body("n", "s", "l", `"bücher.example"`),
		"space":             body("n", "s", "l", `"a b.example"`),
		"empty label":       body("n", "s", "l", `"a..example"`),
		"long label":        body("n", "s", "l", `"`+label+`.example"`),
		"over 253 bytes":    body("n", "s", "l", `"`+long253+`"`),
		"not sorted":        body("n", "s", "l", `"b.example","a.example"`),
		"twice":             body("n", "s", "l", `"a.example","a.example"`),
		"empty domain":      body("n", "s", "l", `""`),
		"domain not string": body("n", "s", "l", `1`),
	}
	for name, raw := range cases {
		err := BlocklistValidator([]byte(raw))
		if !errors.Is(err, ErrBadEntry) {
			t.Errorf("%s: got %v, want bad-entry", name, err)
		}
	}
	if err := BlocklistValidator([]byte(body("n", "s", "l", `"a.example","x"`))); err == nil ||
		!strings.Contains(err.Error(), "domain 1") {
		t.Errorf("the refusal does not give the index: %v", err)
	}
	big := make([]byte, MaxBlocklistBody+1)
	if err := BlocklistValidator(big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a body over 8 MiB: %v", err)
	}
	b, err := DecodeBlocklist([]byte(goodBlocklist))
	if err != nil || b.Name != "Test trackers" || b.Licence != "CC0-1.0" || len(b.Domains) != 2 {
		t.Fatalf("good body: %+v %v", b, err)
	}
	// The most domains a list may hold is accepted.
	if err := BlocklistValidator([]byte(body("n", "s", "l", strings.Join(many[:MaxBlocklistDomains], ",")))); err != nil {
		t.Errorf("%d domains: %v", MaxBlocklistDomains, err)
	}
	// A 253-byte name is accepted.
	ok253 := strings.Repeat(strings.Repeat("a", 62)+".", 4)[:252] + "b"
	if len(ok253) != 253 {
		t.Fatalf("len %d", len(ok253))
	}
	if err := BlocklistValidator([]byte(body("n", "s", "l", `"`+ok253+`"`))); err != nil {
		t.Errorf("a 253-byte name: %v", err)
	}
}

func TestBlocklistKindsInSpecOf(t *testing.T) {
	for _, kind := range []string{BlocklistTrackersKind, BlocklistMalwareKind} {
		spec, ok := SpecOf(kind)
		if !ok || spec.Encoding != EncodingBinary || spec.Raw == nil {
			t.Fatalf("%s: spec %+v %v", kind, spec, ok)
		}
		found := false
		for _, k := range Kinds() {
			found = found || k == kind
		}
		if !found {
			t.Errorf("%s is not in Kinds", kind)
		}
		if err := spec.Raw([]byte(`{}`)); !errors.Is(err, ErrBadEntry) {
			t.Errorf("%s: the spec does not check the list: %v", kind, err)
		}
	}
	if _, _, err := LoadBlocklist(Places{}, GeoIPKind, "dev"); !errors.Is(err, ErrWrongKind) {
		t.Errorf("LoadBlocklist took the geoip kind: %v", err)
	}
}

func TestLoadBlocklistChecksSignatureFirst(t *testing.T) {
	f := newFixture(t)
	_, other := testKey(t)
	kind := BlocklistTrackersKind
	h := geoHeader(kind)
	h.Version = 7
	// Signed with another key, and a body that also fails the list check: the
	// signature is what refuses it.
	bad, err := EncodeRaw(h, []byte(`{"name":`), other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeEnc(bad, kind, f.pub, "dev", BlocklistSpec); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("want bad-signature before the body is read, got %v", err)
	}
	p := filepath.Join(f.dir, kind+".pdat")
	if err := os.WriteFile(p, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadBlocklist(Places{BuiltIn: p}, kind, "dev", f.pub); !errors.Is(err, ErrNoData) {
		t.Fatalf("a file signed by another key was used: %v", err)
	}
	// A good body signed by another key is refused too.
	forged, _ := EncodeRaw(h, []byte(goodBlocklist), other)
	if err := os.WriteFile(p, forged, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadBlocklist(Places{BuiltIn: p}, kind, "dev", f.pub); !errors.Is(err, ErrNoData) {
		t.Fatalf("a forged list was used: %v", err)
	}
	// The same body signed by Preen's key loads, with its version.
	good, _ := EncodeRaw(h, []byte(goodBlocklist), f.priv)
	if err := os.WriteFile(p, good, 0o644); err != nil {
		t.Fatal(err)
	}
	b, v, err := loadBlocklist(Places{BuiltIn: p}, kind, "dev", f.pub)
	if err != nil || v != 7 || b.Name != "Test trackers" || len(b.Domains) != 2 {
		t.Fatalf("%+v %d %v", b, v, err)
	}
	// A trackers file is not a malware list.
	if _, _, err := loadBlocklist(Places{BuiltIn: p}, BlocklistMalwareKind, "dev", f.pub); err == nil {
		t.Fatal("a trackers file loaded as the malware list")
	}
	// The public entry point uses the trusted key, which did not sign it.
	if _, _, err := LoadBlocklist(Places{BuiltIn: p}, kind, "dev"); err == nil {
		t.Fatal("LoadBlocklist took a file the trusted key did not sign")
	}
}
