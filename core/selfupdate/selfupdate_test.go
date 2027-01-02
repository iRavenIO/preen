package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const team = "ABCDE12345"

func makeApp(t *testing.T, app, id, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id +
		`</string><key>CFBundleShortVersionString</key><string>` + version + `</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(p), 0o644); err != nil {
		t.Fatal(err)
	}
}

func versionOf(t *testing.T, app string) string {
	t.Helper()
	_, v, err := Info(app)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// system stands for the tools of macOS. Each field is what one of them says.
type system struct {
	t                *testing.T
	signer, source   string
	inside, insideID string
	extra            bool
	team             func(app string) string
	failInstall      bool
	installs         string // the version the installer leaves; the package's when empty
	app              string
	calls            []string
}

func (s *system) tools() Tools {
	return Tools{
		Run: func(_ context.Context, _ time.Duration, path string, args ...string) (string, error) {
			name := filepath.Base(path)
			s.calls = append(s.calls, name+" "+args[0])
			switch {
			case args[0] == "--check-signature":
				return "Package \"Preen.pkg\":\n   Status: signed\n   Certificate Chain:\n    1. " + s.signer +
					"\n       SHA256 Fingerprint:\n           11. 22\n    2. Developer ID Certification Authority\n", nil
			case name == "spctl":
				return "\nPreen.pkg: accepted\n" + s.source + "\n", nil
			case args[0] == "--expand-full":
				payload := filepath.Join(args[2], "Preen.pkg", "Payload")
				makeApp(s.t, filepath.Join(payload, "Preen.app"), s.insideID, s.inside)
				if s.extra {
					makeApp(s.t, filepath.Join(payload, "Other.app"), "x", "1.0.0")
				}
				return "", nil
			case name == "ditto":
				return "", os.CopyFS(args[1], os.DirFS(args[0]))
			case name == "installer":
				if s.failInstall {
					return "", errors.New("failed")
				}
				v := s.installs
				if v == "" {
					v = s.inside
				}
				makeApp(s.t, s.app, BundleID, v)
				return "", nil
			}
			return "", nil
		},
		Team: func(_ context.Context, app string) (string, error) {
			if s.team != nil {
				return s.team(app), nil
			}
			return team, nil
		},
	}
}

func setUp(t *testing.T) (*system, Root, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app, dir := filepath.Join(base, "Preen.app"), filepath.Join(base, "root")
	makeApp(t, app, BundleID, "0.18.0")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(dir, "data.part")
	if err := os.WriteFile(pkg, []byte("package"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &system{t: t, app: app, signer: "Developer ID Installer: Some Name (" + team + ")",
		source: "source=Notarized Developer ID", inside: "0.19.0", insideID: BundleID}
	return s, Root{Tools: s.tools(), App: app, Dir: dir, Team: team, Current: "0.18.0", Sleep: func(time.Duration) {}}, pkg
}

func TestCheck(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*system)
		want   Reason
	}{
		"good":              {func(*system) {}, ""},
		"another team":      {func(s *system) { s.signer = "Developer ID Installer: Some Name (ZZZZZ12345)" }, ReasonSignature},
		"team in the name":  {func(s *system) { s.signer = "Developer ID Installer: X (" + team + ") (ZZZZZ12345)" }, ReasonSignature},
		"app certificate":   {func(s *system) { s.signer = "Developer ID Application: Some Name (" + team + ")" }, ReasonSignature},
		"no signature":      {func(s *system) { s.signer = "" }, ReasonSignature},
		"second chain":      {func(s *system) { s.signer += "\n    1. " + s.signer }, ReasonSignature},
		"not notarised":     {func(s *system) { s.source = "source=Developer ID" }, ReasonNotary},
		"Gatekeeper is off": {func(s *system) { s.source = "override=security disabled" }, ReasonNotary},
		"app of another":    {func(s *system) { s.team = func(string) string { return "ZZZZZ12345" } }, ReasonSignature},
		"another product":   {func(s *system) { s.insideID = "com.example.other" }, ReasonContent},
		"more than Preen":   {func(s *system) { s.extra = true }, ReasonContent},
		"the same version":  {func(s *system) { s.inside = "0.18.0" }, ReasonVersion},
		"an older version":  {func(s *system) { s.inside = "0.9.0" }, ReasonVersion},
		"no version":        {func(s *system) { s.inside = "1.0" }, ReasonVersion},
	} {
		t.Run(name, func(t *testing.T) {
			s, r, pkg := setUp(t)
			c.change(s)
			v, err := r.Check(context.Background(), pkg)
			if got, _ := ReasonOf(err); got != c.want || (c.want == "") != (v == "0.19.0") {
				t.Fatalf("version %q, error %v, want %q", v, err, c.want)
			}
		})
	}
}

func TestCheckNeedsTheAppInPlace(t *testing.T) {
	s, r, pkg := setUp(t)
	r.Current = "0.17.0"
	if _, err := r.Check(context.Background(), pkg); err == nil || len(s.calls) != 0 {
		t.Fatal(err, s.calls)
	} else if got, _ := ReasonOf(err); got != ReasonPlace {
		t.Fatal(err)
	}
}

func TestInstall(t *testing.T) {
	_, r, pkg := setUp(t)
	// A second run clears what the first one left.
	for range 2 {
		v, err := r.Check(context.Background(), pkg)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Install(context.Background(), pkg, v); err != nil {
			t.Fatal(err)
		}
		if got := versionOf(t, r.App); got != "0.19.0" {
			t.Fatal(got)
		}
		if got := versionOf(t, filepath.Join(r.Dir, "kept", "Preen.app")); got != "0.18.0" {
			t.Fatal(got)
		}
		if err := r.Restore(); err != nil {
			t.Fatal(err)
		}
		if got := versionOf(t, r.App); got != "0.18.0" {
			t.Fatal(got)
		}
	}
	if err := r.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(r.Dir); len(left) != 1 || left[0].Name() != "data.part" {
		t.Fatal(left)
	}
}

func TestInstallThatFails(t *testing.T) {
	for name, change := range map[string]func(*system){
		"the installer fails":          func(s *system) { s.failInstall = true },
		"it leaves another version":    func(s *system) { s.installs = "0.18.5" },
		"it leaves a broken signature": func(s *system) { breakNew(s) },
	} {
		t.Run(name, func(t *testing.T) {
			s, r, pkg := setUp(t)
			change(s)
			v, err := r.Check(context.Background(), pkg)
			if err != nil {
				t.Fatal(err)
			}
			err = r.Install(context.Background(), pkg, v)
			if got, _ := ReasonOf(err); got != ReasonInstall {
				t.Fatal(err)
			}
			if got := versionOf(t, r.App); got != "0.18.0" {
				t.Fatal("the version in use is not back: " + got)
			}
		})
	}
}

// breakNew gives the installed new app no valid signature.
func breakNew(s *system) {
	s.team = func(app string) string {
		if _, v, _ := Info(app); app == s.app && v != "0.18.0" {
			return ""
		}
		return team
	}
}

func TestInstallNeedsAKeptVersion(t *testing.T) {
	s, r, pkg := setUp(t)
	s.team = func(app string) string {
		if strings.Contains(app, "/kept/") {
			return ""
		}
		return team
	}
	if err := r.Install(context.Background(), pkg, "0.19.0"); err == nil || versionOf(t, r.App) != "0.18.0" {
		t.Fatal(err)
	}
	for _, c := range s.calls {
		if strings.HasPrefix(c, "installer") {
			t.Fatal("installed without a kept version")
		}
	}
}

// The package is gone when the installer took the app away and put nothing there.
func TestRestoreWithoutAnApp(t *testing.T) {
	_, r, pkg := setUp(t)
	if err := r.Install(context.Background(), pkg, "0.19.0"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(r.App, r.App+".gone"); err != nil {
		t.Fatal(err)
	}
	if err := r.Restore(); err != nil || versionOf(t, r.App) != "0.18.0" {
		t.Fatal(err)
	}
}

func TestStarted(t *testing.T) {
	_, r, _ := setUp(t)
	look := 0
	runs := func(f func(int) (bool, error)) bool {
		look = 0
		r.Running = func(string) (bool, error) { look++; return f(look) }
		return r.Started()
	}
	if !runs(func(n int) (bool, error) { return n > 5, nil }) {
		t.Error("an app that starts late did start")
	}
	if runs(func(int) (bool, error) { return false, nil }) {
		t.Error("an app that never runs did not start")
	}
	if runs(func(n int) (bool, error) { return n%5 == 0, nil }) {
		t.Error("an app that ends at once each time did not start")
	}
	if !runs(func(int) (bool, error) { return false, errors.New("no list") }) {
		t.Error("an app that cannot be seen is not taken away")
	}
}

func release(change func(string) string) []byte {
	return []byte(change(`{"tag_name":"0.19.0","draft":false,"prerelease":false,"body":"x","assets":[
{"name":"Preen-0.19.0.dmg","state":"uploaded","size":5,"digest":"sha256:` + strings.Repeat("b", 64) + `","browser_download_url":"https://github.com/iRavenIO/preen/releases/download/0.19.0/Preen-0.19.0.dmg"},
{"name":"Preen-0.19.0.pkg","state":"uploaded","size":7,"digest":"sha256:` + strings.Repeat("a", 64) + `","browser_download_url":"https://github.com/iRavenIO/preen/releases/download/0.19.0/Preen-0.19.0.pkg"}]}`))
}

func TestParse(t *testing.T) {
	got, err := parse(release(func(s string) string { return s }))
	want := Release{Version: "0.19.0", URL: downloadRoot + "0.19.0/Preen-0.19.0.pkg", Size: 7, SHA256: strings.Repeat("a", 64)}
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	for name, r := range map[string][2]string{
		"draft":          {`"draft":false`, `"draft":true`},
		"prerelease":     {`"prerelease":false`, `"prerelease":true`},
		"tag":            {`"tag_name":"0.19.0"`, `"tag_name":"v0.19.0"`},
		"another tag":    {`"tag_name":"0.19.0"`, `"tag_name":"0.20.0"`},
		"another place":  {`https://github.com/iRavenIO/preen/releases/download/0.19.0/Preen-0.19.0.pkg`, `https://example.com/Preen-0.19.0.pkg`},
		"no sum":         {`sha256:` + strings.Repeat("a", 64), ``},
		"another sum":    {`sha256:` + strings.Repeat("a", 64), `sha512:` + strings.Repeat("a", 64)},
		"no size":        {`"size":7`, `"size":0`},
		"too large":      {`"size":7`, `"size":536870913`},
		"not uploaded":   {`"state":"uploaded","size":7`, `"state":"starter","size":7`},
		"no package":     {`"name":"Preen-0.19.0.pkg"`, `"name":"Other.pkg"`},
		"two packages":   {`"name":"Preen-0.19.0.dmg","state":"uploaded","size":5,"digest":"sha256:` + strings.Repeat("b", 64) + `","browser_download_url":"https://github.com/iRavenIO/preen/releases/download/0.19.0/Preen-0.19.0.dmg"`, `"name":"Preen-0.19.0.pkg","state":"uploaded","size":7,"digest":"sha256:` + strings.Repeat("a", 64) + `","browser_download_url":"https://github.com/iRavenIO/preen/releases/download/0.19.0/Preen-0.19.0.pkg"`},
		"something else": {`{"tag_name"`, `<html>{"tag_name"`},
	} {
		body := release(func(s string) string {
			if !strings.Contains(s, r[0]) {
				t.Fatal(name, "changes nothing")
			}
			return strings.Replace(s, r[0], r[1], 1)
		})
		if got, err := parse(body); !errors.Is(err, ErrAnswer) {
			t.Error(name, got, err)
		}
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.18.0", "0.17.9", true}, {"0.18.0", "0.18.0", false}, {"0.9.0", "0.18.0", false}, {"1.0.0", "0.99.99", true},
		{"0.18.10", "0.18.9", true}, {"0.18", "0.17.0", false}, {"0.18.0", "dev", false}, {"", "", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
