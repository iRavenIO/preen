package updates

// What stands in the way of an update before and during it, with
// stand-ins for the running programs.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/memory"
)

// strictAs is signedAs that also looks at the program inside the app: changed,
// the signature no longer fits.
func strictAs(ctx context.Context, path string) (signed, error) {
	s, err := signedAs(ctx, path)
	if b, rerr := os.ReadFile(filepath.Join(path, nestedProgram)); rerr == nil && string(b) != "nested" {
		s.facts.Kind, s.facts.Valid = codesig.Broken, false
	}
	return s, err
}

const nestedProgram = "Contents/Helpers/nested"

// A program inside the new app is exchanged after the preparation. The quick
// check cannot see it; the strict one at the final place does.
func TestReplaceNestedProgramChanged(t *testing.T) {
	for _, at := range []string{"", "quit", "before-swap", "swapped"} {
		t.Run(at, func(t *testing.T) {
			u := newRep(t)
			change := func() {
				path := u.p.Path
				if at == "swapped" {
					path = u.installed
				}
				write(t, filepath.Join(path, nestedProgram), []byte("hostile"), 0o755)
			}
			if at == "" {
				change()
			} else {
				u.stage(at, change)
			}
			got := u.replace()
			u.unchanged(t, got, ReasonChanged)
			if u.swaps != 2 || !got.Reopened {
				t.Errorf("%+v swaps %d", got, u.swaps)
			}
		})
	}
}

func TestReplaceLastCheckFails(t *testing.T) {
	for name, check := range map[string]func(context.Context, string) (signed, error){
		"error": func(context.Context, string) (signed, error) { return signed{}, errors.New("no") },
		"other hash": func(context.Context, string) (signed, error) {
			return signed{facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true, CDHash: "other"}, team: theTeam}, nil
		},
		"other team": func(context.Context, string) (signed, error) {
			return signed{facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true, CDHash: "cd200"}, team: "TEAMBBBBBB"}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newRep(t)
			u.r.strict = check
			u.unchanged(t, u.replace(), ReasonChanged)
		})
	}
}

// When the old app cannot be put back, the end is unknown and nothing is lost.
func TestReplaceLastCheckFailsAndNoWayBack(t *testing.T) {
	u := newRep(t)
	u.r.strict = func(context.Context, string) (signed, error) { return signed{}, errors.New("no") }
	u.r.swap = func(a int, an string, b int, bn string) error {
		if u.swaps++; u.swaps > 1 {
			return errors.New("no")
		}
		return swapNames(a, an, b, bn)
	}
	u.keeps(t, u.replace())
	if len(u.trash.got) != 0 {
		t.Error("trashed")
	}
}

func TestBlockedBy(t *testing.T) {
	a := App{Path: "/Applications/Tool.app", BundleID: appID}
	refusal := &memory.Refusal{Reason: memory.UninstallRefused}
	own := memory.SetMember{PID: 1, BundlePath: a.Path, Kind: memory.MemberOther}
	other := memory.SetMember{PID: 2, BundlePath: "/Users/x/Tool.app", Kind: memory.MemberOther, Matched: memory.MatchOwner}
	yes := func(string) bool { return true }
	for name, c := range map[string]struct {
		apps      fakeApps
		protected func(string) bool
		want      Reason
	}{
		"nothing":               {fakeApps{}, nil, ""},
		"runs, can be asked":    {fakeApps{running: []memory.SetMember{own}}, nil, ""},
		"background":            {fakeApps{running: []memory.SetMember{own}, refusal: refusal}, nil, ReasonBackground},
		"another copy":          {fakeApps{running: []memory.SetMember{other}, refusal: refusal}, nil, ReasonOtherCopy},
		"protected":             {fakeApps{running: []memory.SetMember{own}}, yes, ReasonProtected},
		"protected, not open":   {fakeApps{refusal: refusal}, yes, ""},
		"refusal, nothing runs": {fakeApps{refusal: refusal}, nil, ""},
	} {
		r := NewReplaceDeps(&c.apps, noLog{}, nil, nil, c.protected)
		if got := BlockedBy(context.Background(), r, a); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A protected app that is not open is updated: nothing has to be quit.
func TestReplaceProtectedNotRunning(t *testing.T) {
	u := newRep(t)
	u.apps.running = nil
	u.apps.refusal = &memory.Refusal{Reason: memory.UninstallRefused}
	if got := u.replace(); got.State != StateInstalled || u.apps.quits != 0 {
		t.Errorf("%+v %d", got, u.apps.quits)
	}
}

// refuses is a fakeApps whose quit finds another set and asks nothing.
type refuses struct{ *fakeApps }

func (r refuses) Quit(context.Context, memory.Logger, memory.UninstallApp, memory.UninstallOptions) (memory.UninstallResult, error) {
	r.running = []memory.SetMember{{PID: 9, BundlePath: "/elsewhere/Tool.app", Kind: memory.MemberApplication}}
	return memory.UninstallResult{State: memory.StateRefused}, nil
}

func TestReplaceQuitAsksNothing(t *testing.T) {
	u := newRep(t)
	u.r.apps = refuses{u.apps}
	u.unchanged(t, u.replace(), ReasonOtherCopy)
}

// Still running is said only when a quit was asked.
func TestReplaceStartsWithoutAQuit(t *testing.T) {
	u := newRep(t)
	u.apps.running = nil
	u.stage("journal", func() { u.apps.running = u.main() })
	u.unchanged(t, u.replace(), ReasonChanged)
}

// An app of the menu bar inside the app ran alone: it is opened again.
func TestReplaceReopensNestedApp(t *testing.T) {
	for name, c := range map[string]struct {
		set            func(u *rep)
		state          string
		reopened       bool
		opensTheAppToo bool
		mainRunsAsWell bool
	}{
		"installed":    {func(*rep) {}, StateInstalled, true, false, false},
		"unchanged":    {func(u *rep) { u.trash.err = errors.New("no") }, StateUnchanged, true, false, false},
		"open fails":   {func(u *rep) { u.openErr = errors.New("no") }, StateInstalled, false, false, false},
		"with the app": {func(*rep) {}, StateInstalled, true, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			u := newRep(t)
			inside := memory.SetMember{PID: 8, BundlePath: u.installed + "/Contents/Library/LoginItems/Menu.app",
				BundleID: appID + ".menu", Kind: memory.MemberApplication}
			u.apps.running = []memory.SetMember{inside}
			want := []string{inside.BundleID}
			if c.mainRunsAsWell {
				u.apps.running = append(u.main(), inside)
				want = []string{appID}
			}
			c.set(u)
			got := u.replace()
			if got.State != c.state || !got.Ran || got.Reopened != c.reopened || !slices.Equal(u.opened, want) {
				t.Errorf("%+v %v", got, u.opened)
			}
		})
	}
}

func TestLockedAndBrokenAreSaidBeforeTheDownload(t *testing.T) {
	t.Run("locked", func(t *testing.T) {
		u := newUpdate(t)
		u.newApp()
		u.zipped()
		if err := exec.Command("/usr/bin/chflags", "uchg", u.installed).Run(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { exec.Command("/usr/bin/chflags", "nouchg", u.installed).Run() })
		u.refused(ReasonLocked)
		if u.asked != 0 {
			t.Error("downloaded")
		}
	})
	t.Run("broken", func(t *testing.T) {
		u := newUpdate(t)
		u.newApp()
		u.zipped()
		u.d.verify = func(context.Context, string) (signed, error) {
			return signed{facts: codesig.Facts{Kind: codesig.Broken}, team: theTeam}, nil
		}
		u.refused(ReasonBroken)
		if u.asked != 0 {
			t.Error("downloaded")
		}
	})
	t.Run("proxy", func(t *testing.T) {
		u := newUpdate(t)
		u.offer("Tool.zip", make([]byte, 100))
		u.d.client.proxied = func() bool { return true }
		u.refused(ReasonProxy)
		if u.asked != 0 {
			t.Error("asked")
		}
	})
	t.Run("too large", func(t *testing.T) {
		u := newUpdate(t)
		u.offer("Tool.zip", make([]byte, 100))
		u.serve = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "5000000")
		}
		u.refused(ReasonWrongFile)
	})
}

// The new app gets the name of the installed one, in the work folder.
func TestNewAppTakesTheName(t *testing.T) {
	for _, name := range []string{"Tool 3.app", "TOOL.app"} {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			makeApp(t, filepath.Join(u.stageDir, name), program(cpuArm))
			u.zipped()
			p := u.good(t)
			defer p.Close()
			list, err := os.ReadDir(filepath.Dir(p.Path))
			if filepath.Base(p.Path) != "Tool.app" || err != nil || len(list) != 1 || list[0].Name() != "Tool.app" {
				t.Error(p.Path, list, err)
			}
		})
	}
	t.Run("the name is taken", func(t *testing.T) {
		u := newUpdate(t)
		makeApp(t, filepath.Join(u.stageDir, "Tool 3.app"), program(cpuArm))
		makeApp(t, filepath.Join(u.stageDir, "Tool.app"), program(cpuArm), "CFBundleIdentifier", "com.example.else")
		u.zipped()
		u.refused(ReasonUnsafeContent)
	})
}

func TestProxyStopsEveryRequest(t *testing.T) {
	asked := 0
	c, s := newTest(t, func(http.ResponseWriter, *http.Request) { asked++ })
	c.proxied = func() bool { return true }
	looked := 0
	lookup := c.lookup
	c.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) { looked++; return lookup(ctx, host) }
	_, ferr := c.Feed(t.Context(), base+"/feed")
	aerr := c.Archive(t.Context(), base+"/a.zip", 1, io.Discard, nil)
	m := newMac(t)
	m.sparkle("one", "9", base+"/feed")
	m.sparkle("two", "9", base+"/other")
	list, cerr := check(t.Context(), c, m.system(), nil)
	for _, err := range []error{ferr, aerr, cerr} {
		if !errors.Is(err, ErrProxy) {
			t.Error(err)
		}
	}
	if asked != 0 || looked != 0 || len(s.dialed) != 0 || len(list.Apps) != 0 {
		t.Error("something was sent", asked, looked, s.dialed, list.Apps)
	}
	// The settings of this Mac are only read; what they are is not asserted.
	t.Log(systemProxy())
}

// The app is open in another account of the Mac: nothing here can ask it.
func TestBlockedByAnotherUser(t *testing.T) {
	a := App{Path: "/Applications/Tool.app", BundleID: appID}
	for uid, want := range map[uint32]Reason{uint32(os.Getuid()) + 1: ReasonOtherUser, 0: ReasonBackground} {
		f := &fakeApps{running: []memory.SetMember{{PID: 1, UID: uid, BundlePath: a.Path}}, refusal: &memory.Refusal{}}
		if got := BlockedBy(context.Background(), NewReplaceDeps(f, noLog{}, nil, nil, nil), a); got != want {
			t.Error(uid, got)
		}
	}
}

// Two spellings of one name, as Unicode allows them, are one entry on the disk.
func TestRenameOfAnotherSpelling(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const composed, decomposed = "\u00dcber.app", "U\u0308ber.app"
	if err := os.Mkdir(filepath.Join(dir, decomposed), 0o700); err != nil {
		t.Fatal(err)
	}
	p := &preparation{app: App{Path: "/Applications/" + composed}, newPath: filepath.Join(dir, decomposed)}
	if err := p.rename(); err != nil || p.newPath != filepath.Join(dir, composed) {
		t.Fatal(err, p.newPath)
	}
	if list, err := os.ReadDir(dir); err != nil || len(list) != 1 || list[0].Name() != composed {
		t.Error(list, err)
	}
	// Another app that has the name already is not touched.
	if err := os.Mkdir(filepath.Join(dir, "Other.app"), 0o700); err != nil {
		t.Fatal(err)
	}
	p.newPath = filepath.Join(dir, "Other.app")
	if p.rename() == nil {
		t.Error("renamed over another app")
	}
}
