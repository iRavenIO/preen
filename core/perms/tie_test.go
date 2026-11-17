package perms

import (
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
)

// fakeIndex stands in for the app index. It touches no disk and asks no one.
type fakeIndex struct {
	list       []apps.App
	known      map[string]bool // ids that are installed but in no scanned folder
	incomplete []string
}

func (f *fakeIndex) Apps() []apps.App { return append([]apps.App(nil), f.list...) }
func (f *fakeIndex) ByID(id string) []apps.App {
	var out []apps.App
	for _, a := range f.list {
		if strings.EqualFold(a.BundleID, id) {
			out = append(out, a)
		}
	}
	return out
}
func (f *fakeIndex) Installed(id string) bool {
	if len(f.ByID(id)) > 0 || f.known[strings.ToLower(id)] {
		return true
	}
	for _, a := range f.list {
		for _, n := range a.NestedIDs {
			if strings.EqualFold(n, id) {
				return true
			}
		}
	}
	return false
}

// owned are the ids the index holds, as the real index keeps them: bundle ids
// and nested ids, by lower-case name.
func (f *fakeIndex) owned() map[string]string {
	m := map[string]string{}
	for _, a := range f.list {
		if a.BundleID != "" {
			m[strings.ToLower(a.BundleID)] = a.BundleID
		}
		for _, n := range a.NestedIDs {
			m[strings.ToLower(n)] = n
		}
	}
	return m
}

// HasPrefixOwner mirrors apps.Index.HasPrefixOwner (the rule of core/root/ids.go).
func (f *fakeIndex) HasPrefixOwner(id string) (string, bool) {
	o := f.owned()
	for i := len(id) - 1; i > 0; i-- {
		if id[i] != '.' {
			continue
		}
		p := id[:i]
		if v, ok := o[strings.ToLower(p)]; ok {
			return v, true
		}
		if strings.Contains(p, ".") && f.known[strings.ToLower(p)] {
			return p, true
		}
	}
	return "", false
}

// IsPrefixOfInstalled mirrors apps.Index.IsPrefixOfInstalled.
func (f *fakeIndex) IsPrefixOfInstalled(id string) bool {
	if id == "" {
		return false
	}
	p := strings.ToLower(id) + "."
	for k := range f.owned() {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

func (f *fakeIndex) Complete() bool       { return len(f.incomplete) == 0 }
func (f *fakeIndex) Incomplete() []string { return f.incomplete }

func app(path, id string, nested ...string) apps.App {
	name := path[strings.LastIndex(path, "/")+1:]
	return apps.App{Path: path, Name: strings.TrimSuffix(name, ".app"), BundleID: id, NestedIDs: nested, Depth: 1, Offerable: true}
}

func testIndex() *fakeIndex {
	return &fakeIndex{list: []apps.App{
		app("/Applications/Alpha.app", "com.example.alpha", "com.example.alpha.helper", "com.example.shared.helper"),
		app("/Applications/Beta.app", "com.example.beta", "com.example.shared.helper"),
		app("/Applications/Twin.app", "com.example.twin"),
		app("/Users/test/Applications/Twin.app", "COM.example.TWIN"),
	}, known: map[string]bool{"com.example.elsewhere": true}}
}

func TestTieByID(t *testing.T) {
	tr := newTier(testIndex())
	got := tr.byID("com.example.alpha")
	if got.Section != SectionApp || got.AppKey != "a1" || got.App != "Alpha" || got.AppID != "com.example.alpha" ||
		got.AppPath != "/Applications/Alpha.app" || got.Match != MatchID {
		t.Fatalf("%+v", got)
	}
	// The match ignores case, as the index does.
	if g := tr.byID("COM.Example.Alpha"); g.Section != SectionApp || g.AppKey != "a1" {
		t.Errorf("case: %+v", g)
	}
}

func TestTieByNestedID(t *testing.T) {
	tr := newTier(testIndex())
	if g := tr.byID("com.example.alpha.helper"); g.Section != SectionApp || g.AppKey != "a1" || g.Match != MatchNested {
		t.Errorf("unique nested: %+v", g)
	}
	if g := tr.byID("com.example.shared.helper"); g.Section != SectionUntie || g.Why != WhySharedNested || g.AppKey != "" {
		t.Errorf("shared nested: %+v", g)
	}
}

func TestTieSeveralAppsWithOneID(t *testing.T) {
	tr := newTier(testIndex())
	if g := tr.byID("com.example.twin"); g.Section != SectionUntie || g.Why != WhySeveralApps {
		t.Errorf("%+v", g)
	}
}

func TestTieNoPrefixNoName(t *testing.T) {
	tr := newTier(testIndex())
	// No half-word prefix and no name ties anything.
	for _, id := range []string{"com.example.alph", "com.example", "Alpha"} {
		g := tr.byID(id)
		if g.Section == SectionApp {
			t.Errorf("%s was tied: %+v", id, g)
		}
	}
	// An id that an installed app's id starts, at a dot, is tied to that app by
	// the prefix rule of part 5 (see TestPrefixRuleOfInstalledIDs).
	if g := tr.byID("com.example.alpha.other"); g.Section != SectionApp || g.Match != MatchPrefix || g.AppKey != "a1" {
		t.Errorf("prefix: %+v", g)
	}
}

func TestTiePathClients(t *testing.T) {
	tr := newTier(testIndex())
	g := tr.byClientPath("/Applications/Alpha.app/Contents/MacOS/alphad")
	if g.Section != SectionApp || g.AppKey != "a1" || g.Match != MatchPath {
		t.Errorf("inside a bundle: %+v", g)
	}
	// The outermost bundle decides, not the nearest.
	g = tr.byClientPath("/Applications/Alpha.app/Contents/Library/LoginItems/Inner.app/Contents/MacOS/inner")
	if g.AppKey != "a1" || g.Match != MatchPath {
		t.Errorf("nested bundle: %+v", g)
	}
	for path, why := range map[string]string{
		"/opt/example/tool":                    WhyNoBundle,
		"relative/path":                        WhyNoBundle,
		"/Applications/Alpha.app/../x":         WhyNoBundle,
		"/Applications/Unknown.app/Contents/x": WhyBundleNotFound,
		"/Applications/.app/x":                 WhyNoBundle,
	} {
		if g := tr.byClientPath(path); g.Section != SectionUntie || g.Why != why {
			t.Errorf("%s: %+v", path, g)
		}
	}
}

func TestTieGoneAndIncomplete(t *testing.T) {
	ix := testIndex()
	tr := newTier(ix)
	gone := tr.byID("com.example.removed")
	if gone.Section != SectionGone || gone.AppID != "com.example.removed" {
		t.Fatalf("%+v", gone)
	}
	if g := tr.byID("com.example.elsewhere"); g.Section != SectionUntie || g.Why != WhyElsewhere {
		t.Errorf("installed elsewhere: %+v", g)
	}
	// A complete index: gone stays gone.
	ties := []*Tie{&gone}
	tr.settle(ties)
	if gone.Section != SectionGone {
		t.Errorf("settle changed a complete index: %+v", gone)
	}
	// An incomplete index: never "gone".
	ix.incomplete = []string{"Launch Services failed"}
	tr.settle(ties)
	if gone.Section != SectionUntie || gone.Why != WhyIndexIncomplete || gone.AppID != "com.example.removed" {
		t.Errorf("settle on an incomplete index: %+v", gone)
	}
}

func TestTieNotAnID(t *testing.T) {
	tr := newTier(testIndex())
	for _, id := range []string{"", "nodot", "com.exa mple.x", "com..x"} {
		if g := tr.byID(id); g.Why != WhyNotAnID || g.Section != SectionUntie {
			t.Errorf("%q: %+v", id, g)
		}
	}
}

func TestTieByStartup(t *testing.T) {
	tr := newTier(testIndex())
	if g := tr.byStartup("com.example.beta", "/Applications/Beta.app", false, ""); g.AppKey != "a2" || g.Match != MatchStartup {
		t.Errorf("by path: %+v", g)
	}
	if g := tr.byStartup("com.example.beta", "", false, ""); g.AppKey != "a2" {
		t.Errorf("by id: %+v", g)
	}
	if g := tr.byStartup("com.example.twin", "", false, ""); g.Why != WhyAppUnknown {
		t.Errorf("an id of two apps: %+v", g)
	}
	if g := tr.byStartup("", "", true, ""); g.Why != WhySeveralApps {
		t.Errorf("several: %+v", g)
	}
	if g := tr.byStartup("", "", false, "com.example.removed"); g.Section != SectionGone {
		t.Errorf("gone: %+v", g)
	}
	if g := tr.byStartup("com.example.nothing", "/Nowhere.app", false, ""); g.Why != WhyAppUnknown {
		t.Errorf("unknown: %+v", g)
	}
}

func TestAppsOfListsOnlyTiedApps(t *testing.T) {
	tr := newTier(testIndex())
	ties := []Tie{tr.byID("com.example.beta"), tr.byID("com.example.alpha"), tr.byID("com.example.removed"), tr.byID("com.example.beta")}
	got := tr.appsOf(ties)
	if len(got) != 2 || got[0].Name != "Alpha" || got[1].Name != "Beta" || got[1].Key != "a2" {
		t.Errorf("%+v", got)
	}
}

func TestNestedTieIsNotTrustedOnAnIncompleteIndex(t *testing.T) {
	ix := testIndex()
	tr := newTier(ix)
	nested := tr.byID("com.example.alpha.helper")
	byID := tr.byID("com.example.alpha")
	if nested.Match != MatchNested || byID.Match != MatchID {
		t.Fatalf("%+v %+v", nested, byID)
	}
	ix.incomplete = []string{"a folder could not be read"}
	tr.settle([]*Tie{&nested, &byID})
	if nested.Section != SectionUntie || nested.Why != WhyIndexIncomplete || nested.AppKey != "" {
		t.Errorf("nested: %+v", nested)
	}
	if byID.Section != SectionApp || byID.AppKey != "a1" {
		t.Errorf("an exact id stays tied: %+v", byID)
	}
}

func TestAppleIDsAreNeverGone(t *testing.T) {
	tr := newTier(testIndex())
	for _, id := range []string{"com.apple.Safari", "COM.APPLE.Notes", "com.apple.something.else"} {
		if g := tr.byID(id); g.Section != SectionUntie || g.Why != WhyApple {
			t.Errorf("%s: %+v", id, g)
		}
	}
	if g := tr.byStartup("", "", false, "com.apple.Safari"); g.Section != SectionUntie || g.Why != WhyApple {
		t.Errorf("startup: %+v", g)
	}
	if g := tr.byStartup("", "", false, "com.example.old"); g.Section != SectionGone {
		t.Errorf("other: %+v", g)
	}
}
