//go:build preentest

package datafile

import (
	"strings"
	"testing"
)

// maxInflated can be lowered only in a test build.
func TestInflatedOverCap(t *testing.T) {
	pub, priv := testKey(t)
	// A few KiB of gzip that unpack to 8 MiB of lines.
	line := `"` + strings.Repeat("a", 1000) + `"` + "\n"
	raw := rawFile(hjson(8000), gz(strings.Repeat(line, 8000)), priv)
	if len(raw) > 64<<10 {
		t.Fatalf("test file is %d bytes", len(raw))
	}
	if _, _, err := Decode(raw, "malware", pub, "dev"); err != nil {
		t.Fatal(err)
	}
	old := maxInflated
	maxInflated = 1 << 20
	defer func() { maxInflated = old }()
	_, _, err := Decode(raw, "malware", pub, "dev")
	wantKind(t, err, ErrTooLarge)
}

func TestBinaryInflatedOverCap(t *testing.T) {
	pub, priv := testKey(t)
	bh := `{"kind":"geoip","version":1,"created":"2026-12-03T10:00:00Z","min_preen":"0.3.0","count":3,"encoding":"binary"}`
	old := maxInflated
	maxInflated = 2
	defer func() { maxInflated = old }()
	_, _, err := DecodeRaw(rawFile(bh, gz("abc"), priv), "geoip", pub, "dev")
	wantKind(t, err, ErrTooLarge)
}
