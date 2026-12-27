package scan

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestListExtensionsReadsWhatTheScanReads(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads a folder of any mode")
	}
	x := newFx(t)
	chrome := support + "/Google/Chrome/"
	x.put(chrome+"Default/Extensions/"+extID1+"/1.9_0/manifest.json", []byte(`{"name":"Bad","version":"1.9"}`), 0o644)
	x.put(chrome+"Default/Extensions/"+extID1+"/1.10_0/manifest.json", []byte(`{"name":"Bad","version":"1.10"}`), 0o644)
	x.put(chrome+"Default/Extensions/"+extID2+"/1.0_0/manifest.json", []byte(`{broken`), 0o644)
	x.put(chrome+"Profile 2/Extensions/"+extID1+"/1.0_0/manifest.json", manifest(`"__MSG_name__"`), 0o644)
	// A browser with no profile, and a folder that cannot be read.
	x.dir(support + "/Microsoft Edge")
	denied := x.dir(support + "/BraveSoftware/Brave-Browser/Default/Extensions")
	if err := os.Chmod(denied, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(denied, 0o755) })
	ff := support + "/Firefox/Profiles/a.default/"
	x.put(ff+"extensions.json", []byte(`{"addons":[{"id":"x@y","version":"2","defaultLocale":{"name":"Fox"}},{"id":"own@mozilla","location":"app-builtin"}]}`), 0o644)
	x.put(ff+"extensions/x@y.xpi", []byte("zip"), 0o644)

	o := x.opts(nameRule(extID1))
	got, err := listExtensions(context.Background(), o.Options, o.seams)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, e := range got.Extensions {
		lines = append(lines, strings.Join([]string{e.Browser, e.Profile, e.ID, e.Name, e.Version, e.Flag}, "|"))
	}
	want := []string{
		"Chrome|Default|" + extID1 + "|Bad|1.10|adware",
		"Chrome|Default|" + extID2 + "|" + extID2 + "||",
		"Chrome|Profile 2|" + extID1 + "|" + extID1 + "|1.0|adware",
		"Firefox|a.default|x@y|Fox|2|",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s", strings.Join(lines, "\n"))
	}
	if len(got.NotRead) != 1 || !strings.Contains(got.NotRead[0], "Brave-Browser") || !strings.HasSuffix(got.NotRead[0], "(no permission)") {
		t.Errorf("not read %q", got.NotRead)
	}
}

func TestListResolvesMessageNamesAndTheScanDoesNot(t *testing.T) {
	x := newFx(t)
	base := support + "/Google/Chrome/Default/Extensions/"
	ext := func(id, locale, messages string) {
		x.put(base+id+"/1_0/manifest.json", []byte(`{"name":"__MSG_appName__","version":"1","default_locale":"`+locale+`"}`), 0o644)
		if messages != "" {
			x.put(base+id+"/1_0/_locales/en/messages.json", []byte(messages), 0o644)
		}
	}
	found := `{"appname":{"message":"Real Name"}}`
	ids := []string{strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32), strings.Repeat("e", 32)}
	ext(ids[0], "en", found)
	ext(ids[1], "en", `{"other":{"message":"x"}}`)
	ext(ids[2], "en", found+strings.Repeat(" ", maxLocaleBytes))
	ext(ids[3], "../en", "")
	ext(ids[4], "en", "")
	x.put("/elsewhere/messages.json", []byte(found), 0o644)
	x.link(base+ids[4]+"/1_0/_locales/en/messages.json", x.disk("/elsewhere/messages.json"))

	o := x.opts(nameRule(ids[0]))
	got, err := listExtensions(context.Background(), o.Options, o.seams)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range got.Extensions {
		want := ids[i]
		if i == 0 {
			want = "Real Name"
		}
		if e.Name != want {
			t.Errorf("%s: %q", e.ID, e.Name)
		}
	}
	if len(got.Extensions) != len(ids) || len(got.NotRead) != 0 {
		t.Errorf("%d rows, not read %q, unchecked %v", len(got.Extensions), got.NotRead, got.Unchecked)
	}
	// A test build of releases has none of Apple's rules.
	if want := x.scan(o).XProtectRules == 0; got.Unchecked != want {
		t.Error("unchecked", got.Unchecked)
	}
	// With none of Apple's rules, no flag does not mean clean.
	none := o.seams
	none.XProtectDir = t.TempDir()
	if got, err = listExtensions(context.Background(), o.Options, none); err != nil || !got.Unchecked {
		t.Error(err, got.Unchecked)
	}
	r := x.scan(o)
	if len(r.Findings) != 1 || r.Findings[0].StartedBy != "Chrome extension (Default): "+ids[0] {
		t.Errorf("%+v", r.Findings)
	}
}

func TestListGivesSafariExtensionsWithTheirNameAndPlace(t *testing.T) {
	x := newFx(t)
	appex := "/Applications/Ad.app/Contents/PlugIns/e.appex"
	x.put(appex+"/Contents/Info.plist", []byte(`<?xml version="1.0"?><plist version="1.0"><dict>`+
		`<key>CFBundleIdentifier</key><string>com.x.e</string><key>CFBundleExecutable</key><string>e</string>`+
		`<key>CFBundleDisplayName</key><string>Shown</string><key>CFBundleShortVersionString</key><string>2.1</string>`+
		`<key>NSExtension</key><dict><key>NSExtensionPointIdentifier</key><string>com.apple.Safari.extension</string></dict></dict></plist>`), 0o644)
	x.put(appex+"/Contents/MacOS/e", macho("x"), 0o755)
	o := x.opts()
	got, err := listExtensions(context.Background(), o.Options, o.seams)
	if err != nil {
		t.Fatal(err)
	}
	want := Listed{Browser: "Safari", ID: "com.x.e", Name: "Shown", Version: "2.1", Path: appex}
	if len(got.Extensions) != 1 || got.Extensions[0] != want {
		t.Errorf("%+v", got.Extensions)
	}
}
