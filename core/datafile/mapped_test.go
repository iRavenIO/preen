package datafile

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// geoCityBody is the smallest city table: city 0 and US "A" at 1,2 that
// holds every IPv4 address.
func geoCityBody() []byte {
	b := []byte("PCTY\x01" + "2026-12 ")
	for _, v := range []uint32{2, 3, 1, 1} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 'Z', 'Z', 0, 0, 0, 0, 0x80, 0, 0x80, 0, 0, 0)
	b = append(b, 'U', 'S', 0, 0, 0, 1, 0, 100, 0, 200, 0, 0)
	b = append(b, 0, 1, 'A')
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, 0, 0, 1)
	b = binary.BigEndian.AppendUint64(b, 0)
	return append(b, 0, 0, 0)
}

func geoShapesBody() []byte {
	b := []byte("PGSH\x01")
	b = binary.BigEndian.AppendUint16(b, 1)
	b = append(b, "US"...)
	b = binary.BigEndian.AppendUint16(b, 1)
	b = binary.BigEndian.AppendUint16(b, 3)
	for _, v := range []uint16{0, 0, 100, 0, 0, 100} {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return b
}

func TestGeoCityAndShapesKinds(t *testing.T) {
	f := newFixture(t)
	must := mustFor(t)
	if s, ok := SpecOf(GeoCityKind); !ok || s.Encoding != EncodingPlain {
		t.Fatalf("geocity spec = %+v", s)
	}
	if s, ok := SpecOf(GeoShapesKind); !ok || s.Encoding != EncodingBinary {
		t.Fatalf("geoshapes spec = %+v", s)
	}
	have := map[string]bool{}
	for _, k := range Kinds() {
		have[k] = true
	}
	if !have[GeoCityKind] || !have[GeoShapesKind] {
		t.Errorf("Kinds() = %v", Kinds())
	}
	city, err := EncodePlain(geoHeader(GeoCityKind), geoCityBody(), f.priv)
	if err != nil {
		t.Fatal(err)
	}
	shapes, err := EncodeRaw(geoHeader(GeoShapesKind), geoShapesBody(), f.priv)
	if err != nil {
		t.Fatal(err)
	}
	for kind, raw := range map[string][]byte{GeoCityKind: city, GeoShapesKind: shapes} {
		path := filepath.Join(f.dir, kind+".pdat")
		f.writeRaw(t, path, raw, 0o644)
		spec, _ := SpecOf(kind)
		l, err := load(Places{BuiltIn: path}, kind, "dev", f.pub, spec)
		if err != nil || l.Source != SourceBuiltIn {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	// A plain file is the body as it is; the binary spec refuses it.
	cityPath := filepath.Join(f.dir, GeoCityKind+".pdat")
	if _, err := load(Places{BuiltIn: cityPath}, GeoCityKind, "dev", f.pub, Spec{Encoding: EncodingBinary}); err == nil {
		t.Error("a plain file passed as binary")
	}
	// A damaged table is refused by the kinds' checks, though well signed.
	badCity := geoCityBody()
	badCity[len(badCity)-1] = 9 // city 9 does not exist
	badShapes := geoShapesBody()
	badShapes[len(badShapes)-2] = 0x7f // latitude 327.67
	for kind, raw := range map[string][]byte{
		GeoCityKind:   must(EncodePlain(geoHeader(GeoCityKind), badCity, f.priv)),
		GeoShapesKind: must(EncodeRaw(geoHeader(GeoShapesKind), badShapes, f.priv)),
	} {
		path := filepath.Join(f.dir, "bad-"+kind+".pdat")
		f.writeRaw(t, path, raw, 0o644)
		spec, _ := SpecOf(kind)
		if _, err := load(Places{BuiltIn: path}, kind, "dev", f.pub, spec); err == nil {
			t.Errorf("%s: damaged table accepted", kind)
		}
	}
}

func mustFor(t *testing.T) func([]byte, error) []byte {
	return func(b []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}

func TestLoadMappedChecksSignature(t *testing.T) {
	f := newFixture(t)
	must := mustFor(t)
	body := geoCityBody()
	raw := must(EncodePlain(geoHeader(GeoCityKind), body, f.priv))
	f.writeRaw(t, f.built, raw, 0o644)

	l, closeMap, err := loadMapped(Places{BuiltIn: f.built}, GeoCityKind, "dev", f.pub)
	if err != nil || string(l.Raw) != string(body) || l.Source != SourceBuiltIn {
		t.Fatalf("good file: %v", err)
	}
	if err := closeMap(); err != nil {
		t.Fatal(err)
	}

	// Every changed byte of the body is refused: the signature covers it.
	for _, at := range []int{len(raw) - 64 - 1, len(raw) - 64 - len(body), len(raw) - 1} {
		bad := append([]byte(nil), raw...)
		bad[at] ^= 1
		f.writeRaw(t, f.built, bad, 0o644)
		if _, _, err := loadMapped(Places{BuiltIn: f.built}, GeoCityKind, "dev", f.pub); !errors.Is(err, ErrNoData) {
			t.Errorf("byte %d changed: err = %v, want no data", at, err)
		}
	}

	// A built-in file that is a link is refused.
	real := filepath.Join(f.dir, "real.pdat")
	f.writeRaw(t, real, raw, 0o644)
	link := filepath.Join(f.dir, "link.pdat")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadMapped(Places{BuiltIn: link}, GeoCityKind, "dev", f.pub); err == nil {
		t.Error("a linked built-in file was mapped")
	}

	// An update file that is a link is refused and named; the built-in wins.
	f.writeRaw(t, f.built, raw, 0o644)
	if err := os.MkdirAll(f.slot, 0o700); err != nil {
		t.Fatal(err)
	}
	newer := geoHeader(GeoCityKind)
	newer.Version = 2
	f.writeRaw(t, filepath.Join(f.dir, "v2.pdat"), must(EncodePlain(newer, body, f.priv)), 0o644)
	if err := os.Symlink(filepath.Join(f.dir, "v2.pdat"), filepath.Join(f.slot, GeoCityKind+".pdat")); err != nil {
		t.Fatal(err)
	}
	l, closeMap, err = loadMapped(f.places(), GeoCityKind, "dev", f.pub)
	if err != nil || l.Source != SourceBuiltIn || l.Ignored != "The update file is in a place that is not safe." {
		t.Errorf("linked update: source %q, ignored %q, err %v", l.Source, l.Ignored, err)
	}
	closeMap()

	// A real newer update file wins.
	os.Remove(filepath.Join(f.slot, GeoCityKind+".pdat"))
	f.writeRaw(t, filepath.Join(f.slot, GeoCityKind+".pdat"), must(EncodePlain(newer, body, f.priv)), 0o644)
	l, closeMap, err = loadMapped(f.places(), GeoCityKind, "dev", f.pub)
	if err != nil || l.Source != SourceUpdate || l.Header.Version != 2 {
		t.Errorf("update: source %q, err %v", l.Source, err)
	}
	closeMap()

	// A kind that is not stored plain is not mapped.
	if _, _, err := loadMapped(f.places(), GeoIPKind, "dev", f.pub); err == nil {
		t.Error("geoip was mapped")
	}
}

func TestMayMap(t *testing.T) {
	for _, c := range []struct {
		name string
		uid  uint32
		mode uint32
		euid int
		want bool
	}{
		{"root file, root process", 0, 0o644, 0, true},
		{"root file, person's process", 0, 0o644, 501, true},
		{"own file, person's process", 501, 0o644, 501, true},
		{"person's file, root process", 501, 0o644, 0, false},
		{"someone else's file", 502, 0o644, 501, false},
		{"root file, group may write", 0, 0o664, 0, false},
		{"root file, others may write", 0, 0o646, 0, false},
		{"own file, others may write", 501, 0o646, 501, false},
	} {
		if got := mayMap(c.uid, c.mode, c.euid); got != c.want {
			t.Errorf("%s: mayMap = %v, want %v", c.name, got, c.want)
		}
	}
}

// A root process does not map a file that a person owns: it uses a copy, so
// the file cut short afterwards changes nothing and stops nothing.
func TestLoadMappedAsRootCopiesAPersonsFile(t *testing.T) {
	f := newFixture(t)
	body := geoCityBody()
	raw := mustFor(t)(EncodePlain(geoHeader(GeoCityKind), body, f.priv))
	f.writeRaw(t, f.built, raw, 0o644)
	old := geteuid
	geteuid = func() int { return 0 }
	defer func() { geteuid = old }()

	l, closeMap, err := loadMapped(Places{BuiltIn: f.built}, GeoCityKind, "dev", f.pub)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(f.built, 0); err != nil {
		t.Fatal(err)
	}
	if string(l.Raw) != string(body) {
		t.Error("the body changed with the file")
	}
	if err := closeMap(); err != nil {
		t.Fatal(err)
	}
}

// The city table is parsed once, by the content check; a file that fails the
// check still gives no table.
func TestLoadCitiesGivesTheCheckedTable(t *testing.T) {
	f := newFixture(t)
	must := mustFor(t)
	f.writeRaw(t, f.built, must(EncodePlain(geoHeader(GeoCityKind), geoCityBody(), f.priv)), 0o644)
	c, closeMap, err := loadCities(Places{BuiltIn: f.built}, "dev", f.pub)
	if err != nil || c == nil {
		t.Fatalf("good file: %v %v", c, err)
	}
	closeMap()
	f.writeRaw(t, f.built, must(EncodePlain(geoHeader(GeoCityKind), []byte("AVGC not a table"), f.priv)), 0o644)
	if c, _, err := loadCities(Places{BuiltIn: f.built}, "dev", f.pub); c != nil || !errors.Is(err, ErrNoData) {
		t.Errorf("a bad table: %v %v", c, err)
	}
}
