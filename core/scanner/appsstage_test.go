//go:build preentest

package scanner

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The stage hook is called as the app index build starts, then matching, then
// measuring, once each and in that order, for the module that is scanned; the
// hook of one scan wins over the field of the scanner.
func TestStageHookReportsTheStagesInOrder(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	f.data("Library/Application Support/com.acme.foo/x")

	var viaField []string
	sc := f.scanner()
	sc.Stage = func(m, st string) { viaField = append(viaField, m+"/"+st) }
	if _, err := sc.Scan(context.Background(), []string{"applications"}, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"applications/" + StageAppIndex, "applications/" + StageMatching, "applications/" + StageMeasuring}
	if !reflect.DeepEqual(viaField, want) {
		t.Errorf("stages via the field: %v, want %v", viaField, want)
	}

	var viaCall []string
	if _, err := sc.ScanStaged(context.Background(), []string{"applications"}, nil,
		func(m, st string) { viaCall = append(viaCall, m+"/"+st) }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(viaCall, want) || len(viaField) != 3 {
		t.Errorf("stages via the call: %v (field saw %v)", viaCall, viaField)
	}

	// A scan that does not cover the module reports no stage of it.
	viaField = nil
	if _, err := sc.Scan(context.Background(), []string{"cleanup"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(viaField) != 0 {
		t.Errorf("a cleanup scan reported %v", viaField)
	}
}

// The note of the refused bundles names up to three of them, and says how many
// more there are.
func TestRefusedBundleNoteNamesThree(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Fine", "com.acme.fine")
	for _, n := range []string{"Bad\x01One", "Bad\x01Two", "Bad\x01Three", "Bad\x01Four"} {
		putText(t, filepath.Join(f.root, n+".app", "Contents", "Info.plist"), plistXML("com.acme."+strings.ToLower(n[4:]), "Bad"))
	}
	ns := notesOf(f.scan(), "apps.bundle", "bundle-refused")
	if len(ns) != 1 {
		t.Fatalf("notes %+v", ns)
	}
	d := ns[0].Detail
	if !strings.HasPrefix(d, "4 bundles not offered") || strings.Count(d, "Bad?") != 3 || !strings.Contains(d, "and 1 more") ||
		strings.ContainsRune(d, 1) {
		t.Errorf("detail %q", d)
	}
}

// A bundle of a protected kind of app is never-auto, so it is not one of the
// app's default items; an ordinary bundle is.
func TestNeverAutoBundleIsNotAnAppDefault(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Vault", "com.1password.1password")
	f.app("", "Plain", "com.acme.plain")
	bs := bundles(f.scan())
	v, p := bs["Vault.app"], bs["Plain.app"]
	if v.Risk != "never-auto" || v.AppDefault || v.Blocked != "" {
		t.Errorf("protected kind: risk %q default %v blocked %q", v.Risk, v.AppDefault, v.Blocked)
	}
	if p.Risk != "review" || !p.AppDefault {
		t.Errorf("plain: risk %q default %v", p.Risk, p.AppDefault)
	}
}

// F9: a name is shown without control, bidi or zero-width characters.
func TestPlainNameReplacesInvisibleCharacters(t *testing.T) {
	got := plainName("a\x01b\u0085c\u202ed\u2066e\u200bf\ufeffg")
	if got != "a?b?c?d?e?f?g" {
		t.Errorf("plainName = %q", got)
	}
	if plainName("Café") != "Café" {
		t.Error("an ordinary name was changed")
	}
}

// F3: the session keeps every app of the index, with whether it was offered.
func TestSessionKeepsTheWholeIndex(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Fine", "com.acme.fine")
	putText(t, filepath.Join(f.root, "Bad\x01Name.app", "Contents", "Info.plist"), plistXML("com.acme.bad", "Display Bad"))
	s := f.scan()
	got := map[string]IndexApp{}
	for _, ia := range s.IndexApps() {
		got[ia.ID] = ia
	}
	fine, bad := got["com.acme.fine"], got["com.acme.bad"]
	if !fine.Offered || fine.Why != "" || fine.FileName != "Fine" || fine.BundleName != "Fine" || fine.Key == "" {
		t.Errorf("fine: %+v", fine)
	}
	if bad.ID == "" || bad.Offered || bad.Why == "" || bad.BundleName != "Display Bad" || !strings.HasSuffix(bad.Path, ".app") {
		t.Errorf("bad: %+v", bad)
	}
}
