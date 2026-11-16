package pkgdir

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

type names map[string]bool

func (n names) IsPackageName(s string) bool    { return n["pkg:"+s] }
func (n names) IsAppLibraryName(s string) bool { return n["lib:"+s] }
func (n names) IsVMName(s string) bool         { return n["vm:"+s] }

func stub(t *testing.T, bit func(string) bool, sys func(string) bool) {
	pb, ps := HasBit, SystemSays
	HasBit, SystemSays = bit, sys
	t.Cleanup(func() { HasBit, SystemSays = pb, ps })
}

func no(string) bool { return false }

func TestIsByNameBitOrSystem(t *testing.T) {
	n := names{"pkg:a.pages": true, "lib:b.photoslibrary": true, "vm:c.pvm": true}
	stub(t, func(p string) bool { return p == "/h/bit" }, func(p string) bool { return p == "/h/doc.scriv" })
	for _, c := range []struct {
		name, path string
		want       bool
	}{
		{"a.pages", "/h/a.pages", true},
		{"b.photoslibrary", "", true},
		{"c.pvm", "", true},
		{"bit", "/h/bit", true},
		{"doc.scriv", "/h/doc.scriv", true},
		{"plain", "/h/plain", false},
		{"plain", "", false},
		{"other.scriv", "/h/other.scriv", false},
	} {
		if got := Is(n, c.name, c.path); got != c.want {
			t.Errorf("Is(%q, %q) = %v, want %v", c.name, c.path, got, c.want)
		}
	}
}

// The system is asked only about a name that has an ending.
func TestSystemIsAskedOnlyForNamesWithAnEnding(t *testing.T) {
	asked := 0
	stub(t, no, func(string) bool { asked++; return false })
	for _, name := range []string{"Photos", ".hidden", "dot.", "Work"} {
		Is(names{}, name, "/h/"+name)
	}
	if asked != 0 {
		t.Errorf("the system was asked %d times for names with no ending", asked)
	}
	Is(names{}, "x.scriv", "/h/x.scriv")
	if asked != 1 {
		t.Errorf("asked %d times, want 1", asked)
	}
}

func TestBitOf(t *testing.T) {
	b := make([]byte, 32)
	if BitOf(b) || BitOf(nil) || BitOf(b[:9]) {
		t.Error("an empty Finder info has no bit")
	}
	b[8], b[9] = 0x20, 0x00
	if !BitOf(b) {
		t.Error("0x2000 is the package bit")
	}
	b[8], b[9] = 0x40, 0x01
	if BitOf(b) {
		t.Error("other flags are not the bit")
	}
}

// The real read of the bit, on a folder the test makes.
func TestHasBitReadsTheFinderInfoOfARealFolder(t *testing.T) {
	d := t.TempDir()
	plain, pkg := filepath.Join(d, "plain"), filepath.Join(d, "doc")
	for _, p := range []string{plain, pkg} {
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	info := make([]byte, 32)
	info[8] = 0x20
	if err := unix.Setxattr(pkg, "com.apple.FinderInfo", info, 0); err != nil {
		t.Skipf("this file system does not take a Finder info attribute: %v", err)
	}
	if HasBit(plain) || !HasBit(pkg) {
		t.Errorf("plain %v, package %v", HasBit(plain), HasBit(pkg))
	}
	if HasBit(filepath.Join(d, "missing")) {
		t.Error("a missing folder has no bit")
	}
}
