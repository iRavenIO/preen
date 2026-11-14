//go:build preentest

package apps

import (
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
)

// menv is a fake home with the default catalogue loaded against it.
type menv struct {
	f   *fake
	cat *catalogue.Catalogue
}

func newMenv(t *testing.T) *menv {
	t.Helper()
	f := newFake(t)
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	return &menv{f: f, cat: cat}
}

// list makes the listing of one location of the table, by the last part of
// its path ("Application Support", "Containers", ...).
func (e *menv) list(short string, entries ...[]Candidate) Listing {
	e.f.t.Helper()
	for _, l := range e.cat.AppLocations() {
		if l.Location == "~/Library/"+short {
			var all []Candidate
			for _, g := range entries {
				all = append(all, g...)
			}
			return Listing{Location: l, Entries: all}
		}
	}
	e.f.t.Fatalf("no location %q in the table", short)
	return Listing{}
}

func dirs(names ...string) []Candidate {
	var out []Candidate
	for _, n := range names {
		out = append(out, Candidate{Name: n, IsDir: true})
	}
	return out
}

func files(names ...string) []Candidate {
	var out []Candidate
	for _, n := range names {
		out = append(out, Candidate{Name: n, IsFile: true})
	}
	return out
}

// box is a container folder whose metadata names id.
func box(name, id string) []Candidate {
	return []Candidate{{Name: name, IsDir: true, ContainerID: id}}
}

// partLines writes parts as one line each: location/name part match id
// [apps] and the flags. The apps are named by their file names.
func partLines(ix *Index, res Result) []string {
	apps := ix.Apps()
	var out []string
	for _, p := range res.Parts {
		var names []string
		for _, i := range p.Apps {
			names = append(names, apps[i].Name)
		}
		id := p.ID
		if id == "" {
			id = "-"
		}
		line := fmt.Sprintf("%s/%s %s %s %s [%s]", strings.TrimPrefix(p.Location, "~/Library/"), p.Name, p.Part, p.Match, id, strings.Join(names, "+"))
		if p.Shared {
			line += " shared"
		}
		if p.Generic {
			line += " generic"
		}
		out = append(out, line)
	}
	return out
}

func leftLines(res Result) []string {
	var out []string
	for _, l := range res.Leftovers {
		line := fmt.Sprintf("%s/%s %s %s", strings.TrimPrefix(l.Location, "~/Library/"), l.Name, l.Part, l.ID)
		if l.Protected != "" {
			line += " protected=" + l.Protected
		}
		out = append(out, line)
	}
	return out
}

func heldLines(res Result) []string {
	var out []string
	for _, h := range res.HeldBack {
		line := fmt.Sprintf("%s/%s %s %s", strings.TrimPrefix(h.Location, "~/Library/"), h.Name, h.ID, h.Reason)
		if h.Detail != "" {
			line += " (" + h.Detail + ")"
		}
		out = append(out, line)
	}
	return out
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got:\n  %s\nwant:\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// run builds the index and matches.
func (e *menv) run(listings ...Listing) (Result, *Index) {
	e.f.t.Helper()
	ix := e.f.build()
	return Match(ix, e.cat, listings), ix
}

// knowing makes Launch Services know exactly these ids (and Finder).
func knowing(t *testing.T, ids ...string) {
	t.Helper()
	known := map[string]bool{}
	for _, id := range ids {
		known[strings.ToLower(id)] = true
	}
	t.Cleanup(SetLaunchServicesForTest(func(id string) (bool, error) {
		return id == probeID || known[strings.ToLower(id)], nil
	}))
}

func TestMatchTable(t *testing.T) {
	type tc struct {
		name  string
		setup func(e *menv)
		lists func(e *menv) []Listing
		parts []string
		left  []string
		held  []string
		unrd  []string
	}
	cases := []tc{
		{
			// Chrome and its web apps: an id that is the start of another id
			// owns nothing of the other. A web app entry with no app is no
			// leftover, since Chrome owns its leading part.
			name: "chrome and web apps",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Google Chrome.app", "com.google.Chrome")
				e.f.app(e.f.user, "Chrome Apps.localized/Gmail.app", "com.google.Chrome.app.aaaa")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs("com.google.Chrome", "com.google.Chrome.app.aaaa", "com.google.Chrome.app.zzzz")),
					e.list("Saved Application State", dirs("com.google.Chrome.savedState", "com.google.Chrome.app.aaaa.savedState", "com.google.Chrome.app.zzzz.savedState")),
				}
			},
			parts: []string{
				"Application Support/com.google.Chrome support id com.google.Chrome [Google Chrome]",
				"Application Support/com.google.Chrome.app.aaaa support id com.google.Chrome.app.aaaa [Gmail]",
				"Saved Application State/com.google.Chrome.app.aaaa.savedState saved-state id com.google.Chrome.app.aaaa [Gmail]",
				"Saved Application State/com.google.Chrome.savedState saved-state id com.google.Chrome [Google Chrome]",
			},
		},
		{
			// iTerm2 and iTermAI: each gets its own entries, by id and by
			// exact name, and never the other's.
			name: "iterm2 and itermai",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "iTerm.app", "com.googlecode.iterm2")
				e.f.app(e.f.apps, "iTermAI.app", "com.googlecode.iterm2.iTermAI")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs("com.googlecode.iterm2", "com.googlecode.iterm2.iTermAI", "iTerm", "iTerm2", "iTermAI")),
					e.list("Caches", dirs("com.googlecode.iterm2", "com.googlecode.iterm2.iTermAI")),
				}
			},
			parts: []string{
				"Application Support/com.googlecode.iterm2 support id com.googlecode.iterm2 [iTerm]",
				"Application Support/com.googlecode.iterm2.iTermAI support id com.googlecode.iterm2.iTermAI [iTermAI]",
				"Application Support/iTerm support name - [iTerm]",
				"Application Support/iTermAI support name - [iTermAI]",
				"Caches/com.googlecode.iterm2 caches id com.googlecode.iterm2 [iTerm]",
				"Caches/com.googlecode.iterm2.iTermAI caches id com.googlecode.iterm2.iTermAI [iTermAI]",
			},
		},
		{
			name: "two bundles with one bundle id",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "ConnectIQ.app", "com.garmin.connectiq.simulator")
				e.f.app(e.f.apps, "MonkeyMotion.app", "com.garmin.connectiq.simulator")
				e.f.app(e.f.apps, "Solo.app", "com.vendor.solo")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs("com.garmin.connectiq.simulator", "com.vendor.solo")),
					e.list("Caches", dirs("com.garmin.connectiq.simulator")),
				}
			},
			parts: []string{
				"Application Support/com.garmin.connectiq.simulator support id com.garmin.connectiq.simulator [ConnectIQ+MonkeyMotion] shared",
				"Application Support/com.vendor.solo support id com.vendor.solo [Solo]",
				"Caches/com.garmin.connectiq.simulator caches id com.garmin.connectiq.simulator [ConnectIQ+MonkeyMotion] shared",
			},
		},
		{
			// One app installed twice (WhatsApp, and again inside a folder):
			// the id is shared, and the name is not unique so it matches
			// nothing.
			name: "one app installed twice",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "WhatsApp.app", "net.whatsapp.WhatsApp")
				e.f.app(e.f.apps, "WhatsApp.localized/WhatsApp.app", "net.whatsapp.WhatsApp")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("net.whatsapp.WhatsApp", "WhatsApp"))}
			},
			parts: []string{
				"Application Support/net.whatsapp.WhatsApp support id net.whatsapp.WhatsApp [WhatsApp+WhatsApp] shared",
			},
		},
		{
			// A helper app nested in A and also installed alone as B: its data
			// belongs to both.
			name: "nested helper installed on its own",
			setup: func(e *menv) {
				a := e.f.app(e.f.apps, "Logi Options.app", "com.logi.optionsplus")
				e.f.nested(a, "Contents/Library/LoginItems/LogiPluginService.app", "com.logi.pluginservice")
				e.f.app(e.f.util, "LogiPluginService.app", "com.logi.pluginservice")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("com.logi.optionsplus", "com.logi.pluginservice"))}
			},
			parts: []string{
				"Application Support/com.logi.optionsplus support id com.logi.optionsplus [Logi Options]",
				"Application Support/com.logi.pluginservice support id com.logi.pluginservice [Logi Options+LogiPluginService] shared",
			},
		},
		{
			// A nested id that only one app carries is that app's.
			name: "nested id of one app",
			setup: func(e *menv) {
				a := e.f.app(e.f.apps, "Suite.app", "com.vendor.suite")
				e.f.nested(a, "Contents/Library/LoginItems/Agent.app", "com.vendor.suite.agent")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("com.vendor.suite.agent"))}
			},
			parts: []string{"Application Support/com.vendor.suite.agent support id com.vendor.suite.agent [Suite]"},
		},
		{
			// A container named otherwise ties to its app by its metadata. One
			// whose metadata cannot be read matches nothing, is no leftover and
			// is named. One without metadata has no id: its name decides.
			name: "containers",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "WhatsApp.app", "net.whatsapp.WhatsApp")
				e.f.app(e.f.apps, "Other.app", "com.other.app")
				e.f.app(e.f.apps, "Third.app", "com.third.app")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Containers",
					box("desktop.WhatsApp", "NET.WHATSAPP.WHATSAPP"),
					// The name is Other's id; the metadata names WhatsApp: the
					// entry is claimed and is nobody's part.
					box("com.other.app", "net.whatsapp.WhatsApp"),
					[]Candidate{{Name: "com.third.app", IsDir: true, ContainerErr: true}},
					[]Candidate{{Name: "com.unreadable.box", IsDir: true, ContainerErr: true}},
					// Metadata that failed to read gives no container match,
					// whatever id the caller left in the field.
					[]Candidate{{Name: "desktop.Err", IsDir: true, ContainerErr: true, ContainerID: "net.whatsapp.WhatsApp"}},
					// A hidden entry is ignored altogether, unreadable or not.
					[]Candidate{{Name: ".com.hidden.box", IsDir: true, ContainerErr: true}},
					dirs("com.nometa.thing"),
					// A container whose metadata names no installed app: its
					// name has too few parts to be a leftover.
					box("unknown.Thing", "gone.thing"),
				)}
			},
			parts: []string{
				"Containers/com.third.app container id com.third.app [Third]",
				"Containers/desktop.WhatsApp container container net.whatsapp.WhatsApp [WhatsApp]",
			},
			left: []string{"Containers/com.nometa.thing container com.nometa.thing"},
			unrd: []string{"com.third.app", "com.unreadable.box", "desktop.Err"},
		},
		{
			name: "container with a generic id",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Chat Thing.app", "com.github.Electron")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Containers", box("something.else", "com.github.Electron"))}
			},
			parts: []string{"Containers/something.else container name com.github.Electron [Chat Thing] generic"},
		},
		{
			// Names: exact, unique, at least five characters, ASCII, only where
			// the location lists the form, and an id match comes first.
			name: "names",
			setup: func(e *menv) {
				f := e.f
				f.app(f.apps, "Obsidian.app", "md.obsidian")
				f.app(f.apps, "Fork.app", "com.fork.app")
				f.app(f.apps, "Zotero.app", "org.zotero.a")
				f.app(f.user, "Zotero.app", "org.zotero.b")
				f.app(f.apps, "Calendar.app", "com.foo.calendar")
				f.app(f.sys, "Calendar.app", "com.apple.iCal")
				np := f.app(f.apps, "Notes Pro.app", "com.np.app")
				write(f.t, filepath.Join(np, "Contents", "Info.plist"), plist("com.np.app", "NotesPro", "Notes Pro"))
				f.app(f.apps, "Café Reader.app", "com.cafe.reader")
				mkdir(f.t, filepath.Join(f.apps, "Nameless.app", "Contents"))
				f.app(f.apps, "Carrier.app", "com.zzz.carrier")
				ot := f.app(f.apps, "Other Thing.app", "com.q.other")
				write(f.t, filepath.Join(ot, "Contents", "Info.plist"), plist("com.q.other", "com.zzz.carrier", ""))
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs(
						"obsidian", "fork", "Zotero", "Calendar", "NotesPro", "notes pro",
						"Café Reader", "Nameless", "com.zzz.carrier", "Zotero Notes")),
					e.list("Caches", dirs("obsidian")),
					e.list("Logs", dirs("OBSIDIAN"), files("Notes Pro")),
				}
			},
			parts: []string{
				"Application Support/NotesPro support name - [Notes Pro]",
				"Application Support/com.zzz.carrier support id com.zzz.carrier [Carrier]",
				"Application Support/notes pro support name - [Notes Pro]",
				"Application Support/obsidian support name - [Obsidian]",
				"Logs/OBSIDIAN logs name - [Obsidian]",
			},
		},
		{
			// An app that is deeper than it is offered still gets parts. An app
			// without an id gets none, and its name is claimed.
			name: "deep app and app without id",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "A/B/Deeper.app", "com.deep.app")
				mkdir(e.f.t, filepath.Join(e.f.apps, "Steam Game.app", "Contents"))
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("com.deep.app", "Deeper", "Steam Game"))}
			},
			parts: []string{
				"Application Support/Deeper support name - [Deeper]",
				"Application Support/com.deep.app support id com.deep.app [Deeper]",
			},
		},
		{
			name: "generic id as an app's own id",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Electron Thing.app", "com.github.Electron")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("com.github.Electron"))}
			},
			parts: []string{"Application Support/com.github.Electron support name com.github.Electron [Electron Thing] generic"},
		},
		{
			name:  "generic ids with no app",
			setup: func(e *menv) {},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("com.github.Electron", "com.github.Electron.helper", "com.example.Foo.bar", "com.yourcompany.App.x"))}
			},
		},
		{
			// Apple's ids: no parts, no leftovers, even when an installed app
			// nests one, or an app of Apple's has a name.
			name: "apple ids",
			setup: func(e *menv) {
				f := e.f
				f.app(f.apps, "Xcode.app", "com.apple.dt.Xcode")
				f.app(f.sys, "Safari.app", "com.apple.Safari")
				w := f.app(f.apps, "Wrap.app", "com.wrap.app")
				f.nested(w, "Contents/Frameworks/N.framework", "com.apple.nested.thing")
				f.app(f.sys, "Weird.app", "com.foo.systool")
				f.app(f.apps, "Dup.app", "com.foo.systool")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs("com.apple.dt.Xcode", "com.apple.Safari", "com.apple.nested.thing",
						"com.foo.systool", "com.apple.unknown.thing", "com.wrap.app", "Xcode", "Safari", "COM.APPLE.Other.thing")),
					e.list("Containers", dirs("com.apple.Safari", "com.apple.gone.thing")),
					e.list("HTTPStorages", files("com.apple.Safari.binarycookies")),
				}
			},
			parts: []string{"Application Support/com.wrap.app support id com.wrap.app [Wrap]"},
		},
		{
			// The leftover rules, location by location, and the ids that are
			// not leftovers.
			name: "leftovers",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Google Chrome.app", "com.google.Chrome")
				knowing(e.f.t, "com.known.byls", "com.lsknown.suite")
			},
			lists: func(e *menv) []Listing {
				ids := []string{"com.gone.thing"}
				return []Listing{
					e.list("Application Support", dirs(append(ids,
						"gone.thing", "PlainName", "com.known.byls", "com.google.Chrome.helper.x",
						"com.lsknown.suite.sub", "homebrew.mxcl.postgres", "org.swift.swiftpm",
						"com.apple.gone.thing", "com.1password.1password", "COM.Bitwarden.DESKTOP")...)),
					e.list("Caches", dirs("com.gone.thing")),
					e.list("Containers",
						dirs("com.gone.thing"),
						box("B93CAD45-1AE2-4262-A4A2-24BE011FDEDC", "com.gone.thing"),
						box("com.gone.two", "x.y"),
						box("com.gone.three", "com.known.byls"),
						box("com.gone.four", "com.bitwarden.desktop"),
						box("com.gone.five", "com.gone.five"),
					),
					e.list("Application Scripts", dirs("com.gone.thing", "com.1password.1password", "COM.BITWARDEN.DESKTOP")),
					e.list("Saved Application State", dirs("com.gone.thing.savedState"), files("com.gone.file.savedState")),
					e.list("Logs", dirs("com.gone.thing")),
					e.list("HTTPStorages", dirs("com.gone.thing"), files("com.gone.thing.binarycookies"), dirs("com.gone.cookiedir.binarycookies")),
					e.list("WebKit", dirs("com.gone.thing")),
					e.list("LaunchAgents", files("com.kousha.fido-bridge.plist", "com.gone.thing.plist")),
				}
			},
			left: []string{
				"Application Support/COM.Bitwarden.DESKTOP support COM.Bitwarden.DESKTOP protected=password-manager",
				"Application Support/com.1password.1password support com.1password.1password protected=password-manager",
				"Application Support/com.gone.thing support com.gone.thing",
				"Containers/com.gone.five container com.gone.five",
				"Containers/com.gone.four container com.gone.four protected=password-manager",
				"Containers/com.gone.thing container com.gone.thing",
				"Application Scripts/COM.BITWARDEN.DESKTOP scripts COM.BITWARDEN.DESKTOP protected=password-manager",
				"Application Scripts/com.1password.1password scripts com.1password.1password protected=password-manager",
				"Application Scripts/com.gone.thing scripts com.gone.thing",
				"Saved Application State/com.gone.thing.savedState saved-state com.gone.thing",
				"HTTPStorages/com.gone.thing web-data com.gone.thing",
				"HTTPStorages/com.gone.thing.binarycookies web-data com.gone.thing",
				"WebKit/com.gone.thing web-data com.gone.thing",
			},
			// Launch Services is asked last, so an id that only Launch Services
			// knows and that has no evidence is reported as held back (not
			// offered either way) and costs no lookup.
			held: []string{
				"Application Support/com.known.byls com.known.byls no-evidence",
				"Application Support/com.lsknown.suite.sub com.lsknown.suite.sub no-evidence",
			},
		},
		{
			// Case of the name, of the suffix, hidden entries, and a file where
			// a folder is expected and the other way round.
			name: "case, hidden and kinds",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Google Chrome.app", "com.google.Chrome")
				e.f.app(e.f.apps, "Zed.app", "dev.zed.Zed")
				e.f.app(e.f.apps, "Yak.app", "dev.yak.Yak")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support",
						dirs("COM.GOOGLE.CHROME", ".com.google.Chrome", ".com.gone.hidden", "COM.GONE.THING"),
						files("dev.yak.Yak", "com.gone.file"),
						dirs("DEV.ZED.zed")),
					e.list("Containers", dirs("com.gone.thing")),
					e.list("Saved Application State",
						dirs("com.google.Chrome.SAVEDSTATE"),
						files("dev.zed.Zed.savedState"),
						[]Candidate{{Name: "com.gone.link.savedState"}}),
					e.list("LaunchAgents", files("DEV.ZED.ZED.PLIST", "com.gone.x.plist"), dirs("dev.yak.Yak.plist")),
					e.list("HTTPStorages", files("COM.GOOGLE.CHROME.BINARYCOOKIES"), dirs("dev.yak.Yak.binarycookies")),
				}
			},
			parts: []string{
				"Application Support/COM.GOOGLE.CHROME support id com.google.Chrome [Google Chrome]",
				"Application Support/DEV.ZED.zed support id dev.zed.Zed [Zed]",
				"Saved Application State/com.google.Chrome.SAVEDSTATE saved-state id com.google.Chrome [Google Chrome]",
				"HTTPStorages/COM.GOOGLE.CHROME.BINARYCOOKIES web-data id com.google.Chrome [Google Chrome]",
				"LaunchAgents/DEV.ZED.ZED.PLIST launch-agent id dev.zed.Zed [Zed]",
			},
			left: []string{
				"Application Support/COM.GONE.THING support COM.GONE.THING",
				"Containers/com.gone.thing container com.gone.thing",
			},
		},
		{
			// Group and team-id names carry an owner's id behind a prefix and are
			// never leftovers, installed owner or not. The boundaries: only the
			// first part counts, and a team id is ten upper-case letters or digits.
			name: "group and team id names",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "WhatsApp.app", "net.whatsapp.WhatsApp")
				e.f.app(e.f.apps, "1Password.app", "com.1password.1password")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Scripts", dirs(
						"net.whatsapp.WhatsApp",
						"group.net.whatsapp.WhatsApp.shared", "group.net.whatsapp.WhatsApp.private",
						"57T9237FN3.desktop.WhatsApp",
						"2BUA8C4S2C.com.1password", "2BUA8C4S2C.com.1password.something",
						"2BUA8C4S2C.com.1password.browser-support",
						"Group.com.gone.thing", "GROUP.com.gone.thing", "9999999999.com.gone.thing",
						"grouping.com.gone.thing", "ABCDE12345X.com.gone.thing", "ABCDE1234.com.gone.thing",
						"abcde12345.com.gone.thing")),
					e.list("Containers",
						box("com.gone.g1", "group.com.gone.thing"),
						box("com.gone.g2", "ABCDE12345.com.gone.thing"),
						box("com.gone.g3", "ABCDE1234.com.gone.thing")),
				}
			},
			parts: []string{"Application Scripts/net.whatsapp.WhatsApp scripts id net.whatsapp.WhatsApp [WhatsApp]"},
			left: []string{
				"Containers/com.gone.g3 container com.gone.g3",
				"Application Scripts/ABCDE1234.com.gone.thing scripts ABCDE1234.com.gone.thing",
				"Application Scripts/ABCDE12345X.com.gone.thing scripts ABCDE12345X.com.gone.thing",
				"Application Scripts/abcde12345.com.gone.thing scripts abcde12345.com.gone.thing",
				"Application Scripts/grouping.com.gone.thing scripts grouping.com.gone.thing",
			},
		},
		{
			// A container named after app A whose metadata names another id is
			// nobody's part, installed or not, Apple's or not. The same id in
			// another case, or no metadata, is A's.
			name: "container name against metadata",
			setup: func(e *menv) {
				for i, id := range []string{"com.a.app", "com.b.app", "com.c.app", "com.d.app", "com.e.app", "com.f.app"} {
					e.f.app(e.f.apps, fmt.Sprintf("App%d.app", i), id)
				}
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Containers",
					box("com.a.app", "com.b.app"),           // metadata names an installed app
					box("com.c.app", "com.gone.nowhere"),    // metadata names nothing installed
					box("com.d.app", "COM.D.APP"),           // same id, other case
					dirs("com.e.app"),                       // no metadata
					box("com.f.app", "com.apple.Safari"),    // metadata names Apple
					box("com.gone.apl", "com.apple.nobody"), // no app carries the Apple id
				)}
			},
			parts: []string{
				"Containers/com.d.app container id com.d.app [App3]",
				"Containers/com.e.app container id com.e.app [App4]",
			},
		},
		{
			// A location listed twice, and one name listed twice. Identical
			// copies are one entry; copies that differ are claimed with no part
			// and no leftover; any unreadable copy is named.
			name: "duplicates",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Foo.app", "com.foo.app")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs("com.foo.app", "com.gone.thing")),
					e.list("Application Support", dirs("com.foo.app", "com.gone.thing"), []Candidate{
						{Name: "com.gone.k", IsDir: true}, {Name: "com.gone.k", IsFile: true},
						{Name: "COM.GONE.TWO", IsDir: true}, {Name: "com.gone.two", IsDir: true},
					}),
					e.list("Containers", dirs("com.gone.thing"),
						[]Candidate{{Name: "com.gone.box", IsDir: true, ContainerErr: true}, {Name: "com.gone.box", IsDir: true}},
						[]Candidate{{Name: "com.gone.same", IsDir: true, ContainerErr: true}, {Name: "com.gone.same", IsDir: true, ContainerErr: true}},
						// The unreadable copy is the second one.
						[]Candidate{{Name: "com.gone.rev", IsDir: true}, {Name: "com.gone.rev", IsDir: true, ContainerErr: true}},
						box("com.foo.app", ""), box("com.foo.app", "x.y")),
				}
			},
			parts: []string{"Application Support/com.foo.app support id com.foo.app [Foo]"},
			left: []string{
				"Application Support/com.gone.thing support com.gone.thing",
				"Containers/com.gone.thing container com.gone.thing",
			},
			unrd: []string{"com.gone.box", "com.gone.rev", "com.gone.same"},
		},
		{
			// A helper or extension of a protected app is protected too. An id
			// that merely starts with the same letters is not.
			name:  "protected helpers",
			setup: func(e *menv) {},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs("com.1password.1password.helper", "com.1password.1passwordx", "COM.1PASSWORD.1PASSWORD.Ext.x")),
					e.list("Containers",
						box("COM.BITWARDEN.DESKTOP.safari", ""),
						box("com.gone.box", "com.bitwarden.desktop.safari")),
					e.list("Application Scripts", dirs("com.1password.1password.helper", "com.1password.1passwordx", "COM.1PASSWORD.1PASSWORD.Ext.x")),
				}
			},
			left: []string{
				"Application Support/COM.1PASSWORD.1PASSWORD.Ext.x support COM.1PASSWORD.1PASSWORD.Ext.x protected=password-manager",
				"Application Support/com.1password.1password.helper support com.1password.1password.helper protected=password-manager",
				"Application Support/com.1password.1passwordx support com.1password.1passwordx",
				"Containers/COM.BITWARDEN.DESKTOP.safari container COM.BITWARDEN.DESKTOP.safari protected=password-manager",
				"Containers/com.gone.box container com.gone.box protected=password-manager",
				"Application Scripts/COM.1PASSWORD.1PASSWORD.Ext.x scripts COM.1PASSWORD.1PASSWORD.Ext.x protected=password-manager",
				"Application Scripts/com.1password.1password.helper scripts com.1password.1password.helper protected=password-manager",
				"Application Scripts/com.1password.1passwordx scripts com.1password.1passwordx",
			},
		},
		{
			// An id that is a leading part of an installed id (bundle, nested or
			// running) is no leftover; one that only starts the same is.
			name: "leading part of an installed id",
			setup: func(e *menv) {
				a := e.f.app(e.f.apps, "IntelliJ CE.app", "com.jetbrains.intellij.ce")
				e.f.nested(a, "Contents/Library/LoginItems/Agent.app", "com.vendor.suite.agent")
				e.f.t.Cleanup(SetRunningIDsForTest(func() ([]string, bool, error) {
					return []string{"com.run.daemon.sub"}, true, nil
				}))
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs(
					"com.jetbrains.intellij", "COM.JETBRAINS.INTELLIJ", "com.vendor.suite", "com.run.daemon",
					"com.jetbrains.intell", "com.jetbrains.intellij2", "com.vendor.suite.agent.x")),
					e.list("Application Scripts", dirs("com.jetbrains.intell", "com.jetbrains.intellij2"))}
			},
			left: []string{
				"Application Support/com.jetbrains.intell support com.jetbrains.intell",
				"Application Support/com.jetbrains.intellij2 support com.jetbrains.intellij2",
				"Application Scripts/com.jetbrains.intell scripts com.jetbrains.intell",
				"Application Scripts/com.jetbrains.intellij2 scripts com.jetbrains.intellij2",
			},
		},
		{
			// A name that an app writes with non-ASCII characters blocks the name
			// match of an ASCII app whose name is the same once reduced.
			name: "non-ASCII look-alike names",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Café Reader.app", "com.cafe.reader")
				e.f.app(e.f.apps, "Caf Reader.app", "com.caf.reader")
				e.f.app(e.f.apps, "Zotero.app", "org.zotero.a")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("Caf Reader", "Zotero"))}
			},
			parts: []string{"Application Support/Zotero support name - [Zotero]"},
		},
		{
			name: "name of exactly five characters, and ids that differ only in case",
			setup: func(e *menv) {
				e.f.app(e.f.apps, "Slack.app", "com.tinyspeck.slackmacgap")
				e.f.app(e.f.apps, "Alpha.app", "com.Foo.Bar")
				e.f.app(e.f.apps, "Beta.app", "com.foo.bar")
			},
			lists: func(e *menv) []Listing {
				return []Listing{e.list("Application Support", dirs("Slack", "com.FOO.bar"))}
			},
			parts: []string{
				"Application Support/Slack support name - [Slack]",
				"Application Support/com.FOO.bar support id com.Foo.Bar [Alpha+Beta] shared",
			},
		},
		{
			// Evidence of an app: an entry of part container, scripts or saved-state
			// carrying exactly the id, in any case. Without it the id is held back,
			// also when only a container's metadata names it.
			name:  "evidence",
			setup: func(e *menv) {},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs(
						"com.ev.cont", "com.ev.scr", "com.ev.sav", "COM.EV.CASE", "com.noev.a", "com.ev.meta", "com.ev.file")),
					e.list("Containers", dirs("com.ev.cont"),
						box("B93CAD45-1AE2-4262-A4A2-24BE011FDEDC", "com.ev.meta")),
					e.list("Application Scripts", dirs("com.ev.scr", "com.ev.case")),
					e.list("Saved Application State", dirs("com.ev.sav.savedState"), files("com.ev.file.savedState")),
					e.list("HTTPStorages", dirs("com.ev.cont", "com.noev.b", "com.ev.meta")),
					e.list("WebKit", dirs("com.ev.scr", "com.noev.c")),
				}
			},
			left: []string{
				"Application Support/COM.EV.CASE support COM.EV.CASE",
				"Application Support/com.ev.cont support com.ev.cont",
				"Application Support/com.ev.sav support com.ev.sav",
				"Application Support/com.ev.scr support com.ev.scr",
				"Containers/com.ev.cont container com.ev.cont",
				"Application Scripts/com.ev.case scripts com.ev.case",
				"Application Scripts/com.ev.scr scripts com.ev.scr",
				"Saved Application State/com.ev.sav.savedState saved-state com.ev.sav",
				"HTTPStorages/com.ev.cont web-data com.ev.cont",
				"WebKit/com.ev.scr web-data com.ev.scr",
			},
			held: []string{
				"Application Support/com.ev.file com.ev.file no-evidence",
				"Application Support/com.ev.meta com.ev.meta no-evidence",
				"Application Support/com.noev.a com.noev.a no-evidence",
				"HTTPStorages/com.ev.meta com.ev.meta no-evidence",
				"HTTPStorages/com.noev.b com.noev.b no-evidence",
				"WebKit/com.noev.c com.noev.c no-evidence",
			},
		},
		{
			// Games without a bundle id: data that carries a word of the app's
			// file name is held back, with the app named. A system app without an
			// id, and apps whose words are short or filler, hold nothing back.
			name: "apps without an id",
			setup: func(e *menv) {
				f := e.f
				mkdir(f.t, filepath.Join(f.apps, "Frostpunk.app", "Contents"))
				mkdir(f.t, filepath.Join(f.apps, "Total War ROME II.app", "Contents"))
				mkdir(f.t, filepath.Join(f.apps, "Crusader Kings III.app", "Contents"))
				mkdir(f.t, filepath.Join(f.apps, "The Pro Game.app", "Contents"))
				mkdir(f.t, filepath.Join(f.apps, "Mac Plus Desktop Free.app", "Contents"))
				mkdir(f.t, filepath.Join(f.apps, "Go 2.app", "Contents"))
				mkdir(f.t, filepath.Join(f.sys, "Rocket.app", "Contents"))
				f.app(f.apps, "Real.app", "com.vendor.real")
			},
			lists: func(e *menv) []Listing {
				return []Listing{
					e.list("Application Support", dirs(
						"com.11bitstudios.frostpunk", "com.sega.mac.rome2", "com.feralinteractive.rome2tw",
						"com.paradox.crusaderkings3", "com.gone.game", "com.gone.rocket", "com.gone.progame",
						"com.gone.plusfree", "com.gone.go2", "com.frostpunk.nothing", "com.gone.kingsx")),
					e.list("Application Scripts", dirs(
						"com.11bitstudios.frostpunk", "com.sega.mac.rome2", "com.feralinteractive.rome2tw",
						"com.paradox.crusaderkings3", "com.gone.game", "com.gone.rocket", "com.gone.progame",
						"com.gone.plusfree", "com.gone.go2", "com.gone.kingsx")),
					e.list("Saved Application State", dirs("com.sega.mac.rome2.savedState")),
				}
			},
			left: []string{
				"Application Support/com.gone.game support com.gone.game",
				"Application Support/com.gone.go2 support com.gone.go2",
				"Application Support/com.gone.plusfree support com.gone.plusfree",
				"Application Support/com.gone.progame support com.gone.progame",
				"Application Support/com.gone.rocket support com.gone.rocket",
				"Application Scripts/com.gone.game scripts com.gone.game",
				"Application Scripts/com.gone.go2 scripts com.gone.go2",
				"Application Scripts/com.gone.plusfree scripts com.gone.plusfree",
				"Application Scripts/com.gone.progame scripts com.gone.progame",
				"Application Scripts/com.gone.rocket scripts com.gone.rocket",
			},
			held: []string{
				"Application Support/com.11bitstudios.frostpunk com.11bitstudios.frostpunk no-id-app (Frostpunk)",
				"Application Support/com.feralinteractive.rome2tw com.feralinteractive.rome2tw no-id-app (Total War ROME II)",
				"Application Support/com.frostpunk.nothing com.frostpunk.nothing no-id-app (Frostpunk)",
				"Application Support/com.gone.kingsx com.gone.kingsx no-id-app (Crusader Kings III)",
				"Application Support/com.paradox.crusaderkings3 com.paradox.crusaderkings3 no-id-app (Crusader Kings III)",
				"Application Support/com.sega.mac.rome2 com.sega.mac.rome2 no-id-app (Total War ROME II)",
				"Application Scripts/com.11bitstudios.frostpunk com.11bitstudios.frostpunk no-id-app (Frostpunk)",
				"Application Scripts/com.feralinteractive.rome2tw com.feralinteractive.rome2tw no-id-app (Total War ROME II)",
				"Application Scripts/com.gone.kingsx com.gone.kingsx no-id-app (Crusader Kings III)",
				"Application Scripts/com.paradox.crusaderkings3 com.paradox.crusaderkings3 no-id-app (Crusader Kings III)",
				"Application Scripts/com.sega.mac.rome2 com.sega.mac.rome2 no-id-app (Total War ROME II)",
				"Saved Application State/com.sega.mac.rome2.savedState com.sega.mac.rome2 no-id-app (Total War ROME II)",
			},
		},
		{
			// The table decides, not the caller: a listing that claims forms or
			// a leftover search the table does not have is read by the table's
			// row, and an unknown location is ignored.
			name:  "the table decides",
			setup: func(e *menv) {},
			lists: func(e *menv) []Listing {
				forged := e.list("Caches", dirs("com.gone.thing"))
				forged.Location.Leftovers = true
				forged.Location.Forms = append(forged.Location.Forms, catalogue.AppForm{Kind: catalogue.FormName})
				return []Listing{
					forged,
					{Location: catalogue.AppLocation{Location: "~/Library/Nowhere", Part: "support", Leftovers: true,
						Forms: []catalogue.AppForm{{Kind: catalogue.FormID}}}, Entries: dirs("com.gone.thing")},
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newMenv(t)
			c.setup(e)
			res, ix := e.run(c.lists(e)...)
			if !ix.Complete() {
				t.Fatalf("index incomplete: %v", ix.Incomplete())
			}
			same(t, "parts", partLines(ix, res), c.parts)
			same(t, "leftovers", leftLines(res), c.left)
			same(t, "held back", heldLines(res), c.held)
			same(t, "unreadable", res.Unreadable, c.unrd)
			if len(res.LeftoversOff) != 0 {
				t.Errorf("leftovers off: %v", res.LeftoversOff)
			}
		})
	}
}

// Parts and leftovers of one run, reused by the tests below.
func incompleteListings(e *menv) []Listing {
	return []Listing{
		e.list("Application Support", dirs("com.google.Chrome", "com.gone.thing", "com.noev.thing")),
		e.list("Containers", dirs("com.gone.thing")),
	}
}

// An index that is not complete gives no leftovers, says why, and asks Launch
// Services nothing more. The parts are what they are with a complete index.
func TestIncompleteIndexNoLeftovers(t *testing.T) {
	e := newMenv(t)
	e.f.app(e.f.apps, "Google Chrome.app", "com.google.Chrome")
	res, ix := e.run(incompleteListings(e)...)
	wantParts := partLines(ix, res)
	same(t, "complete run", leftLines(res), []string{
		"Application Support/com.gone.thing support com.gone.thing",
		"Containers/com.gone.thing container com.gone.thing",
	})
	same(t, "complete run held back", heldLines(res), []string{"Application Support/com.noev.thing com.noev.thing no-evidence"})

	var calls int32
	t.Cleanup(SetRunningIDsForTest(func() ([]string, bool, error) { return nil, false, nil }))
	t.Cleanup(SetLaunchServicesForTest(func(id string) (bool, error) {
		if id != probeID {
			atomic.AddInt32(&calls, 1)
		}
		return id == probeID, nil
	}))
	ix = e.f.build()
	if ix.Complete() {
		t.Fatal("the index is complete")
	}
	res = Match(ix, e.cat, incompleteListings(e))
	if len(res.HeldBack) != 0 {
		t.Errorf("held back with an incomplete index: %v", heldLines(res))
	}
	if len(res.Leftovers) != 0 || len(res.LeftoversOff) == 0 || !strings.Contains(strings.Join(res.LeftoversOff, "\n"), "running programs") {
		t.Errorf("leftovers %v, off %v", res.Leftovers, res.LeftoversOff)
	}
	same(t, "parts", partLines(ix, res), wantParts)
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("Launch Services was asked %d times about an index that is not complete", n)
	}

	// The same when the process list cannot be read at all.
	t.Cleanup(SetRunningIDsForTest(func() ([]string, bool, error) { return nil, false, errors.New("no list") }))
	ix = e.f.build()
	res = Match(ix, e.cat, incompleteListings(e))
	if len(res.Leftovers) != 0 || len(res.LeftoversOff) == 0 {
		t.Errorf("leftovers %v, off %v", res.Leftovers, res.LeftoversOff)
	}
	same(t, "parts", partLines(ix, res), wantParts)
}

// Launch Services failing during the leftover lookups: the index flips to
// incomplete, every leftover decided so far is dropped, the parts stay.
func TestLaunchServicesFailureDuringLookups(t *testing.T) {
	e := newMenv(t)
	e.f.app(e.f.apps, "Google Chrome.app", "com.google.Chrome")
	failing := false
	t.Cleanup(SetLaunchServicesForTest(func(id string) (bool, error) {
		if id == probeID {
			return true, nil
		}
		// The first orphan is answered, the second one fails.
		if failing && id == "com.gone.second" {
			return false, errors.New("boom")
		}
		return false, nil
	}))
	ix := e.f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	lists := []Listing{
		e.list("Application Support", dirs("com.google.Chrome", "com.gone.first", "com.gone.second", "com.noev.x")),
		e.list("Containers", dirs("com.gone.first", "com.gone.second")),
	}
	res := Match(ix, e.cat, lists)
	if len(res.Leftovers) != 4 || len(res.HeldBack) != 1 || len(res.LeftoversOff) != 0 {
		t.Fatalf("baseline: %v off %v", leftLines(res), res.LeftoversOff)
	}
	wantParts := partLines(ix, res)

	failing = true
	ix = e.f.build()
	res = Match(ix, e.cat, lists)
	if len(res.Leftovers) != 0 || len(res.HeldBack) != 0 {
		t.Errorf("leftovers after a failure: %v, held back %v", leftLines(res), heldLines(res))
	}
	if len(res.LeftoversOff) == 0 || !strings.Contains(strings.Join(res.LeftoversOff, "\n"), "Launch Services failed") {
		t.Errorf("off: %v", res.LeftoversOff)
	}
	same(t, "parts", partLines(ix, res), wantParts)
}

// The output is the same whatever the order of the listings and of the entries
// inside them, and it follows the order of the table, then the names.
func TestMatchDeterministicOrder(t *testing.T) {
	e := newMenv(t)
	e.f.app(e.f.apps, "Google Chrome.app", "com.google.Chrome")
	e.f.app(e.f.apps, "Obsidian.app", "md.obsidian")
	e.f.app(e.f.apps, "ConnectIQ.app", "com.garmin.connectiq.simulator")
	e.f.app(e.f.apps, "MonkeyMotion.app", "com.garmin.connectiq.simulator")
	build := func() []Listing {
		return []Listing{
			e.list("LaunchAgents", files("com.google.Chrome.plist", "com.kousha.fido-bridge.plist")),
			e.list("WebKit", dirs("com.gone.b", "com.gone.a")),
			e.list("Application Support", dirs("com.garmin.connectiq.simulator", "obsidian", "com.google.Chrome", "com.gone.z", "com.gone.a")),
			e.list("Containers", box("com.gone.c", ""), box("desktop.X", "com.google.Chrome"), []Candidate{{Name: "com.bad.one", IsDir: true, ContainerErr: true}}),
			e.list("Caches", dirs("md.obsidian", "com.google.Chrome")),
			e.list("HTTPStorages", dirs("com.gone.h"), files("com.google.Chrome.binarycookies")),
		}
	}
	ix := e.f.build()
	want := Match(ix, e.cat, build())
	if len(want.Parts) == 0 || len(want.Leftovers) == 0 || len(want.Unreadable) == 0 || len(want.HeldBack) < 3 {
		t.Fatalf("the test has nothing to order: %+v", want)
	}
	// Table order, then name.
	var order []string
	for _, p := range want.Parts {
		order = append(order, strings.TrimPrefix(p.Location, "~/Library/")+"/"+p.Name)
	}
	same(t, "order", order, []string{
		"Application Support/com.garmin.connectiq.simulator",
		"Application Support/com.google.Chrome",
		"Application Support/obsidian",
		"Caches/com.google.Chrome",
		"Caches/md.obsidian",
		"Containers/desktop.X",
		"HTTPStorages/com.google.Chrome.binarycookies",
		"LaunchAgents/com.google.Chrome.plist",
	})
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 25; i++ {
		ls := build()
		rng.Shuffle(len(ls), func(a, b int) { ls[a], ls[b] = ls[b], ls[a] })
		for _, l := range ls {
			rng.Shuffle(len(l.Entries), func(a, b int) { l.Entries[a], l.Entries[b] = l.Entries[b], l.Entries[a] })
		}
		if got := Match(ix, e.cat, ls); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d differs:\n got %+v\nwant %+v", i, got, want)
		}
	}
}

// Match copes with nothing: no listings, an absent index or catalogue.
func TestMatchEmptyInputs(t *testing.T) {
	e := newMenv(t)
	ix := e.f.build()
	if res := Match(ix, e.cat, nil); len(res.Parts)+len(res.Leftovers)+len(res.LeftoversOff)+len(res.Unreadable) != 0 {
		t.Errorf("nothing in, something out: %+v", res)
	}
	if res := Match(nil, e.cat, nil); len(res.LeftoversOff) == 0 {
		t.Errorf("no index: %+v", res)
	}
	if res := Match(ix, nil, nil); len(res.LeftoversOff) == 0 {
		t.Errorf("no catalogue: %+v", res)
	}
}

// Part.Apps are positions in Index.Apps(), and they are ascending.
func TestPartAppsArePositions(t *testing.T) {
	e := newMenv(t)
	e.f.app(e.f.apps, "Aaa.app", "com.one.aaa")
	e.f.app(e.f.apps, "Zzz.app", "com.two.zzz")
	e.f.app(e.f.apps, "Mmm.app", "com.one.aaa")
	res, ix := e.run(e.list("Application Support", dirs("com.one.aaa", "com.two.zzz")))
	apps := ix.Apps()
	if len(res.Parts) != 2 {
		t.Fatalf("%+v", res.Parts)
	}
	p := res.Parts[0]
	if len(p.Apps) != 2 || p.Apps[0] >= p.Apps[1] || apps[p.Apps[0]].Name != "Aaa" || apps[p.Apps[1]].Name != "Mmm" || !p.Shared {
		t.Errorf("shared part: %+v", p)
	}
	if q := res.Parts[1]; len(q.Apps) != 1 || apps[q.Apps[0]].Name != "Zzz" || q.Shared {
		t.Errorf("single part: %+v", q)
	}
}

func TestIsPrefixOfInstalled(t *testing.T) {
	f := newFake(t)
	a := f.app(f.apps, "Suite.app", "com.foo.bar.helper")
	f.nested(a, "Contents/Library/LoginItems/Agent.app", "com.vendor.suite.agent")
	t.Cleanup(SetRunningIDsForTest(func() ([]string, bool, error) {
		return []string{"com.run.daemon.sub"}, true, nil
	}))
	ix := f.build()
	for id, want := range map[string]bool{
		"com.foo.bar":             true,  // leading part of a bundle id
		"COM.FOO":                 true,  // case-insensitive, two parts or fewer too
		"com.foo.bar.helper":      false, // not a prefix of itself
		"com.foo.barbaz":          false, // a prefix only at a dot
		"com.foo.ba":              false,
		"com.foo.bar.helper.more": false,
		"com.vendor.suite":        true, // leading part of a nested id
		"com.run.daemon":          true, // leading part of a running id
		"com.run":                 true,
		"com.other":               false,
		"":                        false,
	} {
		if got := ix.IsPrefixOfInstalled(id); got != want {
			t.Errorf("IsPrefixOfInstalled(%q) = %v, want %v", id, got, want)
		}
	}
}

// Launch Services is asked last: names without evidence cost no lookup, and an
// id with evidence costs what it always did (Installed for the id, then the
// leading part com.gone for HasPrefixOwner), once however many entries carry it.
func TestLaunchServicesAskedLast(t *testing.T) {
	e := newMenv(t)
	e.f.app(e.f.apps, "Google Chrome.app", "com.google.Chrome")
	var calls int32
	t.Cleanup(SetLaunchServicesForTest(func(id string) (bool, error) {
		if id != probeID {
			atomic.AddInt32(&calls, 1)
		}
		return id == probeID, nil
	}))
	ix := e.f.build()
	var names []string
	for i := 0; i < 5000; i++ {
		names = append(names, fmt.Sprintf("com.bulk.n%04d", i))
	}
	res := Match(ix, e.cat, []Listing{e.list("Application Support", dirs(names...))})
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("%d Launch Services lookups for 5000 names without evidence", n)
	}
	if len(res.Leftovers) != 0 || len(res.HeldBack) != 5000 || len(res.LeftoversOff) != 0 {
		t.Errorf("leftovers %d, held back %d, off %v", len(res.Leftovers), len(res.HeldBack), res.LeftoversOff)
	}
	for _, h := range res.HeldBack {
		if h.Reason != HeldNoEvidence {
			t.Fatalf("%+v", h)
		}
	}

	// An id with evidence, among the same 5000 names: two lookups, however
	// many entries carry it.
	res = Match(ix, e.cat, []Listing{
		e.list("Application Support", dirs(names...), dirs("com.gone.thing")),
		e.list("Containers", dirs("com.gone.thing")),
		e.list("WebKit", dirs("com.gone.thing")),
	})
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Errorf("%d lookups for one id with evidence, want 2 (the id and its leading part)", n)
	}
	same(t, "leftovers", leftLines(res), []string{
		"Application Support/com.gone.thing support com.gone.thing",
		"Containers/com.gone.thing container com.gone.thing",
		"WebKit/com.gone.thing web-data com.gone.thing",
	})
	if len(res.HeldBack) != 5000 {
		t.Errorf("held back %d", len(res.HeldBack))
	}
}
