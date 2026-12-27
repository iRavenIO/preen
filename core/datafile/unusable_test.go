package datafile

import (
	"os"
	"path/filepath"
	"testing"
)

// A damaged file is unusable; a missing one only waits.
func TestUnusable(t *testing.T) {
	dir := t.TempDir()
	p := Places{BuiltIn: filepath.Join(dir, "geoip.pdat")}
	if Present(p, GeoIPKind) || Unusable(p, GeoIPKind, "dev") {
		t.Fatal("a missing file is not damaged")
	}
	if err := os.WriteFile(p.BuiltIn, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !Present(p, GeoIPKind) || !Unusable(p, GeoIPKind, "dev") {
		t.Fatal("a junk file is damaged")
	}
}
