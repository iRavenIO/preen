package apps

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/fsx"
)

const testPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.example.t</string>
<key>CFBundleName</key><string>T</string>
<key>CFBundleDisplayName</key><string>Tee</string>
</dict></plist>
`

func put(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// openBundle opens a folder of a test as a handle, the way the index does.
func openBundle(t *testing.T, p string) *fsx.Dir {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	d, err := fsx.OpenRoot(real)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func oneKey(key, value string) string {
	return `<?xml version="1.0"?><plist version="1.0"><dict><key>` + key + `</key>` + value + `</dict></plist>`
}

// ReadInfo works on a bundle handle in every layout, and tells "no plist"
// from "a plist that cannot be used".
func TestReadInfoLayouts(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "A", "Contents", "Info.plist"), testPlist)
	put(t, filepath.Join(dir, "B", "Info.plist"), testPlist)
	put(t, filepath.Join(dir, "C", "Resources", "Info.plist"), testPlist)
	put(t, filepath.Join(dir, "D", "Versions", "A", "Resources", "Info.plist"), testPlist)
	if err := os.Symlink("A", filepath.Join(dir, "D", "Versions", "Current")); err != nil {
		t.Fatal(err)
	}
	// An old-style plist is read as well.
	put(t, filepath.Join(dir, "E", "Contents", "Info.plist"), `{ CFBundleIdentifier = "com.example.t"; CFBundleName = T; CFBundleDisplayName = Tee; }`)
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		got, err := ReadInfo(openBundle(t, filepath.Join(dir, n)))
		if err != nil || got != (Info{ID: "com.example.t", Name: "T", Display: "Tee"}) {
			t.Errorf("%s: %+v %v", n, got, err)
		}
		if id, err := ReadID(openBundle(t, filepath.Join(dir, n))); err != nil || id != "com.example.t" {
			t.Errorf("%s: ReadID = %q, %v", n, id, err)
		}
	}
}

func TestReadInfoNoPlist(t *testing.T) {
	dir := t.TempDir()
	mkdir0(t, filepath.Join(dir, "Empty"))
	mkdir0(t, filepath.Join(dir, "Bare", "Contents", "MacOS"))
	mkdir0(t, filepath.Join(dir, "V", "Versions", "A", "Resources"))
	for _, n := range []string{"Empty", "Bare", "V"} {
		if _, err := ReadInfo(openBundle(t, filepath.Join(dir, n))); !errors.Is(err, ErrNoPlist) {
			t.Errorf("%s: err = %v, want ErrNoPlist", n, err)
		}
	}
}

func mkdir0(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

// A plist that exists and cannot be used is an error, never "no plist".
func TestReadInfoUnusablePlist(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]func(p string){
		"garbage": func(p string) { put(t, filepath.Join(p, "Contents", "Info.plist"), "not a plist") },
		"empty":   func(p string) { put(t, filepath.Join(p, "Contents", "Info.plist"), "") },
		"array": func(p string) {
			put(t, filepath.Join(p, "Contents", "Info.plist"), `<?xml version="1.0"?><plist version="1.0"><array/></plist>`)
		},
		"integer id": func(p string) {
			put(t, filepath.Join(p, "Contents", "Info.plist"), oneKey("CFBundleIdentifier", "<integer>5</integer>"))
		},
		"array id": func(p string) {
			put(t, filepath.Join(p, "Contents", "Info.plist"), oneKey("CFBundleIdentifier", "<array/>"))
		},
		"NUL in id": func(p string) {
			put(t, filepath.Join(p, "Contents", "Info.plist"), `{ CFBundleIdentifier = "com.foo\U0000bar"; }`)
		},
		"too large": func(p string) {
			put(t, filepath.Join(p, "Contents", "Info.plist"), testPlist+strings.Repeat(" ", maxPlist))
		},
		"flat garbage": func(p string) { put(t, filepath.Join(p, "Info.plist"), "x") },
		"unreadable": func(p string) {
			f := filepath.Join(p, "Contents", "Info.plist")
			put(t, f, testPlist)
			os.Chmod(f, 0)
			t.Cleanup(func() { os.Chmod(f, 0o644) })
		},
		"plist is a link": func(p string) {
			put(t, filepath.Join(p, "..", "real.plist"), testPlist)
			mkdir0(t, filepath.Join(p, "Contents"))
			if err := os.Symlink(filepath.Join(p, "..", "real.plist"), filepath.Join(p, "Contents", "Info.plist")); err != nil {
				t.Fatal(err)
			}
		},
		"flat plist is a link": func(p string) {
			put(t, filepath.Join(p, "..", "real2.plist"), testPlist)
			mkdir0(t, p)
			if err := os.Symlink(filepath.Join(p, "..", "real2.plist"), filepath.Join(p, "Info.plist")); err != nil {
				t.Fatal(err)
			}
		},
		"Contents is a link": func(p string) {
			put(t, filepath.Join(p, "..", "realContents", "Info.plist"), testPlist)
			mkdir0(t, p)
			if err := os.Symlink(filepath.Join(p, "..", "realContents"), filepath.Join(p, "Contents")); err != nil {
				t.Fatal(err)
			}
		},
		"plist is a folder": func(p string) { mkdir0(t, filepath.Join(p, "Contents", "Info.plist")) },
	}
	if os.Getuid() == 0 {
		delete(cases, "unreadable")
	}
	for name, mk := range cases {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "_"))
		mk(p)
		_, err := ReadInfo(openBundle(t, p))
		if err == nil || errors.Is(err, ErrNoPlist) {
			t.Errorf("%s: err = %v, want a failure that is not ErrNoPlist", name, err)
		}
	}
}

// A dictionary without the id key is read fine: the bundle has no id.
func TestReadInfoWithoutIDKey(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "A", "Contents", "Info.plist"), oneKey("Other", "<string>x</string>"))
	got, err := ReadInfo(openBundle(t, filepath.Join(dir, "A")))
	if err != nil || got.ID != "" {
		t.Errorf("%+v %v", got, err)
	}
}

// A changed plist is seen at once: nothing is cached between two reads.
func TestReadInfoIsNotCached(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "A", "Contents", "Info.plist"), testPlist)
	h := openBundle(t, filepath.Join(dir, "A"))
	if id, _ := ReadID(h); id != "com.example.t" {
		t.Fatalf("first: %q", id)
	}
	put(t, filepath.Join(dir, "A", "Contents", "Info.plist"), oneKey("CFBundleIdentifier", "<string>com.example.new</string>"))
	if id, _ := ReadID(h); id != "com.example.new" {
		t.Errorf("second: %q", id)
	}
}

// A framework's Resources is a link to Versions/Current/Resources: it is not
// followed, and not a failure. The id comes from the real version folder.
func TestReadInfoFrameworkWithResourcesLink(t *testing.T) {
	dir := t.TempDir()
	fw := filepath.Join(dir, "F.framework")
	put(t, filepath.Join(fw, "Versions", "A", "Resources", "Info.plist"), testPlist)
	for link, target := range map[string]string{
		"Versions/Current": "A",
		"Resources":        "Versions/Current/Resources",
	} {
		if err := os.Symlink(target, filepath.Join(fw, link)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ReadInfo(openBundle(t, fw))
	if err != nil || got.ID != "com.example.t" {
		t.Errorf("%+v %v", got, err)
	}
	// With nothing behind the links there is simply no plist.
	fw2 := filepath.Join(dir, "G.framework")
	mkdir0(t, filepath.Join(fw2, "Versions", "A"))
	if err := os.Symlink("Versions/Current/Resources", filepath.Join(fw2, "Resources")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadInfo(openBundle(t, fw2)); !errors.Is(err, ErrNoPlist) {
		t.Errorf("err = %v", err)
	}
}
