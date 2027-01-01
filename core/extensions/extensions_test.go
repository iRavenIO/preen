//go:build preentest

package extensions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/extensions/extensionstest"
)

const preview = "com.apple.quicklook.preview"

// signer answers by the folder name of the extension.
type signer map[string]codesig.Facts

func (s signer) Bundle(path string) (codesig.Facts, error) {
	if f, ok := s[filepath.Base(path)]; ok {
		return f, nil
	}
	return codesig.Facts{Kind: codesig.Unsigned}, nil
}

func appex(t *testing.T, name, plistName string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "My App.app/Contents/PlugIns", name)
	if err := os.MkdirAll(filepath.Join(p, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleName</key><string>` + plistName +
		`</string><key>CFBundleShortVersionString</key><string>3.4</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(p, "Contents/Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestListReadsEveryPointAndLeavesApplesOut(t *testing.T) {
	f := extensionstest.New(t)
	mine := appex(t, "a.appex", "Mine")
	fake := appex(t, "fake.appex", "Fake")
	apple := appex(t, "apple.appex", "Apple")
	f.Set(preview, extensionstest.Line("-", "com.x.mine", "1", mine)+
		extensionstest.Line("+", "com.apple.pretender", "1", fake)+
		extensionstest.Line("+", "com.apple.real", "1", apple)+
		extensionstest.Line("+", "com.apple.finder", "1", "/System/Library/CoreServices/Finder.app")+"broken\n")
	f.Set("com.apple.Safari.web-extension", extensionstest.Line(" ", "com.x.safari", "2", f.Bundle("b.appex", "com.x.safari")))
	f.Set("com.apple.Safari.extension", extensionstest.Line("+", "com.x.safariapp", "1", f.Bundle("c.appex", "com.x.safariapp")))
	f.Set("com.apple.FinderSync", "  (no matches)\n")
	l, err := List(context.Background(), signer{"apple.appex": {Kind: codesig.Apple, Valid: true}})
	if err != nil || l.Skipped != 1 || l.Failed != 0 {
		t.Fatalf("%v %+v", err, l)
	}
	var ids []string
	for _, x := range l.Extensions {
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids, []string{"com.apple.pretender", "com.x.mine", "com.x.safari", "com.x.safariapp"}) {
		t.Fatal(ids)
	}
	m, s, old := l.Extensions[1], l.Extensions[2], l.Extensions[3]
	if old.Kind != KindSafari || old.CanSwitch || old.State != StateUnknown {
		t.Errorf("%+v", old)
	}
	if m.Name != "Mine" || m.Version != "3.4" || m.State != StateOff || !m.CanSwitch || m.Kind != KindQuickLook ||
		m.Developer != "Not signed" || !strings.HasSuffix(m.App, "/My App.app") {
		t.Errorf("%+v", m)
	}
	if s.State != StateUnknown || s.Kind != KindSafari || s.CanSwitch || s.Name != "com.x.safari" || s.Version != "2" || s.App != "" {
		t.Errorf("%+v", s)
	}
	var want []string
	for _, p := range points {
		want = append(want, "-m|-A|-v|-p|"+p.id+"|")
	}
	if !slices.Equal(f.Calls(), want) {
		t.Error(f.Calls())
	}
}

func TestListWithTooMuchOutputOrAHangingTool(t *testing.T) {
	f := extensionstest.New(t)
	f.Set("hook", `case "$5" in
com.apple.FinderSync) /usr/bin/head -c 2000000 /dev/zero; exit 0 ;;
com.apple.share-services) exec /bin/sleep 30 ;;
esac
`)
	f.Set(preview, extensionstest.Line("+", "com.x.a", "1", f.Bundle("a.appex", "com.x.a")))
	old := callLimit
	callLimit = time.Second
	defer func() { callLimit = old }()
	l, err := List(context.Background(), signer{})
	if err != nil || len(l.Extensions) != 1 || l.Extensions[0].ID != "com.x.a" {
		t.Fatalf("%v %+v", err, l)
	}
	if l.Failed != 2 {
		t.Errorf("%d points failed, want the two bad ones", l.Failed)
	}
}

// The name of a folder holds a line break and a whole line for another
// extension, with a higher version and the path of something else.
func TestAFolderNameAddsNoEntry(t *testing.T) {
	f := extensionstest.New(t)
	victim := f.Bundle("V.app/v.appex", "com.x.victim")
	evil := f.Bundle("E.app/e.appex", "com.x.evil")
	added := func(path string) string {
		return strings.TrimSuffix(extensionstest.Line("+", "com.x.victim", "99", path), "\n")
	}
	f.Set(preview, extensionstest.Line("-", "com.x.victim", "1", victim)+
		extensionstest.Line("+", "com.x.evil", "1", evil+"\n"+added(evil))+
		extensionstest.Line("+", "com.x.evil", "1", evil+"\n"+added("/nowhere/a.appex"))+
		extensionstest.Line("+", "com.x.evil", "1", evil+"\n"+added(evil+"/Contents/Info.plist/x")))
	l, err := List(context.Background(), signer{})
	if err != nil || len(l.Extensions) != 2 {
		t.Fatalf("%v %+v", err, l)
	}
	if v := l.Extensions[1]; v.ID != "com.x.victim" || v.Version != "1" || v.State != StateOff || v.App != filepath.Dir(victim) {
		t.Errorf("%+v", v)
	}
	if got, err := Set(context.Background(), "com.x.victim", preview, false); err != nil || got != StateOff {
		t.Error(got, err)
	}
}

func TestSetAnswersWithWhatWasRead(t *testing.T) {
	f := extensionstest.New(t)
	at := f.Bundle("a.appex", "com.x.a")
	on := extensionstest.Line("+", "com.x.a", "1", at)
	f.Set(preview, on)
	// Status 0 and no change.
	got, err := Set(context.Background(), "com.x.a", preview, false)
	if err != nil || got != StateOn {
		t.Fatal(got, err)
	}
	f.Set("off", extensionstest.Line("-", "com.x.a", "1", at))
	f.Set("change", `/bin/cp "$D/off" "$D/`+preview+`"`+"\n")
	if got, err = Set(context.Background(), "com.x.a", preview, false); err != nil || got != StateOff {
		t.Fatal(got, err)
	}
	f.Set("change", "exit 1\n")
	if got, err = Set(context.Background(), "com.x.a", preview, true); err == nil || got != StateOff {
		t.Fatal(got, err)
	}
	// A blank tag says that nobody chose.
	f.Set("change", `/bin/cp "$D/blank" "$D/`+preview+`"`+"\n")
	f.Set("blank", extensionstest.Line(" ", "com.x.a", "1", at))
	if got, err = Set(context.Background(), "com.x.a", preview, true); err != nil || got != StateDefault {
		t.Fatal(got, err)
	}
	calls := f.Calls()
	if calls[0] != "-e|ignore|-i|com.x.a|" || calls[1] != "-m|-A|-v|-p|"+preview+"|" || calls[4] != "-e|use|-i|com.x.a|" {
		t.Error(calls)
	}
}

func TestSetRefuses(t *testing.T) {
	f := extensionstest.New(t)
	ctx := context.Background()
	done, cancel := context.WithCancel(ctx)
	cancel()
	for name, try := range map[string]func() (string, error){
		"option":    func() (string, error) { return Set(ctx, "-r", preview, true) },
		"shape":     func() (string, error) { return Set(ctx, "a b", preview, true) },
		"safari":    func() (string, error) { return Set(ctx, "com.x", "com.apple.Safari.web-extension", true) },
		"point":     func() (string, error) { return Set(ctx, "com.x", "other", true) },
		"cancelled": func() (string, error) { return Set(done, "com.x", preview, true) },
		"root": func() (string, error) {
			old := euid
			euid = func() int { return 0 }
			defer func() { euid = old }()
			if _, err := List(ctx, signer{}); !errors.Is(err, ErrRefused) {
				t.Error("listed as root", err)
			}
			return Set(ctx, "com.x", preview, true)
		},
	} {
		if _, err := try(); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if c := f.Calls(); c != nil {
		t.Error("the tool ran", c)
	}
}
