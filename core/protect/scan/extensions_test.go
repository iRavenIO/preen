package scan

import (
	"fmt"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/protect/rules"
)

const (
	extID1  = "abcdefghijklmnopabcdefghijklmnop"
	extID2  = "ponmlkjihgfedcbaponmlkjihgfedcba"
	support = testHome + "/Library/Application Support"
)

func nameRule(id string) rules.PreenEntry {
	return rules.PreenEntry{ID: "test.ext." + id, Family: "F", Severity: "adware", Desc: "A test extension.", Name: id}
}

func manifest(name string) []byte {
	return []byte(`{"manifest_version":3,"name":` + name + `,"version":"1.0"}`)
}

func TestChromiumExtensionNameRule(t *testing.T) {
	for _, b := range []struct{ name, rel string }{
		{"Chrome", "Google/Chrome"}, {"Edge", "Microsoft Edge"}, {"Brave", "BraveSoftware/Brave-Browser"},
	} {
		t.Run(b.name, func(t *testing.T) {
			x := newFx(t)
			base := support + "/" + b.rel + "/Profile 1/Extensions/"
			x.put(base+extID1+"/1.0_0/manifest.json", manifest(`"Bad Helper"`), 0o644)
			x.put(base+extID2+"/1.0_0/manifest.json", manifest(`"Fine"`), 0o644)
			r := x.scan(x.opts(nameRule(extID1)))
			f := find(r, base+extID1)
			if f == nil || len(r.Findings) != 1 {
				t.Fatalf("findings = %+v", r.Findings)
			}
			if want := b.name + " extension (Profile 1): Bad Helper"; f.StartedBy != want {
				t.Errorf("started by %q, want %q", f.StartedBy, want)
			}
			if f.Group != GroupAdware || f.RuleID != "test.ext."+extID1 || f.SHA256 == "" {
				t.Errorf("finding = %+v", f)
			}
			if r.Counts.Extensions != 2 {
				t.Errorf("extensions = %d", r.Counts.Extensions)
			}
			if r := x.scan(x.opts()); len(r.Findings) != 0 {
				t.Errorf("no rule, findings = %+v", r.Findings)
			}
		})
	}
}

func TestChromiumTwoProfilesAreTwoFindings(t *testing.T) {
	x := newFx(t)
	for _, p := range []string{"Default", "Profile 2"} {
		x.put(support+"/Google/Chrome/"+p+"/Extensions/"+extID1+"/1.0_0/manifest.json", manifest(`"X"`), 0o644)
	}
	// Any folder that holds an Extensions folder is a profile; one that does not is not.
	x.put(support+"/Google/Chrome/Other/Extensions/"+extID2+"/1.0_0/manifest.json", manifest(`"Y"`), 0o644)
	x.dir(support + "/Google/Chrome/Crashpad/Other/" + extID1)
	r := x.scan(x.opts(nameRule(extID1), nameRule(extID2)))
	if len(r.Findings) != 3 || find(r, support+"/Google/Chrome/Other/Extensions/"+extID2) == nil || !strings.Contains(r.Findings[0].StartedBy+r.Findings[1].StartedBy+r.Findings[2].StartedBy, "(Profile 2)") {
		t.Errorf("findings = %+v", r.Findings)
	}
}

func TestExtensionLinksAreNotFollowed(t *testing.T) {
	chrome := support + "/Google/Chrome"
	hit := []byte(`{"name":"hit"}`)
	cases := map[string]func(x *fx){
		"extensions folder": func(x *fx) {
			x.put("/elsewhere/Extensions/"+extID1+"/1.0_0/manifest.json", hit, 0o644)
			x.dir(chrome + "/Default")
			x.link(chrome+"/Default/Extensions", x.disk("/elsewhere/Extensions"))
		},
		"manifest": func(x *fx) {
			x.put("/elsewhere/manifest.json", hit, 0o644)
			x.dir(chrome + "/Default/Extensions/" + extID1 + "/1.0_0")
			x.link(chrome+"/Default/Extensions/"+extID1+"/1.0_0/manifest.json", x.disk("/elsewhere/manifest.json"))
		},
		"profile": func(x *fx) {
			x.put("/elsewhere/Default/Extensions/"+extID1+"/1.0_0/manifest.json", hit, 0o644)
			x.dir(chrome)
			x.link(chrome+"/Default", x.disk("/elsewhere/Default"))
		},
		"extension folder": func(x *fx) {
			x.put("/elsewhere/ext/1.0_0/manifest.json", hit, 0o644)
			x.dir(chrome + "/Default/Extensions")
			x.link(chrome+"/Default/Extensions/"+extID1, x.disk("/elsewhere/ext"))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			x := newFx(t)
			setup(x)
			// A hash rule on the linked file's content and a name rule on the id:
			// neither may find anything through the link.
			o := x.opts(hashRule("test.link", string(hit)))
			r := x.scan(o)
			for _, f := range r.Findings {
				if strings.Contains(f.Path, "Chrome") || strings.Contains(f.Path, "elsewhere") {
					t.Errorf("finding through a link: %+v", f)
				}
			}
			if !notReadHas(r, "a link, not followed") {
				t.Errorf("the link is not listed: %v", r.NotRead)
			}
			if r.Verdict == VerdictClean {
				t.Error("clean")
			}
		})
	}
}

func TestExtensionManifestOverCapIsNotRead(t *testing.T) {
	x := newFx(t)
	big := make([]byte, MaxExtensionFileBytes+1)
	copy(big, `{"name":"x"}`)
	p := support + "/Google/Chrome/Default/Extensions/" + extID1 + "/1.0_0/manifest.json"
	x.put(p, big, 0o644)
	r := x.scan(x.opts())
	if !notReadHas(r, "manifest.json", "larger than 1 MiB") || r.Verdict == VerdictClean {
		t.Errorf("verdict %s, not read %v", r.Verdict, r.NotRead)
	}
	// Exactly at the cap is read.
	x2 := newFx(t)
	ok := make([]byte, MaxExtensionFileBytes)
	copy(ok, `{"name":"x"}`)
	x2.put(p, ok, 0o644)
	if r := x2.scan(x2.opts()); notReadHas(r, "larger than") {
		t.Errorf("a file at the cap was refused: %v", r.NotRead)
	}
}

func TestExtensionCountsPastTheCapAreListed(t *testing.T) {
	x := newFx(t)
	chrome := support + "/Google/Chrome"
	for i := 1; i <= MaxExtensionProfiles+1; i++ {
		x.dir(fmt.Sprintf("%s/Profile %d/Extensions", chrome, i))
	}
	for i := 0; i <= MaxExtensionsPerProfile; i++ {
		x.dir(fmt.Sprintf("%s/Default/Extensions/%s%s", chrome, "aaaaaaaaaaaaaaaaaaaaaaaaaaaa", fmt.Sprintf("%c%c%c%c", 'a'+i/1000%16, 'a'+i/100%10, 'a'+i/10%10, 'a'+i%10)))
	}
	for i := 0; i <= MaxExtensionVersions; i++ {
		x.dir(fmt.Sprintf("%s/Profile 1/Extensions/%s/%d.0_0", chrome, extID1, i))
	}
	r := x.scan(x.opts())
	for _, want := range []string{"profiles, the rest were not read", "extensions, the rest were not read", "versions, the rest were not read"} {
		if !notReadHas(r, want) {
			t.Errorf("missing %q in %v", want, r.NotRead)
		}
	}
	if r.Verdict == VerdictClean {
		t.Error("clean")
	}
}

func TestMessageKeyNameShowsTheID(t *testing.T) {
	x := newFx(t)
	base := support + "/Google/Chrome/Default/Extensions/"
	x.put(base+extID1+"/1.0_0/manifest.json", manifest(`"__MSG_appName__"`), 0o644)
	x.put(base+extID2+"/1.0_0/manifest.json", manifest(`12`), 0o644)
	r := x.scan(x.opts(nameRule(extID1), nameRule(extID2)))
	a, b := find(r, base+extID1), find(r, base+extID2)
	if a == nil || b == nil {
		t.Fatalf("findings = %+v", r.Findings)
	}
	if a.StartedBy != "Chrome extension (Default): "+extID1 || b.StartedBy != "Chrome extension (Default): "+extID2 {
		t.Errorf("started by %q, %q", a.StartedBy, b.StartedBy)
	}
}

func TestHostileExtensionNamesAreQuoted(t *testing.T) {
	x := newFx(t)
	profile := "Profile \u202e9\x01"
	base := support + "/Google/Chrome/" + profile + "/Extensions/"
	x.put(base+extID1+"/1.0_0/manifest.json", manifest(`"ev\u202eil\u0001 `+strings.Repeat("n", 300)+`"`), 0o644)
	r := x.scan(x.opts(nameRule(extID1)))
	f := find(r, base+extID1)
	if f == nil {
		t.Fatalf("findings = %+v", r.Findings)
	}
	if strings.ContainsAny(f.StartedBy, "\u202e\x01") || !strings.Contains(f.StartedBy, `\u202e`) {
		t.Errorf("not quoted: %q", f.StartedBy)
	}
	if len(f.StartedBy) > 400 {
		t.Errorf("the name was not cut: %d bytes", len(f.StartedBy))
	}
}

func firefoxList(id, name, path string) []byte {
	return []byte(`{"schemaVersion":35,"addons":[{"id":"` + id + `","defaultLocale":{"name":"` + name + `"},"path":"` + path + `"}]}`)
}

func TestFirefoxExtensionHashAndNameRules(t *testing.T) {
	x := newFx(t)
	prof := support + "/Firefox/Profiles/abc.default-release"
	xpi := "PK-bad-xpi-sample"
	x.put(prof+"/extensions/bad@example.org.xpi", []byte(xpi), 0o644)
	x.put(prof+"/extensions.json", firefoxList("bad@example.org", "Bad One", "/anywhere/extensions/bad@example.org.xpi"), 0o644)
	r := x.scan(x.opts(hashRule("test.xpi", xpi)))
	f := find(r, prof+"/extensions/bad@example.org.xpi")
	if f == nil || len(r.Findings) != 1 || f.StartedBy != "Firefox extension (abc.default-release): Bad One" || f.SHA256 != sum([]byte(xpi)) {
		t.Fatalf("findings = %+v", r.Findings)
	}
	// A name rule on the id finds it too, and with no rule nothing is found.
	if r := x.scan(x.opts(nameRule("bad@example.org"))); len(r.Findings) != 1 {
		t.Errorf("name rule: %+v", r.Findings)
	}
	if r := x.scan(x.opts()); len(r.Findings) != 0 || r.Counts.Extensions != 1 {
		t.Errorf("no rule: %+v counts %+v", r.Findings, r.Counts)
	}
	// An id whose file is gone still matches by name.
	x2 := newFx(t)
	x2.put(prof+"/extensions.json", firefoxList("bad@example.org", "Bad One", "/anywhere/extensions/bad@example.org.xpi"), 0o644)
	if r := x2.scan(x2.opts(nameRule("bad@example.org"))); len(r.Findings) != 1 || !r.Findings[0].NoFile || r.Findings[0].Path != "" {
		t.Errorf("gone xpi: %+v", r.Findings)
	}
}

func TestFirefoxLinksAndCaps(t *testing.T) {
	prof := support + "/Firefox/Profiles/p1"
	// extensions.json is a link
	x := newFx(t)
	x.put("/elsewhere/extensions.json", firefoxList("bad@example.org", "B", ""), 0o644)
	x.dir(prof)
	x.link(prof+"/extensions.json", x.disk("/elsewhere/extensions.json"))
	r := x.scan(x.opts(nameRule("bad@example.org")))
	if len(r.Findings) != 0 || !notReadHas(r, "extensions.json", "a link, not followed") {
		t.Errorf("link: findings %+v, not read %v", r.Findings, r.NotRead)
	}
	// the .xpi is a link: its target is not hashed
	x = newFx(t)
	x.put("/elsewhere/a.xpi", []byte("PK-linked"), 0o644)
	x.put(prof+"/extensions.json", firefoxList("a@b.c", "A", "/x/extensions/a@b.c.xpi"), 0o644)
	x.dir(prof + "/extensions")
	x.link(prof+"/extensions/a@b.c.xpi", x.disk("/elsewhere/a.xpi"))
	r = x.scan(x.opts(hashRule("test.xpi", "PK-linked")))
	if len(r.Findings) != 0 || !notReadHas(r, "a@b.c.xpi", "a link, not followed") {
		t.Errorf("xpi link: findings %+v, not read %v", r.Findings, r.NotRead)
	}
	// a profile folder that is a link
	x = newFx(t)
	x.put("/elsewhere/p/extensions.json", firefoxList("bad@example.org", "B", ""), 0o644)
	x.dir(support + "/Firefox/Profiles")
	x.link(prof, x.disk("/elsewhere/p"))
	r = x.scan(x.opts(nameRule("bad@example.org")))
	if len(r.Findings) != 0 || !notReadHas(r, "p1", "a link, not followed") {
		t.Errorf("profile link: findings %+v, not read %v", r.Findings, r.NotRead)
	}
	// over the cap
	x = newFx(t)
	x.put(prof+"/extensions.json", append([]byte(`{"addons":[]}`+strings.Repeat(" ", MaxExtensionFileBytes)), '\n'), 0o644)
	r = x.scan(x.opts())
	if !notReadHas(r, "extensions.json", "larger than 1 MiB") || r.Verdict == VerdictClean {
		t.Errorf("big list: %v", r.NotRead)
	}
	// more extensions than the cap
	x = newFx(t)
	var b strings.Builder
	b.WriteString(`{"addons":[`)
	for i := 0; i <= MaxExtensionsPerProfile; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"e%d@x.y","location":"app-builtin"}`, i)
	}
	b.WriteString(`]}`)
	x.put(prof+"/extensions.json", []byte(b.String()), 0o644)
	r = x.scan(x.opts())
	if !notReadHas(r, "extensions.json", "the rest were not read") || r.Counts.Extensions != MaxExtensionsPerProfile {
		t.Errorf("many: %v counts %d", r.NotRead, r.Counts.Extensions)
	}
}

func appexPlist(point, id, exe string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
		`<key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleExecutable</key><string>` + exe + `</string>` +
		`<key>NSExtension</key><dict><key>NSExtensionPointIdentifier</key><string>` + point + `</string></dict></dict></plist>`)
}

func TestSafariExtensionNameRule(t *testing.T) {
	for _, dir := range []string{"/Applications", testHome + "/Applications"} {
		for _, point := range []string{"com.apple.Safari.web-extension", "com.apple.Safari.extension"} {
			x := newFx(t)
			appex := dir + "/Host.app/Contents/PlugIns/Ext.appex/Contents"
			x.put(appex+"/Info.plist", appexPlist(point, "com.host.safari", "ExtProg"), 0o644)
			x.put(appex+"/MacOS/ExtProg", macho("safari-ext"), 0o755)
			// an app extension that is not Safari's is not an extension here
			other := dir + "/Host.app/Contents/PlugIns/Share.appex/Contents"
			x.put(other+"/Info.plist", appexPlist("com.apple.share-services", "com.host.share", "Share"), 0o644)
			x.put(other+"/MacOS/Share", macho("share"), 0o755)
			r := x.scan(x.opts(nameRule("com.host.safari"), nameRule("com.host.share")))
			f := find(r, dir+"/Host.app/Contents/PlugIns/Ext.appex")
			if f == nil || len(r.Findings) != 1 || f.StartedBy != "Safari extension (Host.app)" || r.Counts.Extensions != 1 {
				t.Fatalf("%s %s: findings %+v counts %+v", dir, point, r.Findings, r.Counts)
			}
			if r := x.scan(x.opts()); len(r.Findings) != 0 {
				t.Errorf("no rule: %+v", r.Findings)
			}
		}
	}
}

func TestSafariExtensionHashAndBinaryProgramMissing(t *testing.T) {
	x := newFx(t)
	appex := "/Applications/Host.app/Contents/PlugIns/Ext.appex/Contents"
	data := macho("safari-hash")
	x.put(appex+"/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "ExtProg"), 0o644)
	x.put(appex+"/MacOS/ExtProg", data, 0o755)
	if r := x.scan(x.opts(hashRule("test.h", string(data)))); find(r, "/Applications/Host.app/Contents/PlugIns/Ext.appex") == nil {
		t.Errorf("hash rule: %+v", r.Findings)
	}
	// The program is gone: the id still matches, and the gap is listed.
	x2 := newFx(t)
	x2.put(appex+"/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "Missing"), 0o644)
	r := x2.scan(x2.opts(nameRule("com.host.safari")))
	if len(r.Findings) != 1 || !notReadHas(r, "Ext.appex/Contents/MacOS", "its program could not be read") {
		t.Errorf("findings %+v not read %v", r.Findings, r.NotRead)
	}
}

func TestSafariLinksAreNotFollowed(t *testing.T) {
	x := newFx(t)
	x.put("/elsewhere/Ext.appex/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "P"), 0o644)
	x.put("/elsewhere/Ext.appex/Contents/MacOS/P", macho("linked"), 0o755)
	x.dir("/Applications/Host.app/Contents/PlugIns")
	x.link("/Applications/Host.app/Contents/PlugIns/Ext.appex", x.disk("/elsewhere/Ext.appex"))
	// a PlugIns folder that is a link
	x.put("/elsewhere2/Ext.appex/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "P"), 0o644)
	x.dir("/Applications/Two.app/Contents")
	x.link("/Applications/Two.app/Contents/PlugIns", x.disk("/elsewhere2"))
	r := x.scan(x.opts(nameRule("com.host.safari")))
	if len(r.Findings) != 0 || !notReadHas(r, "Ext.appex", "a link, not followed") || !notReadHas(r, "PlugIns", "a link, not followed") {
		t.Errorf("findings %+v not read %v", r.Findings, r.NotRead)
	}
}

func TestExtensionIsNeverSuspicious(t *testing.T) {
	x := newFx(t)
	appex := testHome + "/Applications/Host.app/Contents/PlugIns/Apple.appex/Contents"
	x.put(appex+"/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.apple.fake.ext", "P"), 0o644)
	x.put(appex+"/MacOS/P", macho("unsigned-imitator"), 0o755)
	x.put(support+"/Google/Chrome/Default/Extensions/"+extID1+"/1.0_0/manifest.json", manifest(`"Apple"`), 0o644)
	o := x.opts()
	o.Signer = signs{"Apple.appex": {Kind: codesig.Unsigned}}.signer()
	if r := x.scan(o); len(r.Findings) != 0 {
		t.Errorf("findings = %+v", r.Findings)
	}
}
