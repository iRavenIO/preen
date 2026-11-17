package perms

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
)

// AppIndex is what the ties need of the app index of package apps. The index
// built by apps.Build has exactly these methods.
type AppIndex interface {
	Apps() []apps.App
	ByID(id string) []apps.App
	Installed(id string) bool
	Complete() bool
	Incomplete() []string
	// HasPrefixOwner says whether an installed id is a leading part of id that
	// ends at a dot (com.foo.bar owns com.foo.bar.helper, not com.foo.barbaz),
	// and returns that id. IsPrefixOfInstalled is the other direction: id is a
	// leading part, ending at a dot, of an installed id. Both are the rule of
	// part 5's root engine (core/root/ids.go) over the same app index.
	HasPrefixOwner(id string) (string, bool)
	IsPrefixOfInstalled(id string) bool
}

// Sections a row is listed under.
const (
	SectionApp   = "app"    // tied to an installed app
	SectionGone  = "gone"   // "Apps no longer installed"
	SectionUntie = "untied" // "Not tied to an app"
)

// How a row was tied (design 5.3): by exact id, by a nested id that no other
// bundle carries, by the outermost bundle of a path, or by startup's own rules.
const (
	MatchID      = "id"
	MatchNested  = "nested"
	MatchPrefix  = "prefix"
	MatchPath    = "path"
	MatchStartup = "startup"
)

// Why a row is not tied, in fixed words.
const (
	WhySeveralApps     = "several-apps"
	WhySharedNested    = "shared-nested"
	WhyNoBundle        = "no-bundle"
	WhyBundleNotFound  = "bundle-not-found"
	WhyElsewhere       = "installed-elsewhere"
	WhyIndexIncomplete = "index-incomplete"
	WhyUnknownKind     = "unknown-kind"
	WhyNotAnID         = "not-an-id"
	WhyAppUnknown      = "app-unknown"
	WhyApple           = "apple"
	// WhyBelongsToInstalled says the id is a part of an installed app's id, or
	// has one as its start: a tool of an installed app, never a leftover.
	WhyBelongsToInstalled = "belongs-to-installed"
)

// Tie says which app a row belongs to.
type Tie struct {
	Section string
	// AppKey names the app inside one snapshot, App is its name, AppID its
	// bundle id and AppPath its folder. For a gone app only AppID is set.
	AppKey  string
	App     string
	AppID   string
	AppPath string
	Match   string
	// Why says in a fixed word why a row is untied.
	Why string
}

// tier ties ids and paths to the apps of one index. Exact only: no prefix and
// no name ties anything.
type tier struct {
	ix     AppIndex
	list   []apps.App
	byPath map[string]int
	nested map[string][]int
}

func newTier(ix AppIndex) *tier {
	t := &tier{ix: ix, list: ix.Apps(), byPath: map[string]int{}, nested: map[string][]int{}}
	for i, a := range t.list {
		t.byPath[a.Path] = i
		seen := map[string]bool{}
		for _, id := range a.NestedIDs {
			low := strings.ToLower(id)
			if low == "" || seen[low] {
				continue
			}
			seen[low] = true
			t.nested[low] = append(t.nested[low], i)
		}
	}
	return t
}

func appName(a apps.App) string {
	switch {
	case a.DisplayName != "":
		return a.DisplayName
	case a.BundleName != "":
		return a.BundleName
	}
	return a.Name
}

func (t *tier) key(i int) string { return "a" + strconv.Itoa(i+1) }

func (t *tier) tied(i int, match string) Tie {
	a := t.list[i]
	return Tie{Section: SectionApp, AppKey: t.key(i), App: appName(a), AppID: a.BundleID, AppPath: a.Path, Match: match}
}

func untied(why string) Tie { return Tie{Section: SectionUntie, Why: why} }

// byID ties a bundle id.
func (t *tier) byID(id string) Tie {
	if !validBundleID(id) {
		return untied(WhyNotAnID)
	}
	low := strings.ToLower(id)
	var own []int
	for _, a := range t.ix.ByID(id) {
		if i, ok := t.byPath[a.Path]; ok {
			own = append(own, i)
		}
	}
	switch {
	case len(own) == 1:
		return t.tied(own[0], MatchID)
	case len(own) > 1:
		return untied(WhySeveralApps)
	}
	switch n := t.nested[low]; {
	case len(n) == 1:
		return t.tied(n[0], MatchNested)
	case len(n) > 1:
		return untied(WhySharedNested)
	}
	if t.ix.Installed(id) {
		return untied(WhyElsewhere)
	}
	// An id that has an installed id as its start at a dot (a helper tool that a
	// package installed), or that is the start of one, belongs to an installed
	// app (part 5's rule): never gone. It is tied to the app when exactly one
	// app carries the owning id, else not tied.
	if owner, ok := t.ix.HasPrefixOwner(id); ok {
		var own []int
		for _, a := range t.ix.ByID(owner) {
			if i, found := t.byPath[a.Path]; found {
				own = append(own, i)
			}
		}
		if len(own) == 1 {
			return t.tied(own[0], MatchPrefix)
		}
		return untied(WhyBelongsToInstalled)
	}
	if t.ix.IsPrefixOfInstalled(id) {
		return untied(WhyBelongsToInstalled)
	}
	if isAppleID(id) {
		// Apple's own ids are never called gone: the app may be part of the system.
		return untied(WhyApple)
	}
	// Gone only if the index is complete once every id was asked: see settle.
	return Tie{Section: SectionGone, AppID: id}
}

// byClientPath ties a program by the outermost bundle in its path.
func (t *tier) byClientPath(p string) Tie {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return untied(WhyNoBundle)
	}
	parts := strings.Split(p, "/")
	for i, c := range parts {
		if len(c) > len(".app") && strings.EqualFold(c[len(c)-len(".app"):], ".app") {
			bundle := strings.Join(parts[:i+1], "/")
			if idx, ok := t.byPath[bundle]; ok {
				return t.tied(idx, MatchPath)
			}
			return untied(WhyBundleNotFound)
		}
	}
	return untied(WhyNoBundle)
}

// byStartup ties a row of the startup list. Startup has tied it by its own
// rules; here only the key of the app in this snapshot is looked up, by the
// folder and then by the id.
func (t *tier) byStartup(appID, appPath string, several bool, gone string) Tie {
	switch {
	case several:
		return untied(WhySeveralApps)
	case gone != "" && isAppleID(gone):
		return untied(WhyApple)
	case gone != "":
		return Tie{Section: SectionGone, AppID: gone}
	}
	if i, ok := t.byPath[appPath]; ok && appPath != "" {
		return t.tied(i, MatchStartup)
	}
	if appID != "" {
		var own []int
		for _, a := range t.ix.ByID(appID) {
			if i, ok := t.byPath[a.Path]; ok {
				own = append(own, i)
			}
		}
		if len(own) == 1 {
			return t.tied(own[0], MatchStartup)
		}
	}
	return untied(WhyAppUnknown)
}

// settle turns every "gone" tie and every nested-id tie into "not tied" when the index is not complete
// after the last look-up: an app that may be installed is never called gone.
func (t *tier) settle(ties []*Tie) {
	if t.ix.Complete() {
		return
	}
	for _, tie := range ties {
		// An app that may be installed is never called gone, and a nested id is
		// not trusted when the index may be missing the bundle that shares it.
		if tie.Section == SectionGone || (tie.Section == SectionApp && (tie.Match == MatchNested || tie.Match == MatchPrefix)) {
			*tie = Tie{Section: SectionUntie, AppID: tie.AppID, Why: WhyIndexIncomplete}
		}
	}
}

// AppRef names one app a snapshot refers to.
type AppRef struct {
	Key  string
	Name string
	ID   string
	Path string
}

// appsOf lists the apps the ties name, by name, once each.
func (t *tier) appsOf(ties []Tie) []AppRef {
	seen := map[string]bool{}
	var out []AppRef
	for _, tie := range ties {
		if tie.Section != SectionApp || tie.AppKey == "" || seen[tie.AppKey] {
			continue
		}
		seen[tie.AppKey] = true
		out = append(out, AppRef{Key: tie.AppKey, Name: tie.App, ID: tie.AppID, Path: tie.AppPath})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Path < out[j].Path
	})
	return out
}
