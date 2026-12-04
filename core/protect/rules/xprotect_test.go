package rules

import (
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func xent(desc, matches string) string {
	return "<dict><key>Description</key><string>" + desc + "</string><key>LaunchServices</key><dict><key>LSItemContentType</key><string>x</string></dict><key>Matches</key><array>" + matches + "</array></dict>"
}

func leaf(typ, extra string) string {
	tf := ""
	if typ != "" {
		tf = "<key>NSURLTypeIdentifierKey</key><string>" + typ + "</string>"
	}
	return "<dict><key>MatchFile</key><dict>" + tf + "</dict><key>MatchType</key><string>Match</string>" + extra + "</dict>"
}

func pat(h string) string { return "<key>Pattern</key><string>" + h + "</string>" }

func plistDoc(body string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0">` + body + `</plist>`)
}

func TestXProtectPlist(t *testing.T) {
	data := []byte("\xcf\xfa\xed\xfe....secret-marker....tail")
	sh := sha1.Sum(data)
	idB64 := base64.StdEncoding.EncodeToString(sh[:])
	hexOf := func(s string) string { return strings.ToUpper(fmt.Sprintf("%x", s)) }
	body := "<array>" +
		xent("OSX.Match", leaf("public.unix-executable", pat(hexOf("secret-marker")))) +
		xent("OSX.Any", `<dict><key>MatchType</key><string>MatchAny</string><key>Matches</key><array>`+
			leaf("public.unix-executable", pat(hexOf("nope-nope")))+leaf("public.unix-executable", pat(hexOf("tail")))+`</array></dict>`) +
		xent("OSX.AnyNone", `<dict><key>MatchType</key><string>MatchAny</string><key>Matches</key><array>`+
			leaf("public.unix-executable", pat(hexOf("nope-nope")))+leaf("public.unix-executable", pat(hexOf("nope2")))+`</array></dict>`) +
		xent("OSX.All", `<dict><key>MatchType</key><string>MatchAll</string><key>Matches</key><array>`+
			leaf("public.unix-executable", pat(hexOf("secret")))+leaf("public.data", pat(hexOf("tail")))+`</array></dict>`) +
		xent("OSX.AllFail", `<dict><key>MatchType</key><string>MatchAll</string><key>Matches</key><array>`+
			leaf("public.unix-executable", pat(hexOf("secret")))+leaf("public.data", pat(hexOf("absent")))+`</array></dict>`) +
		xent("OSX.Identity", leaf("public.unix-executable", "<key>Identity</key><data>"+idB64+"</data>")) +
		xent("OSX.IdentityOther", leaf("public.unix-executable", "<key>Identity</key><data>"+base64.StdEncoding.EncodeToString(append(make([]byte, 19), 1))+"</data>")) +
		xent("OSX.Name", leaf("public.unix-executable", "<key>NSURLNameKey</key><string/>")) +
		xent("OSX.Wild", leaf("public.unix-executable", pat("736563726574??6D61726B6572"))) +
		xent("OSX.Star", leaf("public.unix-executable", pat("736563726574*7461696C"))) +
		xent("OSX.Unknown", leaf("com.apple.installer-package-archive", pat(hexOf("secret")))) +
		"</array>"
	// NSURLNameKey and NSURLFileSizeKey sit inside MatchFile, so build them by hand
	body = strings.Replace(body, xent("OSX.Name", leaf("public.unix-executable", "<key>NSURLNameKey</key><string/>")),
		xent("OSX.Name", `<dict><key>MatchFile</key><dict><key>NSURLNameKey</key><string>dropper.bin</string></dict><key>MatchType</key><string>Match</string>`+pat(hexOf("tail"))+`</dict>`)+
			xent("OSX.Size", fmt.Sprintf(`<dict><key>MatchFile</key><dict><key>NSURLFileSizeKey</key><integer>%d</integer></dict><key>MatchType</key><string>Match</string>%s</dict>`, len(data), pat(hexOf("tail"))))+
			xent("OSX.SizeOff", fmt.Sprintf(`<dict><key>MatchFile</key><dict><key>NSURLFileSizeKey</key><integer>%d</integer></dict><key>MatchType</key><string>Match</string>%s</dict>`, len(data)+1, pat(hexOf("tail")))), 1)
	set, st, err := FromXProtectPlist(plistDoc(body))
	if err != nil {
		t.Fatal(err)
	}
	if st.Skipped != 1 || st.Reasons["type identifier com.apple.installer-package-archive"] != 1 || st.Loaded+st.Skipped != st.Rules {
		t.Errorf("stats: %+v", st)
	}
	f := Facts{Size: int64(len(data)), Head: data, SHA1: sh, Path: "/tmp/dropper.bin"}
	want := "xprotect-plist:OSX.Match,xprotect-plist:OSX.Any,xprotect-plist:OSX.All,xprotect-plist:OSX.Identity,xprotect-plist:OSX.Name,xprotect-plist:OSX.Size,xprotect-plist:OSX.Wild,xprotect-plist:OSX.Star"
	got := ids(set.MatchFile(f))
	for _, w := range strings.Split(want, ",") {
		if !strings.Contains(got+",", w+",") {
			t.Errorf("missing %s in %s", w, got)
		}
	}
	for _, no := range []string{"AnyNone", "AllFail", "IdentityOther", "SizeOff", "Unknown"} {
		if strings.Contains(got, no) {
			t.Errorf("%s must not match: %s", no, got)
		}
	}
	m := set.MatchFile(f)[0]
	if m.Severity != Malware || m.Source != SourceXProtect || !strings.HasPrefix(m.Family, "OSX.") {
		t.Errorf("fields: %+v", m)
	}
	// other file: wrong name, no SHA-1, not Mach-O
	g := ids(set.MatchFile(Facts{Size: int64(len(data)), Head: data, Path: "/tmp/other.bin"}))
	if strings.Contains(g, "OSX.Name") || strings.Contains(g, "OSX.Identity,") {
		t.Errorf("name or identity matched wrongly: %s", g)
	}
	text := []byte("plain text secret-marker tail")
	if g := ids(set.MatchFile(Facts{Size: int64(len(text)), Head: text, Path: "/tmp/dropper.bin"})); strings.Contains(g, "OSX.Match") {
		t.Errorf("executable rule matched a text file: %s", g)
	}
	script := []byte("#!/bin/sh\nsecret-marker")
	if g := ids(set.MatchFile(Facts{Size: int64(len(script)), Head: script})); !strings.Contains(g, "OSX.Match") {
		t.Errorf("script with a #! line not matched: %s", g)
	}
}

func TestXProtectPlistOSAAndBadInput(t *testing.T) {
	body := "<array>" + xent("OSA.x", leaf("com.apple.applescript.script", pat("4142"))) + "</array>"
	set, _, err := FromXProtectPlist(plistDoc(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(set.MatchFile(Facts{Head: []byte("FasdUAS..AB")})) != 1 {
		t.Error("compiled AppleScript not matched")
	}
	if len(set.MatchFile(Facts{Head: []byte("xxFasdUAS..AB")})) != 0 {
		t.Error("magic must be at the start")
	}
	if _, _, err := FromXProtectPlist([]byte("bplist00\x00")); !errors.Is(err, ErrBinaryPlist) {
		t.Errorf("binary plist: %v", err)
	}
	for _, bad := range []string{"", "<plist><dict></dict></plist>", "<plist><array><dict><key>a</key></array></plist>", "garbage"} {
		if _, _, err := FromXProtectPlist([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	deep := strings.Repeat("<array>", 200) + strings.Repeat("</array>", 200)
	if _, _, err := FromXProtectPlist(plistDoc(deep)); err == nil {
		t.Error("deep nesting accepted")
	}
	// an entry with no content condition would match every file: refused
	set, st, _ := FromXProtectPlist(plistDoc("<array>" + xent("OSX.Empty", leaf("public.data", "")) + "</array>"))
	if st.Skipped != 1 || len(set.MatchFile(Facts{Head: []byte("x")})) != 0 {
		t.Errorf("empty entry: %+v", st)
	}
}

func TestXProtectMeta(t *testing.T) {
	doc := plistDoc(`<dict><key>ExtensionBlacklist</key><dict><key>Extensions</key><array>
	<dict><key>CFBundleIdentifier</key><string>com.bad.safari</string><key>Developer Identifier</key><string>6ERPEMNB65</string></dict>
	<dict><key>CFBundleIdentifier</key><string>com.noteam.safari</string></dict>
	</array></dict><key>PlugInBlacklist</key><dict><key>x</key><dict/></dict></dict>`)
	set, st, err := FromXProtectMeta(doc)
	if err != nil {
		t.Fatal(err)
	}
	if st.Loaded != 1 || st.Skipped != 2 {
		t.Errorf("stats %+v", st)
	}
	if got := set.MatchName("com.bad.safari", "6ERPEMNB65"); len(got) != 1 || got[0].Severity != Adware || got[0].Desc != "Safari extension that Apple blocks." || got[0].Family != "com.bad.safari" {
		t.Errorf("match: %+v", got)
	}
	if got := set.MatchName("com.bad.safari", "OTHERTEAM1"); len(got) != 0 {
		t.Errorf("wrong team matched: %+v", got)
	}
	if got := set.MatchName("com.bad.safari", ""); len(got) != 0 {
		t.Errorf("no team matched: %+v", got)
	}
	if got := set.MatchName("com.noteam.safari", ""); len(got) != 0 {
		t.Errorf("entry without team loaded: %+v", got)
	}
	if got := set.MatchFile(Facts{BundleID: "com.bad.safari", TeamID: "6ERPEMNB65"}); len(got) != 1 {
		t.Errorf("MatchFile by bundle id and team: %+v", got)
	}
	if got := set.MatchFile(Facts{BundleID: "com.bad.safari"}); len(got) != 0 {
		t.Errorf("MatchFile without team: %+v", got)
	}
	if !set.NeedsSignature() || !Merge(nil, set).NeedsSignature() {
		t.Error("a name rule that needs a Team ID must ask for signatures, also after Merge")
	}
}

func TestNeedsSignature(t *testing.T) {
	var none *Set
	if none.NeedsSignature() || Merge().NeedsSignature() {
		t.Error("an empty set needs no signature")
	}
	hash := strings.Repeat("ab", 32)
	for _, c := range []struct {
		e    PreenEntry
		want bool
	}{
		{PreenEntry{ID: "h", Family: "F", Severity: "malware", Desc: "d", Hash: hash}, false},
		{PreenEntry{ID: "n", Family: "F", Severity: "malware", Desc: "d", Name: "com.bad.x"}, false},
		{PreenEntry{ID: "t", Family: "F", Severity: "malware", Desc: "d", Team: "TEAMID1234"}, true},
		{PreenEntry{ID: "c", Family: "F", Severity: "malware", Desc: "d", CDHash: strings.Repeat("0f", 20)}, true},
	} {
		s, err := FromPreen([]PreenEntry{c.e})
		if err != nil {
			t.Fatal(c.e.ID, err)
		}
		if got := s.NeedsSignature(); got != c.want {
			t.Errorf("%s: NeedsSignature %v, want %v", c.e.ID, got, c.want)
		}
	}
}
