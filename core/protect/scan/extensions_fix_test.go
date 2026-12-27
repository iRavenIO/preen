package scan

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

const ffProfile = support + "/Firefox/Profiles/p1"

func ffEntry(id, location string) string {
	return `{"id":"` + id + `","location":"` + location + `","defaultLocale":{"name":"N"}}`
}

func ffList(entries ...string) []byte {
	return []byte(`{"addons":[` + strings.Join(entries, ",") + `]}`)
}

func TestOnlyExtensionIDFoldersAreRead(t *testing.T) {
	x := newFx(t)
	base := support + "/Google/Chrome/Default/Extensions/"
	x.put(base+"notanid/1.0_0/manifest.json", manifest(`"x"`), 0o644)
	x.put(base+"abcdefghijklmnopabcdefghijklmnoq/1.0_0/manifest.json", manifest(`"x"`), 0o644) // q is past p
	short, long := strings.Repeat("a", 31), strings.Repeat("a", 33)                            // letters a to p, but not 32 of them
	x.put(base+short+"/1.0_0/manifest.json", manifest(`"x"`), 0o644)
	x.put(base+long+"/1.0_0/manifest.json", manifest(`"x"`), 0o644)
	r := x.scan(x.opts(nameRule("notanid"), nameRule("abcdefghijklmnopabcdefghijklmnoq"), nameRule(short), nameRule(long)))
	if len(r.Findings) != 0 || r.Counts.Extensions != 0 {
		t.Errorf("findings %+v counts %+v", r.Findings, r.Counts)
	}
}

func TestChromeManifestHashRuleMatches(t *testing.T) {
	x := newFx(t)
	base := support + "/Google/Chrome/Default/Extensions/" + extID1
	data := manifest(`"Hash me"`)
	x.put(base+"/1.0_0/manifest.json", data, 0o644)
	x.put(base+"/2.0_0/manifest.json", manifest(`"Other"`), 0o644)
	r := x.scan(x.opts(hashRule("test.mf", string(data))))
	f := find(r, base)
	if f == nil || f.RuleID != "test.mf" || f.SHA256 != sum(data) {
		t.Errorf("findings = %+v", r.Findings)
	}
}

func TestUnusableFirefoxIDsAreRefusedAndListed(t *testing.T) {
	x := newFx(t)
	ids := []string{".", "..", ".hidden", "a/b", "ok@x.y"}
	var es []string
	var rs []string
	for _, id := range ids {
		es = append(es, ffEntry(id, "app-builtin"))
	}
	x.put(ffProfile+"/extensions.json", ffList(es...), 0o644)
	o := x.opts(nameRule("."), nameRule(".."), nameRule(".hidden"), nameRule("a/b"))
	_ = rs
	r := x.scan(o)
	if len(r.Findings) != 0 || r.Counts.Extensions != 1 {
		t.Errorf("findings %+v counts %+v", r.Findings, r.Counts)
	}
	if !notReadHas(r, "extensions.json", "id that cannot be used") || r.Verdict == VerdictClean {
		t.Errorf("not listed: %v", r.NotRead)
	}
}

func TestFirefoxFileNamedLikeAnotherExtensionIsNotUsed(t *testing.T) {
	x := newFx(t)
	x.put(ffProfile+"/extensions/good@y.xpi", []byte("PK-good"), 0o644)
	x.put(ffProfile+"/extensions.json", []byte(`{"addons":[{"id":"evil@x","location":"app-profile","path":"/anything/extensions/good@y.xpi"}]}`), 0o644)
	r := x.scan(x.opts(nameRule("evil@x"), hashRule("test.good", "PK-good")))
	if len(r.Findings) != 1 {
		t.Fatalf("findings = %+v", r.Findings)
	}
	f := r.Findings[0]
	if f.Path != "" || !f.NoFile || f.RuleID != "test.ext.evil@x" || f.SHA256 != "" {
		t.Errorf("finding = %+v", f)
	}
	if !notReadHas(r, "not in the profile", "evil@x") {
		t.Errorf("app-profile entry without its file is not listed: %v", r.NotRead)
	}
}

func TestFirefoxPathIsOnlyAFileThatIsThere(t *testing.T) {
	// the .xpi
	x := newFx(t)
	x.put(ffProfile+"/extensions/a@b.c.xpi", []byte("PK-a"), 0o644)
	x.put(ffProfile+"/extensions.json", ffList(ffEntry("a@b.c", "app-profile")), 0o644)
	if f := find(x.scan(x.opts(nameRule("a@b.c"))), ffProfile+"/extensions/a@b.c.xpi"); f == nil || f.NoFile {
		t.Errorf("xpi: %+v", f)
	}
	// an unpacked folder, when there is no .xpi
	x = newFx(t)
	x.dir(ffProfile + "/extensions/a@b.c")
	x.put(ffProfile+"/extensions.json", ffList(ffEntry("a@b.c", "app-profile")), 0o644)
	r := x.scan(x.opts(nameRule("a@b.c")))
	if find(r, ffProfile+"/extensions/a@b.c") == nil || notReadHas(r, "not in the profile") {
		t.Errorf("folder: %+v %v", r.Findings, r.NotRead)
	}
	// nothing: no file, two profiles give two findings with their own ids
	x = newFx(t)
	for _, p := range []string{"p1", "p2"} {
		x.put(support+"/Firefox/Profiles/"+p+"/extensions.json", ffList(ffEntry("a@b.c", "app-profile")), 0o644)
	}
	r = x.scan(x.opts(nameRule("a@b.c")))
	if len(r.Findings) != 2 || r.Findings[0].ID == r.Findings[1].ID || r.Findings[0].Path != "" {
		t.Errorf("no file: %+v", r.Findings)
	}
}

func TestFirefoxLocationDecidesWhatIsListed(t *testing.T) {
	x := newFx(t)
	x.put(ffProfile+"/extensions.json", ffList(
		ffEntry("sys@x.y", "app-system-defaults"), ffEntry("built@x.y", "app-builtin"), ffEntry("mine@x.y", "app-profile")), 0o644)
	r := x.scan(x.opts())
	if notReadHas(r, "sys@x.y") || notReadHas(r, "built@x.y") {
		t.Errorf("Firefox's own add-ons are listed: %v", r.NotRead)
	}
	if !notReadHas(r, "mine@x.y") || r.Counts.Extensions != 3 {
		t.Errorf("app-profile entry: %v", r.NotRead)
	}
}

func TestFirefoxUnreadableXPIIsListed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	x := newFx(t)
	x.put(ffProfile+"/extensions/a@b.c.xpi", []byte("PK-a"), 0o000)
	t.Cleanup(func() { os.Chmod(x.disk(ffProfile+"/extensions/a@b.c.xpi"), 0o644) })
	x.put(ffProfile+"/extensions.json", ffList(ffEntry("a@b.c", "app-profile")), 0o644)
	r := x.scan(x.opts(nameRule("a@b.c")))
	if !notReadHas(r, "a@b.c.xpi", "no permission") || r.Verdict == VerdictClean {
		t.Errorf("not listed: %v", r.NotRead)
	}
	if len(r.Findings) != 1 || r.Findings[0].Path != ffProfile+"/extensions/a@b.c.xpi" {
		t.Errorf("findings = %+v", r.Findings)
	}
}

func TestInvalidSourcesAreListed(t *testing.T) {
	x := newFx(t)
	x.put(ffProfile+"/extensions.json", []byte(`{"addons": [`), 0o644)
	x.put("/Applications/Host.app/Contents/PlugIns/Bad.appex/Contents/Info.plist", []byte("not a plist"), 0o644)
	r := x.scan(x.opts())
	if !notReadHas(r, "extensions.json", "not a valid extensions list") || !notReadHas(r, "Info.plist", "not a valid Info.plist") {
		t.Errorf("not read %v", r.NotRead)
	}
	if r.Verdict == VerdictClean {
		t.Error("clean")
	}
}

func TestMoreAppExtensionsThanTheCapAreListed(t *testing.T) {
	x := newFx(t)
	for i := 0; i <= MaxAppexPerApp; i++ {
		x.dir(fmt.Sprintf("/Applications/Host.app/Contents/PlugIns/E%d.appex", i))
	}
	r := x.scan(x.opts())
	if !notReadHas(r, "PlugIns", "app extensions, the rest were not read") {
		t.Errorf("not read %v", r.NotRead)
	}
}

func TestSafariFindingHasOnePathAndHostileProgramNameIsQuoted(t *testing.T) {
	appex := "/Applications/Host.app/Contents/PlugIns/Ext.appex"
	// program readable, and program missing: the same Path
	x := newFx(t)
	x.put(appex+"/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "P"), 0o644)
	x.put(appex+"/Contents/MacOS/P", macho("p"), 0o755)
	f1 := find(x.scan(x.opts(nameRule("com.host.safari"))), appex)
	x2 := newFx(t)
	x2.put(appex+"/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "Missing"), 0o644)
	x2.dir(appex + "/Contents/MacOS")
	f2 := find(x2.scan(x2.opts(nameRule("com.host.safari"))), appex)
	if f1 == nil || f2 == nil || f1.ID != f2.ID {
		t.Fatalf("paths differ: %+v %+v", f1, f2)
	}
	// a hostile CFBundleExecutable
	x3 := newFx(t)
	x3.put(appex+"/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "../../../../etc/passwd"), 0o644)
	x3.dir(appex + "/Contents/MacOS")
	r := x3.scan(x3.opts())
	if !notReadHas(r, "Ext.appex", `"../../../../etc/passwd"`) {
		t.Errorf("not read %v", r.NotRead)
	}
	for _, n := range r.NotRead {
		if strings.Contains(n, "Contents/etc/passwd") {
			t.Errorf("a path that was never touched: %q", n)
		}
	}
}
