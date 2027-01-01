package plistcf

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

func TestReads(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	good := map[string]string{
		"xml":       `<?xml version="1.0"?><plist version="1.0"><dict><key>a</key><string>b</string></dict></plist>`,
		"openstep":  `{ a = b; c = (d, e); }`,
		"uint64":    `<plist version="1.0"><integer>18446744073709551615</integer></plist>`,
		"comment":   `<plist version="1.0"><!-- a -- b --><string>x</string></plist>`,
		"xml 1.1":   `<?xml version="1.1"?><plist version="1.0"><string>x</string></plist>`,
		"empty dic": `<plist version="1.0"><dict/></plist>`,
	}
	for name, s := range good {
		if ok, err := Reads([]byte(s)); err != nil || !ok {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
	for name, s := range map[string]string{"junk": "<plist><dict>", "empty": ""} {
		if ok, err := Reads([]byte(s)); err != nil || ok {
			t.Errorf("%s: %v %v, want refused", name, ok, err)
		}
	}
	if _, err := Reads(make([]byte, MaxInput+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if MaxInput != 4<<20 {
		t.Errorf("the CoreFoundation limit is %d, want 4 MiB", MaxInput)
	}
}

// A very deep list comes from a stranger's file. macOS refuses it with an error;
// one that ended the process here would end this test.
func TestReadsRefusesAVeryDeepList(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	const deep = 100_000
	open := `<?xml version="1.0"?><plist version="1.0">` + strings.Repeat("<array>", deep)
	for name, s := range map[string]string{
		"open":   open,
		"closed": open + strings.Repeat("</array>", deep) + "</plist>",
	} {
		if ok, err := Reads([]byte(s)); err != nil || ok {
			t.Errorf("%s: %v %v, want refused", name, ok, err)
		}
	}
}
