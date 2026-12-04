//go:build preentest

package scan

import (
	"crypto/sha1"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/protect/rules"
)

const tagged = true

// xpMarker is the text the test XProtect rule looks for.
const xpMarker = "xp-test-marker"

// xpDir makes a folder with one XProtect rule: a program that holds xpMarker.
func xpDir(t *testing.T) string {
	t.Helper()
	me := uint32(os.Getuid())
	t.Cleanup(rules.SetOwnerCheckForTest(func(uid uint32) bool { return uid == me || uid == 0 }))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hexm := ""
	for _, c := range []byte(xpMarker) {
		hexm += string("0123456789ABCDEF"[c>>4]) + string("0123456789ABCDEF"[c&15])
	}
	doc := `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><array>` +
		`<dict><key>Description</key><string>OSX.TestSample</string><key>LaunchServices</key><dict><key>LSItemContentType</key><string>x</string></dict>` +
		`<key>Matches</key><array><dict><key>MatchFile</key><dict><key>NSURLTypeIdentifierKey</key><string>public.unix-executable</string></dict>` +
		`<key>MatchType</key><string>Match</string><key>Pattern</key><string>` + hexm + `</string></dict></array></dict></array></plist>`
	if err := os.WriteFile(filepath.Join(dir, "XProtect.plist"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// An XProtect Identity entry is a SHA-1 of the file.
func TestXProtectSHA1IdentityMatches(t *testing.T) {
	x := newFx(t)
	data := macho("sha1-sample")
	x.put(testHome+"/Downloads/s1", data, 0o755)
	x.put(testHome+"/Downloads/s2", macho("other"), 0o755)
	h := sha1.Sum(data)
	id := base64.StdEncoding.EncodeToString(h[:])
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	doc := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><array><dict><key>Description</key><string>OSX.SHA1Test</string>` +
		`<key>LaunchServices</key><dict><key>LSItemContentType</key><string>x</string></dict><key>Matches</key><array><dict>` +
		`<key>Identity</key><data>` + id + `</data><key>MatchFile</key><dict><key>NSURLTypeIdentifierKey</key><string>public.unix-executable</string></dict>` +
		`<key>MatchType</key><string>Match</string></dict></array></dict></array></plist>`
	if err := os.WriteFile(filepath.Join(dir, "XProtect.plist"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	me := uint32(os.Getuid())
	t.Cleanup(rules.SetOwnerCheckForTest(func(uid uint32) bool { return uid == me || uid == 0 }))
	o := x.opts()
	o.XProtectDir = dir
	r := x.scan(o)
	if r.XProtectRules != 1 || len(r.Findings) != 1 || r.Findings[0].Path != testHome+"/Downloads/s1" || r.Findings[0].Source != SourceXProtect {
		t.Fatalf("xprules %d findings %+v notes %v", r.XProtectRules, r.Findings, r.Notes)
	}
}
