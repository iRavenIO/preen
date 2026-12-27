package datafile

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func geoIPBody() []byte {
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

func geoMapBody() []byte {
	b := []byte("AVGM\x01")
	b = binary.BigEndian.AppendUint16(b, 1)
	b = append(b, "US"...)
	b = append(b, 3)
	b = append(b, "USA"...)
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint32(b, 0)
	return b
}

func geoHeader(kind string) Header {
	return Header{Kind: kind, Version: 1, Created: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), MinPreen: "0.1.0"}
}

func TestGeoKindsLoad(t *testing.T) {
	f := newFixture(t)
	for kind, body := range map[string][]byte{GeoIPKind: geoIPBody(), GeoMapKind: geoMapBody()} {
		spec, ok := SpecOf(kind)
		if !ok || spec.Encoding != EncodingBinary {
			t.Fatalf("%s: spec %+v", kind, spec)
		}
		raw, err := EncodeRaw(geoHeader(kind), body, f.priv)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.dir, kind+".pdat"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		p := Places{BuiltIn: filepath.Join(f.dir, kind+".pdat")}
		l, err := load(p, kind, "dev", f.pub, spec)
		if err != nil || string(l.Raw) != string(body) || l.Source != SourceBuiltIn {
			t.Fatalf("%s: %v", kind, err)
		}
	}
}

func TestGeoKindsRefuseWrongEncoding(t *testing.T) {
	f := newFixture(t)
	// A jsonl file under the geoip kind is refused by the binary spec.
	raw, err := Encode(Header{Kind: GeoIPKind, Version: 1, Created: time.Now().UTC(), MinPreen: "0.1.0", Count: 0}, nil, f.priv)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(f.dir, "geoip.pdat")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(Places{BuiltIn: p}, GeoIPKind, "dev", f.pub, GeoIPSpec); err == nil {
		t.Fatal("a jsonl file was loaded as geoip")
	}
	// A binary file read as jsonl (the malware way) is refused too.
	raw, _ = EncodeRaw(geoHeader(GeoIPKind), geoIPBody(), f.priv)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(Places{BuiltIn: p}, GeoIPKind, "dev", f.pub, MalwareSpec); err == nil {
		t.Fatal("a binary file was loaded as jsonl")
	}
}

func TestGeoKindsRefuseDamagedBody(t *testing.T) {
	f := newFixture(t)
	for kind, body := range map[string][]byte{GeoIPKind: geoIPBody(), GeoMapKind: geoMapBody()} {
		spec, _ := SpecOf(kind)
		raw, err := EncodeRaw(geoHeader(kind), body[:len(body)-1], f.priv)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(f.dir, kind+"-bad.pdat")
		if err := os.WriteFile(p, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = load(Places{BuiltIn: p}, kind, "dev", f.pub, spec)
		if err == nil {
			t.Fatalf("%s: a damaged body was loaded", kind)
		}
		if !errors.Is(err, ErrNoData) {
			t.Fatalf("%s: want no-data, got %v", kind, err)
		}
		_, err = install(Places{Slot: filepath.Join(f.dir, "slot-"+kind)}, kind, "dev", p, spec, f.pub)
		if !errors.Is(err, ErrBadEntry) {
			t.Fatalf("%s: a damaged body was installed: %v", kind, err)
		}
		okRaw, _ := EncodeRaw(geoHeader(kind), body, f.priv)
		okPath := filepath.Join(f.dir, kind+"-ok.pdat")
		if err := os.WriteFile(okPath, okRaw, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := install(Places{Slot: filepath.Join(f.dir, "slot-"+kind)}, kind, "dev", okPath, spec, f.pub); err != nil {
			t.Fatalf("%s: a good body was not installed: %v", kind, err)
		}
	}
}

func TestSpecOfUnknownKind(t *testing.T) {
	if _, ok := SpecOf("nothing"); ok {
		t.Fatal("unknown kind has a spec")
	}
	if _, err := LoadSpec(Places{}, "nothing", "dev"); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("%v", err)
	}
	if k := Kinds(); len(k) != 14 || k[13] != AgentRulesKind || k[11] != GeoCityKind || k[12] != GeoShapesKind || k[1] != "geoip" || k[2] != "geomap" || k[3] != BlocklistMalwareKind || k[6] != BlocklistTrackersKind || k[10] != "blocklist-fakenews" {
		t.Fatalf("%v", k)
	}
	if _, ok := SpecOf("blocklist-nope"); ok {
		t.Fatal("an unknown blocklist kind has a spec")
	}
	if _, ok := SpecOf(BlocklistKind("phishing")); !ok {
		t.Fatal("blocklist-phishing has no spec")
	}
}

func TestGeoMapFileIsRefusedAsGeoIP(t *testing.T) {
	f := newFixture(t)
	raw, err := EncodeRaw(geoHeader(GeoMapKind), geoMapBody(), f.priv)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(f.dir, "geoip.pdat")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(Places{BuiltIn: p}, GeoIPKind, "dev", f.pub, GeoIPSpec); err == nil {
		t.Fatal("a geomap file was loaded as geoip")
	}
	if _, err := install(Places{Slot: filepath.Join(f.dir, "slot")}, GeoIPKind, "dev", p, GeoIPSpec, f.pub); !errors.Is(err, ErrWrongKind) {
		t.Fatalf("want wrong-kind, got %v", err)
	}
}
