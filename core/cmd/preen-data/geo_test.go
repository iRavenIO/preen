package main

import (
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/geo"
)

// avgcSource is a small AVGC table: place 1 is US San Francisco and holds
// 8.0.0.0/8.
func avgcSource() []byte {
	pool := []byte{0, 2, 'C', 'A', 13}
	pool = append(pool, "San Francisco"...)
	b := []byte("AVGC\x01" + "2026-12 ")
	for _, v := range []uint32{2, uint32(len(pool)), 3, 1} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 'Z', 'Z', 0, 0, 0, 0, 0, 0, 0, 0, 0x80, 0, 0, 0, 0x80, 0, 0, 0)
	b = append(b, 'U', 'S', 0, 0, 0, 1, 0, 0, 0, 4)
	b = binary.BigEndian.AppendUint32(b, 377749)
	lon := int32(-1224194)
	b = binary.BigEndian.AppendUint32(b, uint32(lon))
	b = append(b, pool...)
	for _, v := range []uint32{0, 0x08000000, 0x09000000, 0, 1, 0} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = binary.BigEndian.AppendUint64(b, 0)
	return binary.BigEndian.AppendUint32(b, 0)
}

const shapesSource = `{"type":"FeatureCollection","features":[{"properties":{"ISO_A2_EH":"SE"},
 "geometry":{"type":"Polygon","coordinates":[[[11,55],[11,60],[24,69],[24,55],[11,55]]]}}]}`

func TestBuildGeoCityAndShapes(t *testing.T) {
	e := newEnv(t)
	for kind, src := range map[string][]byte{"geocity": avgcSource(), "geoshapes": []byte(shapesSource)} {
		in := e.bytesFile(kind+".src", src)
		out := filepath.Join(e.dir, "o", kind+".pdat")
		code, stdout, stderr := e.run(e.seed, "build", "--kind", kind, "--version", "3", "--min-preen", "0.3.0", "--source", in, "--out", out)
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
		spec, _ := datafile.SpecOf(kind)
		decode := datafile.DecodeRaw
		if kind == "geocity" {
			decode = datafile.DecodePlain
		}
		h, body, err := decode(raw, kind, e.pub, "v0.3.0")
		if err != nil || h.Version != 3 || spec.Raw(body) != nil {
			t.Fatalf("%s: %+v %v", kind, h, err)
		}
		if kind == "geocity" {
			c, _ := geo.ParseCity(body)
			if n := c.Count(); n != 2 {
				t.Errorf("cities = %d", n)
			}
		}
		if code, so, se := e.run("", "verify", out, "--kind", kind); code != 0 || !strings.Contains(so, "version: 3") {
			t.Fatalf("verify %s: %d %q %q", kind, code, so, se)
		}
	}
	// A damaged source is never signed.
	bad := avgcSource()
	bad[len(bad)-1] = 9 // an IPv6 place that does not exist
	in := e.bytesFile("bad.src", bad)
	if code, _, _ := e.run(e.seed, "build", "--kind", "geocity", "--version", "3", "--min-preen", "0.3.0", "--source", in, "--out", filepath.Join(e.dir, "o", "bad.pdat")); code == 0 {
		t.Error("a damaged AVGC source was signed")
	}
}
