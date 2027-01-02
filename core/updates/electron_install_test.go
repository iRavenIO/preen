package updates

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/codesig"
)

const electronFeed = "https://example.com/dl/latest-mac.yml"

func sum512(s string) string {
	h := sha512.Sum512([]byte(s))
	return base64.StdEncoding.EncodeToString(h[:])
}

func TestElectronRelease(t *testing.T) {
	a, b := sum512("a"), sum512("b")
	full := "version: 2.0.0\nfiles:\n  - url: App-2.0.0-arm64-mac.zip\n    sha512: " + a + "\n    size: 10\n    blockMapSize: 3\n" +
		"  - url: App-2.0.0-mac.zip\n    sha512: '" + b + "'\n    size: 20\n  - url: App-2.0.0.dmg\n    sha512: " + a + "\n    size: 30\n" +
		"path: App-2.0.0-mac.zip\nsha512: " + b + "\nreleaseDate: '2027-01-01T00:00:00.000Z'\n"
	arm := &Release{Version: "2.0.0", Build: "2.0.0", Archive: "https://example.com/dl/App-2.0.0-arm64-mac.zip", Length: 10, SHA512: a}
	intel := &Release{Version: "2.0.0", Build: "2.0.0", Archive: "https://example.com/dl/App-2.0.0-mac.zip", Length: 20, SHA512: b}
	edit := func(old, new string) string {
		if !strings.Contains(full, old) {
			t.Fatal(old)
		}
		return strings.ReplaceAll(full, old, new)
	}
	for name, c := range map[string]struct {
		in    string
		arm64 bool
		want  *Release
	}{
		"Apple silicon":        {full, true, arm},
		"Intel":                {full, false, intel},
		"lines of Windows":     {strings.ReplaceAll(full, "\n", "\r\n"), true, arm},
		"items at the margin":  {edit("  - url", "- url"), true, arm},
		"all may have it":      {full + "stagingPercentage: 100\n", true, arm},
		"a part of the people": {full + "stagingPercentage: 10\n", true, nil},
		"prerelease":           {edit("version: 2.0.0", "version: 2.0.0-beta.1"), true, nil},
		"only a dmg":           {edit(".zip", ".dmg"), true, nil},
		"no size":              {edit("size:", "length:"), true, nil},
		"wrong size":           {edit("size: 10", "size: -1"), true, intel},
		"short sum":            {edit(a, "YWJj"), true, intel},
		"not secure":           {edit("url: App", "url: http://example.com/App"), true, nil},
		"with a user":          {edit("url: App", "url: https://u:p@example.com/App"), true, nil},
		"a file":               {edit("url: App", "url: file:///App"), true, nil},
		"no list":              {"version: 2.0.0\npath: a.zip\nsha512: " + a + "\n", true, nil},
		"empty":                {"", true, nil},
	} {
		got := electronRelease([]byte(c.in), electronFeed, c.arm64)
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// The address is relative to the feed the app names.
	got := electronRelease([]byte(full), "https://github.com/o/r/releases/latest/download/latest-mac.yml", true)
	if got == nil || got.Archive != "https://github.com/o/r/releases/latest/download/App-2.0.0-arm64-mac.zip" {
		t.Error(got)
	}
}

func TestElectronAppWithAnArchiveIsNewer(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "version: 2.0.0\nfiles:\n  - url: a.zip\n    sha512: %s\n    size: 5\n", sum512("a"))
	})
	m := newMac(t)
	m.add("one.app", "CFBundleIdentifier", "com.example.one", "CFBundleShortVersionString", "1.0.0")
	m.write(filepath.Join(m.apps, "one.app", "Contents", "Resources", "app-update.yml"), "provider: generic\nurl: "+base+"/new\n")
	list, err := check(t.Context(), c, m.system(), nil)
	if err != nil || len(list.Apps) != 1 {
		t.Fatal(list, err)
	}
	if r := list.Apps[0]; r.State != StateNewer || r.Release == nil || r.Release.Archive != base+"/new/a.zip" || r.Release.SHA512 == "" {
		t.Fatalf("%+v", r)
	}
}

// electron makes the installed app one without a key, and offers the zip by its sum.
func newElectron(t *testing.T) *update {
	u := newUpdate(t)
	makeApp(t, u.installed, program(cpuArm, cpuIntel), "CFBundleShortVersionString", "1.0.0", "CFBundleVersion", "7")
	u.app = App{Path: u.installed, BundleID: appID, Version: "1.0.0", Build: "7", Source: SourceElectron}
	return u
}

func (u *update) electronZip(pairs ...string) {
	u.newApp(pairs...)
	u.zipped()
	u.mu.Lock()
	h := u.serve
	u.mu.Unlock()
	rec := &body{}
	h(rec, nil)
	u.rel.Signature, u.rel.SHA512 = "", sum512(rec.String())
	u.rel.Version, u.rel.Build = "2.0.0", "2.0.0"
}

// body keeps what a handler of the test server writes.
type body struct {
	strings.Builder
	head http.Header
}

func (b *body) Header() http.Header {
	if b.head == nil {
		b.head = http.Header{}
	}
	return b.head
}
func (b *body) WriteHeader(int) {}

func TestElectronAppIsPrepared(t *testing.T) {
	u := newElectron(t)
	// The build of such an app may be anything: only the version counts.
	u.electronZip("CFBundleShortVersionString", "2.0.0", "CFBundleVersion", "3")
	p, err := u.prepare(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.NewVersion != "2.0.0" || p.InstalledVersion != "1.0.0" || p.NoKey {
		t.Fatalf("%+v", p)
	}
}

func TestElectronAppIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		version string
		change  func(*update)
		want    Reason
	}{
		"another sum":       {"2.0.0", func(u *update) { u.rel.SHA512 = sum512("another") }, ReasonWrongFile},
		"no sum":            {"2.0.0", func(u *update) { u.rel.SHA512 = "" }, ReasonNoArchive},
		"short sum":         {"2.0.0", func(u *update) { u.rel.SHA512 = "YWJj" }, ReasonNoArchive},
		"another developer": {"2.0.0", func(u *update) { u.newTeam = "ZZZZZ12345" }, ReasonTeam},
		"not signed":        {"2.0.0", func(u *update) { u.newKind = codesig.AdHoc }, ReasonNotSigned},
		"Gatekeeper":        {"2.0.0", func(u *update) { u.spctl = errors.New("no") }, ReasonGatekeeper},
		"another version":   {"2.1.0", func(*update) {}, ReasonVersion},
		"not newer": {"0.9.0", func(u *update) {
			u.rel.Version, u.rel.Build = "0.9.0", "0.9.0"
		}, ReasonVersion},
		"updated since": {"2.0.0", func(u *update) { u.app.Version = "0.9.9" }, ReasonChanged},
	} {
		t.Run(name, func(t *testing.T) {
			u := newElectron(t)
			u.electronZip("CFBundleShortVersionString", c.version)
			c.change(u)
			u.refused(c.want)
		})
	}
}

// A Sparkle app never gets by with a sum alone.
func TestASumDoesNotReplaceTheKeyOfSparkle(t *testing.T) {
	u := newUpdate(t)
	u.electronZip("CFBundleShortVersionString", "2.0", "CFBundleVersion", "200")
	u.rel.Version, u.rel.Build = "2.0", "200"
	u.refused(ReasonNoArchive)
}

var _ io.Writer = (*body)(nil)
