//go:build darwin

package codesig

import (
	"bytes"
	"debug/macho"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The real strict check on a made app, signed ad hoc by the test with the
// system's codesign: a program, one nested program and one resource.
func TestVerifyStrictOnAMadeApp(t *testing.T) {
	program, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Skip(err)
	}
	made := func(t *testing.T) string {
		app := tmp(t) + "/A.app"
		for name, data := range map[string][]byte{
			"Contents/Info.plist": []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key>` +
				`<string>com.example.made</string><key>CFBundleExecutable</key><string>main</string>` +
				`<key>CFBundlePackageType</key><string>APPL</string></dict></plist>`),
			"Contents/MacOS/main":     program,
			"Contents/Helpers/nested": program,
			"Contents/Resources/data": []byte("data"),
		} {
			p := filepath.Join(app, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range []string{filepath.Join(app, "Contents/Helpers/nested"), app} {
			if out, err := exec.Command("/usr/bin/codesign", "-f", "-s", "-", p).CombinedOutput(); err != nil {
				t.Skipf("codesign cannot sign here: %s", out)
			}
		}
		return app
	}
	// flip changes one byte in the middle of the file.
	flip := func(t *testing.T, p string, at int) {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if at < 0 {
			at += len(b)
		}
		b[at] ^= 1
		if err := os.WriteFile(p, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, app string, valid bool) {
		f, err := New().VerifyStrict(t.Context(), app)
		if err != nil {
			t.Fatal(err)
		}
		if f.Valid != valid || valid && f.Kind != AdHoc {
			t.Errorf("%v, want valid %t", f, valid)
		}
	}
	t.Run("as signed", func(t *testing.T) { check(t, made(t), true) })
	t.Run("a resource", func(t *testing.T) {
		app := made(t)
		flip(t, app+"/Contents/Resources/data", 0)
		check(t, app, false)
	})
	t.Run("a nested program", func(t *testing.T) {
		app := made(t)
		// Code of the last architecture: the signature of the outer app and the
		// code directory of the nested one stay as they were.
		b, _ := os.ReadFile(app + "/Contents/Helpers/nested")
		flip(t, app+"/Contents/Helpers/nested", codeByte(t, b))
		check(t, app, false)
	})
	t.Run("a file added", func(t *testing.T) {
		app := made(t)
		if err := os.WriteFile(app+"/Contents/Resources/more", []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		check(t, app, false)
	})
}

// codeByte gives the place of a byte of code in the last part of a universal
// program: a page past its header, far before its signature.
func codeByte(t *testing.T, b []byte) int {
	f, err := macho.NewFatFile(bytes.NewReader(b))
	if err != nil {
		t.Skip("no universal program here:", err)
	}
	a := f.Arches[len(f.Arches)-1]
	text := a.Section("__text")
	if text == nil {
		t.Fatal("no code")
	}
	return int(a.Offset) + int(text.Offset) + 4
}
