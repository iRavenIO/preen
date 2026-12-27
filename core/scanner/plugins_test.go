//go:build preentest

package scanner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
)

// pluginSigner answers by the folder name of the plug-in.
type pluginSigner map[string]codesig.Facts

func (s pluginSigner) Bundle(path string) (codesig.Facts, error) {
	if f, ok := s[filepath.Base(path)]; ok {
		return f, nil
	}
	return codesig.Facts{Kind: codesig.Unsigned}, nil
}

func makePlugin(t *testing.T, home, rel, id, name string) string {
	t.Helper()
	p := filepath.Join(home, "Library", rel)
	if err := os.MkdirAll(filepath.Join(p, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if id != "" || name != "" {
		plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
			`<key>CFBundleIdentifier</key><string>` + id + `</string>` +
			`<key>CFBundleName</key><string>` + name + `</string>` +
			`<key>CFBundleShortVersionString</key><string>1.2</string></dict></plist>`
		if err := os.WriteFile(filepath.Join(p, "Contents/Info.plist"), []byte(plist), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func pluginScan(t *testing.T, signer BundleSigner) *Session {
	t.Helper()
	sc := &Scanner{Catalogue: builtin(t), Signer: signer}
	s, err := sc.Scan(context.Background(), []string{ExtensionsModule}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func byFolderName(s *Session) map[string]Item {
	out := map[string]Item{}
	for _, it := range s.Items() {
		out[filepath.Base(it.Path)] = it
	}
	return out
}

func TestPluginsListedFromEveryFolder(t *testing.T) {
	home := fakeHome(t)
	want := 0
	for i, f := range paths.PluginFolders() {
		for j, s := range f.Suffixes {
			makePlugin(t, home, fmt.Sprintf("%s/P%d%d%s", f.Folder, i, j, s), "org.example.p", "Name")
			want++
		}
	}
	items := pluginScan(t, pluginSigner{}).Items()
	if len(items) != want {
		t.Fatalf("%d items, want %d", len(items), want)
	}
	for _, it := range items {
		if it.Label != "Name" || it.Version != "1.2" || it.Identifier != "org.example.p" || it.Kind == "" ||
			it.Developer != TextNotSigned || it.Preselected || it.Risk != "never-auto" || it.Identity.Ino == 0 || len(it.Owners) != 0 {
			t.Errorf("%+v", it)
		}
	}
}

func TestPluginsWhatIsNotListed(t *testing.T) {
	home := fakeHome(t)
	lib := filepath.Join(home, "Library")
	makePlugin(t, home, "PreferencePanes/Wrong.plugin", "a", "a")
	makePlugin(t, home, "PreferencePanes/Deep/A.prefPane", "a", "a")
	makePlugin(t, home, "PreferencePanes/.dot.prefPane", "a", "a")
	bad := makePlugin(t, home, "PreferencePanes/a\nb.prefPane", "a", "a")
	outside := makePlugin(t, home, "Elsewhere/Real.prefPane", "a", "a")
	if err := os.WriteFile(filepath.Join(lib, "PreferencePanes/File.prefPane"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(lib, "PreferencePanes/Link.prefPane")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(lib, "QuickLook")); err != nil {
		t.Fatal(err)
	}
	s := pluginScan(t, pluginSigner{})
	if items := s.Items(); len(items) != 0 {
		t.Errorf("listed: %+v", items)
	}
	notes := fmt.Sprint(s.Notes())
	for _, want := range []string{"Link.prefPane", "QuickLook", "not listed: a?b.prefPane"} {
		if !strings.Contains(notes, want) {
			t.Errorf("no note of %q: %s", want, notes)
		}
	}
	if strings.Contains(notes, filepath.Base(bad)) {
		t.Errorf("a note holds a control character: %q", notes)
	}
}

func TestPluginsOfStrangers(t *testing.T) {
	home := fakeHome(t)
	long := strings.Repeat("x", 32<<10)
	makePlugin(t, home, "Spotlight/Long.mdimporter", long, long)
	makePlugin(t, home, "Spotlight/Ctl.mdimporter", "org.a&#10;b", "a&#x202E;b")
	makePlugin(t, home, "Spotlight/None.mdimporter", "", "")
	broken := makePlugin(t, home, "Spotlight/Broken.mdimporter", "", "")
	if err := os.WriteFile(filepath.Join(broken, "Contents/Info.plist"), []byte("<plist><dict>"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A plug-in whose list is a link to another one's is not read through it.
	linked := makePlugin(t, home, "Spotlight/Linked.mdimporter", "", "")
	other := makePlugin(t, home, "Elsewhere/x", "org.other", "Other")
	if err := os.Symlink(filepath.Join(other, "Contents/Info.plist"), filepath.Join(linked, "Contents/Info.plist")); err != nil {
		t.Fatal(err)
	}
	got := byFolderName(pluginScan(t, pluginSigner{}))
	if len(got) != 5 {
		t.Fatalf("%v", got)
	}
	if it := got["Long.mdimporter"]; len(it.Label) > maxPluginName || len(it.Identifier) > maxPluginID {
		t.Errorf("not cut: %d %d", len(it.Label), len(it.Identifier))
	}
	if it := got["Ctl.mdimporter"]; it.Label != "a?b" || it.Identifier != "org.a?b" {
		t.Errorf("%q %q", it.Label, it.Identifier)
	}
	for _, n := range []string{"None.mdimporter", "Broken.mdimporter", "Linked.mdimporter"} {
		if it := got[n]; it.Label != n || it.Identifier != "" {
			t.Errorf("%s: %q %q", n, it.Label, it.Identifier)
		}
	}
}

func TestPluginsSignaturesAndApple(t *testing.T) {
	home := fakeHome(t)
	for _, n := range []string{"Apple", "Fake", "Dev", "Bad", "None"} {
		id := "org.example"
		if n == "Apple" || n == "Fake" {
			id = "com.apple.thing"
		}
		makePlugin(t, home, "Internet Plug-Ins/"+n+".plugin", id, n)
	}
	got := byFolderName(pluginScan(t, pluginSigner{
		"Apple.plugin": codesig.FactsForTest(codesig.Apple, "com.apple.thing", "", "Apple Inc.", ""),
		"Fake.plugin":  codesig.FactsForTest(codesig.DeveloperID, "com.apple.thing", "", "Stranger", "ABCDE12345"),
		"Dev.plugin":   codesig.FactsForTest(codesig.DeveloperID, "org.example", "", "Example GmbH", "ABCDE12345"),
		"Bad.plugin":   codesig.FactsForTest(codesig.Broken, "org.example", "", "Example GmbH", "ABCDE12345"),
	}))
	want := map[string]string{"Fake.plugin": "Stranger (ABCDE12345)", "Dev.plugin": "Example GmbH (ABCDE12345)",
		"Bad.plugin": TextBadSignature, "None.plugin": TextNotSigned}
	if len(got) != len(want) {
		t.Errorf("listed %v", got)
	}
	for n, dev := range want {
		if got[n].Developer != dev {
			t.Errorf("%s: %q, want %q", n, got[n].Developer, dev)
		}
	}
}

func TestPluginsCapAndCancel(t *testing.T) {
	home := fakeHome(t)
	for i := range maxPlugins + 1 {
		if err := os.MkdirAll(filepath.Join(home, "Library/Spotlight", fmt.Sprintf("%04d.mdimporter", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := pluginScan(t, pluginSigner{})
	if n := len(s.Items()); n != maxPlugins || !strings.Contains(fmt.Sprint(s.Notes()), "only the first 512") {
		t.Errorf("%d items, notes %v", n, s.Notes())
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	sc := &Scanner{Catalogue: builtin(t), Signer: pluginSigner{}}
	_, err := sc.Scan(ctx, []string{ExtensionsModule}, func(Item) { n++; cancel() })
	if err == nil || n != 1 {
		t.Errorf("cancel: %d items, %v", n, err)
	}
}
