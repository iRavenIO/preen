package updates

// Prepare on made apps in temporary folders, from a local server, with the real
// ditto and hdiutil. The signature check and spctl are stand-ins.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/plistx"
)

const (
	appID    = "com.example.tool"
	theTeam  = "TEAMAAAAAA"
	cpuArm   = 0x0100000c
	cpuIntel = 0x01000007
)

// program is the smallest Mach-O file for the processors given.
func program(cpu ...uint32) []byte {
	thin := func(c uint32) []byte {
		b := make([]byte, 32)
		for i, v := range []uint32{0xfeedfacf, c, 0, 2, 0, 0, 0, 0} {
			binary.LittleEndian.PutUint32(b[4*i:], v)
		}
		return b
	}
	if len(cpu) == 1 {
		return thin(cpu[0])
	}
	out := make([]byte, 0x2000)
	binary.BigEndian.PutUint32(out, 0xcafebabe)
	binary.BigEndian.PutUint32(out[4:], uint32(len(cpu)))
	for i, c := range cpu {
		at := 0x1000 + 64*i
		for j, v := range []uint32{c, 0, uint32(at), 32, 6} {
			binary.BigEndian.PutUint32(out[8+20*i+4*j:], v)
		}
		copy(out[at:], thin(c))
	}
	return out
}

// update is one made Mac with one installed app and one server.
type update struct {
	t          *testing.T
	root, home string
	installed  string
	stageDir   string // where the new app is made
	public     ed25519.PublicKey
	private    ed25519.PrivateKey
	d          Deps
	app        App
	rel        Release

	mu      sync.Mutex
	calls   []string
	asked   int
	serve   http.HandlerFunc
	newTeam string
	newKind codesig.Kind
	spctl   error
}

func makeApp(t *testing.T, at string, cpu []byte, pairs ...string) {
	t.Helper()
	for _, d := range []string{"Contents/MacOS", "Contents/Resources"} {
		if err := os.MkdirAll(filepath.Join(at, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{"CFBundleIdentifier", appID, "CFBundleExecutable", "tool", "CFBundleShortVersionString", "2.0",
		"CFBundleVersion", "200"}
	m := map[string]string{}
	var order []string
	for _, list := range [][]string{base, pairs} {
		for i := 0; i < len(list); i += 2 {
			if _, ok := m[list[i]]; !ok {
				order = append(order, list[i])
			}
			m[list[i]] = list[i+1]
		}
	}
	var flat []string
	for _, k := range order {
		flat = append(flat, k, m[k])
	}
	write(t, filepath.Join(at, "Contents", "Info.plist"), []byte(plist(flat...)), 0o644)
	write(t, filepath.Join(at, "Contents", "MacOS", "tool"), cpu, 0o755)
	write(t, filepath.Join(at, "Contents", "Resources", "data"), []byte("data"), 0o644)
}

func write(t *testing.T, at string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, data, mode); err != nil {
		t.Fatal(err)
	}
}

func newUpdate(t *testing.T) *update {
	t.Helper()
	m := newMac(t)
	u := &update{t: t, root: filepath.Dir(m.apps), newTeam: theTeam, newKind: codesig.DeveloperID}
	u.home = filepath.Join(u.root, "home")
	u.installed = filepath.Join(m.apps, "Tool.app")
	u.stageDir = filepath.Join(u.root, "stage")
	m.mkdir(u.stageDir)
	m.mkdir(filepath.Join(u.home, "Library", "Application Support"))
	u.public, u.private, _ = ed25519.GenerateKey(nil)
	k := base64.StdEncoding.EncodeToString(u.public)
	makeApp(t, u.installed, program(cpuArm, cpuIntel), "CFBundleShortVersionString", "1.0", "CFBundleVersion", "100",
		"SUPublicEDKey", k)
	u.app = App{Path: u.installed, BundleID: appID, Version: "1.0", Build: "100", PublicKey: k, Source: SourceSparkle}

	client, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.asked++
		h := u.serve
		u.mu.Unlock()
		h(w, r)
	})
	uid := uint32(os.Getuid())
	u.d = Deps{client: client, home: u.home, run: u.run,
		verify: func(_ context.Context, path string) (signed, error) {
			if path == u.installed {
				return signed{facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true}, team: theTeam}, nil
			}
			return signed{facts: codesig.Facts{Kind: u.newKind, Valid: u.newKind != codesig.Broken}, team: u.newTeam}, nil
		},
		sys: facts{euid: int(uid), uid: uid, roots: m.roots(), macOS: "15.0", arm64: true, free: freeBytes,
			volume: func(_ string, dev uint64) uint64 { return dev }, maxEntries: 10000}}
	t.Cleanup(u.left)
	return u
}

// run is the tool runner of the tests: the real ditto and hdiutil, never the
// real spctl.
func (u *update) run(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
	u.mu.Lock()
	u.calls = append(u.calls, filepath.Base(path)+" "+args[0])
	u.mu.Unlock()
	switch path {
	case spctl:
		if !slices.Equal(args[:3], []string{"--assess", "--type", "execute"}) {
			u.t.Error("spctl", args)
		}
		return nil, u.spctl
	case ditto, hdiutil:
		return execTool(ctx, limit, path, args...)
	}
	u.t.Error("ran", path)
	return nil, errTool
}

func execTool(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

// left fails when a work folder or a mounted image is left, and lets such an
// image go.
func (u *update) left() {
	works, _ := os.ReadDir(filepath.Join(u.home, "Library", "Application Support", "Preen", "updates"))
	if len(works) != 0 {
		u.t.Error("work folders are left:", len(works))
	}
	if mounted(u.t, u.root) {
		u.t.Error("an image is still mounted")
		letGo(context.Background(), execTool, u.root)
	}
}

func mounted(t *testing.T, under string) bool {
	out, err := execTool(context.Background(), time.Minute, hdiutil, "info", "-plist")
	if err != nil {
		return false // no image can be listed, so none was made
	}
	v, err := plistx.Parse(out)
	if err != nil {
		t.Error(err)
		return false
	}
	images, _ := v.(map[string]any)["images"].([]any)
	for _, i := range images {
		p, _ := i.(map[string]any)["image-path"].(string)
		if strings.HasPrefix(p, under+"/") {
			return true
		}
	}
	return false
}

// offer serves data as the archive called name, signed with the right key.
func (u *update) offer(name string, data []byte) {
	u.serve = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	}
	u.rel = Release{Version: "2.0", Build: "200", Archive: base + "/dl/" + name + "?k=1", Length: int64(len(data)),
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(u.private, data))}
}

// zipped offers what is in the stage folder, packed by ditto.
func (u *update) zipped() {
	u.t.Helper()
	out := filepath.Join(u.root, "new.zip")
	if _, err := execTool(u.t.Context(), time.Minute, ditto, "-c", "-k", "--sequesterRsrc", u.stageDir, out); err != nil {
		u.t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		u.t.Fatal(err)
	}
	u.offer("Tool.zip", data)
}

func (u *update) newApp(pairs ...string) string {
	at := filepath.Join(u.stageDir, "Tool.app")
	makeApp(u.t, at, program(cpuArm), pairs...)
	return at
}

// imaged offers the stage folder as a disk image.
func (u *update) imaged() {
	u.t.Helper()
	out := filepath.Join(u.root, "new.dmg")
	os.Remove(out)
	if _, err := execTool(u.t.Context(), 2*time.Minute, hdiutil, "create", "-quiet", "-fs", "HFS+", "-volname", "Tool",
		"-format", "UDZO", "-srcfolder", u.stageDir, out); err != nil {
		u.t.Skip("hdiutil cannot make an image here:", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		u.t.Fatal(err)
	}
	u.offer("Tool.dmg", data)
}

func (u *update) prepare(ctx context.Context) (*Prepared, error) {
	return Prepare(ctx, u.d, u.app, u.rel, nil)
}

// refused runs Prepare and wants the reason want.
func (u *update) refused(want Reason) {
	u.t.Helper()
	p, err := u.prepare(u.t.Context())
	var e *Error
	if p != nil || !errors.As(err, &e) || e.Reason != want {
		u.t.Errorf("got %v, want %s", err, want)
		p.Close()
		return
	}
	if strings.Contains(err.Error(), "/") {
		u.t.Error("the error holds a path or an address:", err)
	}
	u.left()
}

func (u *update) ran(prefix string) bool {
	return slices.ContainsFunc(u.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

// at runs f when Prepare is at the step called name.
func (u *update) at(name string, f func(path string)) {
	u.d.stage = func(n, path string) {
		if n == name {
			f(path)
		}
	}
}

func (u *update) good(t *testing.T) *Prepared {
	t.Helper()
	p, err := u.prepare(t.Context())
	if err != nil {
		t.Fatal(err, u.calls)
	}
	return p
}

func TestPrepare(t *testing.T) {
	for _, kind := range []string{"zip", "dmg", "zip with one folder"} {
		t.Run(kind, func(t *testing.T) {
			u := newUpdate(t)
			switch kind {
			case "zip":
				u.newApp("SUPublicEDKey", u.app.PublicKey)
				u.zipped()
			case "dmg":
				u.newApp("SUPublicEDKey", u.app.PublicKey)
				os.Symlink("/Applications", filepath.Join(u.stageDir, "Applications"))
				u.imaged()
			default:
				makeApp(t, filepath.Join(u.stageDir, "Tool 2.0", "Tool.app"), program(cpuArm), "SUPublicEDKey", u.app.PublicKey)
				u.zipped()
			}
			var told int64
			p, err := Prepare(t.Context(), u.d, u.app, u.rel, func(done, total int64) {
				if total != u.rel.Length {
					t.Error(total)
				}
				told = done
			})
			if err != nil {
				t.Fatal(err, u.calls)
			}
			defer p.Close()
			if told != u.rel.Length || p.NoKey || p.NewBuild != "200" || p.InstalledBuild != "100" || p.NewVersion != "2.0" ||
				p.InstalledVersion != "1.0" || p.New == (Identity{}) || p.Installed == (Identity{}) || p.New == p.Installed ||
				p.NewSigning.Kind != codesig.DeveloperID || p.InstalledSigning.Kind != codesig.DeveloperID {
				t.Errorf("%+v", p)
			}
			if _, err := os.Stat(filepath.Join(p.Path, "Contents", "Info.plist")); err != nil {
				t.Error(err)
			}
			if mounted(t, u.root) {
				t.Error("the image was not let go")
			}
			var st unix.Stat_t
			if err := unix.Stat(filepath.Join(u.home, "Library/Application Support/Preen/updates"), &st); err != nil || st.Mode&0o777 != 0o700 {
				t.Error("mode", st.Mode&0o777, err)
			}
			if err := errors.Join(p.Close(), p.Close()); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestNewAppWithoutKey(t *testing.T) {
	u := newUpdate(t)
	u.newApp()
	u.zipped()
	p := u.good(t)
	defer p.Close()
	if !p.NoKey {
		t.Error("a new app without a key is not named")
	}
}

// Step a: nothing is downloaded and no work folder is made.
func TestInstalledRefused(t *testing.T) {
	cases := map[string]struct {
		want Reason
		do   func(u *update)
	}{
		"root":            {ReasonNeedsAdmin, func(u *update) { u.d.sys.euid = 0 }},
		"owned by others": {ReasonNeedsAdmin, func(u *update) { u.d.sys.uid++ }},
		"parent closed": {ReasonNeedsAdmin, func(u *update) {
			dir := filepath.Dir(u.installed)
			os.Chmod(dir, 0o555)
			u.t.Cleanup(func() { os.Chmod(dir, 0o755) })
		}},
		"other volume": {ReasonOtherVolume, func(u *update) {
			u.d.sys.volume = func(path string, dev uint64) uint64 { return uint64(len(path)) }
		}},
		"not in the folders": {ReasonFailed, func(u *update) {
			other := filepath.Join(u.root, "Other.app")
			os.Rename(u.installed, other)
			u.app.Path = other
		}},
		"inside an app": {ReasonFailed, func(u *update) {
			u.app.Path = filepath.Join(u.installed, "Contents.app")
		}},
		"a link": {ReasonChanged, func(u *update) {
			other := filepath.Join(u.root, "Other.app")
			os.Rename(u.installed, other)
			os.Symlink(other, u.installed)
		}},
		"gone":        {ReasonChanged, func(u *update) { os.RemoveAll(u.installed) }},
		"other build": {ReasonChanged, func(u *update) { u.app.Build = "99" }},
		"other id":    {ReasonChanged, func(u *update) { u.app.BundleID = "com.example.other" }},
		"other key":   {ReasonChanged, func(u *update) { u.app.PublicKey = key }},
		"ad hoc": {ReasonNotSigned, func(u *update) {
			u.d.verify = func(context.Context, string) (signed, error) {
				return signed{facts: codesig.Facts{Kind: codesig.AdHoc, Valid: true}}, nil
			}
		}},
		"no team": {ReasonNotSigned, func(u *update) {
			u.d.verify = func(context.Context, string) (signed, error) {
				return signed{facts: codesig.Facts{Kind: codesig.DeveloperID, Valid: true}}, nil
			}
		}},
		"check failed": {ReasonFailed, func(u *update) {
			u.d.verify = func(context.Context, string) (signed, error) { return signed{}, codesig.ErrTimeout }
		}},
		"no key": {ReasonNoKey, func(u *update) {
			makeApp(u.t, u.installed, program(cpuArm), "CFBundleVersion", "100", "SUPublicEDKey", "short")
			u.app.PublicKey = ""
		}},
		"no archive":   {ReasonNoArchive, func(u *update) { u.rel.Archive = "" }},
		"no signature": {ReasonNoArchive, func(u *update) { u.rel.Signature = "" }},
		"no size":      {ReasonNoArchive, func(u *update) { u.rel.Length = 0 }},
		"too large":    {ReasonNoArchive, func(u *update) { u.rel.Length = MaxArchive + 1 }},
		"kind":         {ReasonKind, func(u *update) { u.rel.Archive = base + "/a.tar.bz2?x=.zip" }},
		"work folder is a link": {ReasonFailed, func(u *update) {
			elsewhere := filepath.Join(u.root, "elsewhere")
			os.MkdirAll(elsewhere, 0o700)
			os.Symlink(elsewhere, filepath.Join(u.home, "Library/Application Support/Preen"))
		}},
		"home holds a link": {ReasonFailed, func(u *update) {
			link := filepath.Join(u.root, "link")
			os.Symlink(u.home, link)
			u.d.home = link
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			u.offer("Tool.zip", []byte("x"))
			c.do(u)
			u.refused(c.want)
			if u.asked != 0 || len(u.calls) != 0 {
				t.Error("went on:", u.asked, u.calls)
			}
		})
	}
}

func TestNoSpaceBeforeDownload(t *testing.T) {
	u := newUpdate(t)
	u.offer("Tool.zip", make([]byte, 100))
	u.d.sys.free = func(int) (uint64, error) { return 399, nil }
	u.refused(ReasonNoSpace)
	if u.asked != 0 {
		t.Error("asked the server")
	}
}

func TestDownloadRefused(t *testing.T) {
	for name, c := range map[string]struct {
		want Reason
		h    http.HandlerFunc
	}{
		"status":               {ReasonWrongFile, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }},
		"one more":             {ReasonWrongFile, func(w http.ResponseWriter, _ *http.Request) { w.(http.Flusher).Flush(); w.Write(make([]byte, 101)) }},
		"stops":                {ReasonDownload, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }},
		"to http":              {ReasonNotSecure, http.RedirectHandler("http://"+host+"/a", 302).ServeHTTP},
		"other length":         {ReasonWrongFile, func(w http.ResponseWriter, _ *http.Request) { w.Write(make([]byte, 99)) }},
		"to a private address": {ReasonWrongFile, http.RedirectHandler("https://10.0.0.1/a", 302).ServeHTTP},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			u.offer("Tool.zip", make([]byte, 100))
			u.serve = c.h
			u.d.client.idle = 500 * time.Millisecond
			u.refused(c.want)
		})
	}
}

// Nothing looks into an archive whose signature is wrong.
func TestWrongSignatureUnpacksNothing(t *testing.T) {
	for _, kind := range []string{"other key", "other bytes", "not base64", "dmg"} {
		t.Run(kind, func(t *testing.T) {
			u := newUpdate(t)
			u.newApp()
			if kind == "dmg" {
				u.imaged()
			} else {
				u.zipped()
			}
			_, other, _ := ed25519.GenerateKey(nil)
			switch kind {
			case "not base64":
				u.rel.Signature = "!!"
			case "other bytes":
				u.rel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(u.private, []byte("x")))
			default:
				u.rel.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(other, []byte("x")))
			}
			u.d.stage = func(n, path string) {
				if n == "unpack" {
					t.Error("went on to unpack")
				}
			}
			u.refused(ReasonSignature)
			if len(u.calls) != 0 {
				t.Error("a tool looked into it:", u.calls)
			}
		})
	}
}

func TestArchiveChangedUnderTheWork(t *testing.T) {
	swap := func(t *testing.T, work string) {
		other := filepath.Join(work, "other")
		write(t, other, []byte("other"), 0o600)
		if err := os.Rename(other, filepath.Join(work, "archive.zip")); err != nil {
			t.Error(err)
		}
	}
	shorten := func(t *testing.T, work string) {
		if err := os.Truncate(filepath.Join(work, "archive.zip"), 0); err != nil {
			t.Error(err)
		}
	}
	for name, c := range map[string]struct {
		stage string
		do    func(*testing.T, string)
	}{
		"swapped before unpacking": {"unpack", swap},
		"shorter under the map":    {"mapped", shorten},
		"written under ditto": {"ditto", func(t *testing.T, archive string) {
			f, err := os.OpenFile(archive, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Error(err)
				return
			}
			f.WriteString("more")
			f.Close()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			u.newApp()
			// Past one page, so that a shorter file faults under the map.
			write(t, filepath.Join(u.stageDir, "Tool.app/Contents/Resources/big"), noise(300_000), 0o644)
			u.zipped()
			u.at(c.stage, func(p string) { c.do(t, p) })
			u.refused(ReasonChanged)
		})
	}
}

func noise(n int) []byte {
	b := make([]byte, n)
	x := uint32(1)
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return b
}

// packed offers a zip written entry by entry. A name that ends in "@" is a link
// to its content.
func (u *update) packed(entries ...string) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(entries); i += 2 {
		h := &zip.FileHeader{Name: entries[i], Method: zip.Store}
		mode := os.FileMode(0o644)
		if n, ok := strings.CutSuffix(h.Name, "@"); ok {
			h.Name, mode = n, os.ModeSymlink|0o755
		}
		if n, ok := strings.CutSuffix(h.Name, "*"); ok {
			h.Name, mode = n, os.ModeSetuid|0o755
		}
		h.SetMode(mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			u.t.Fatal(err)
		}
		w.Write([]byte(entries[i+1]))
	}
	z.Close()
	u.offer("Tool.zip", b.Bytes())
}

func TestHostileZip(t *testing.T) {
	info := plist("CFBundleIdentifier", appID, "CFBundleVersion", "200")
	cases := map[string]struct {
		want    Reason
		entries []string
	}{
		"not a zip":       {ReasonUnpack, nil},
		"dot dot":         {ReasonUnsafeContent, []string{"../out", "x", "Tool.app/Contents/Info.plist", info}},
		"dot dot inside":  {ReasonUnsafeContent, []string{"Tool.app/../../out", "x"}},
		"absolute":        {ReasonUnsafeContent, []string{"/private/tmp/preen-never", "x"}},
		"installer":       {ReasonInstaller, []string{"Tool.pkg", "x"}},
		"nothing":         {ReasonNotFound, []string{"readme", "x"}},
		"a link as app":   {ReasonNotFound, []string{"Tool.app@", "/Applications/Safari.app"}},
		"setuid":          {ReasonUnsafeContent, []string{"Tool.app/x*", "x"}},
		"file under link": {ReasonUnpack, []string{"l@", "../../..", "l/preen-never", "x"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			if c.entries == nil {
				u.offer("Tool.zip", []byte("no zip at all"))
			} else {
				u.packed(c.entries...)
			}
			u.refused(c.want)
			if _, err := os.Lstat(filepath.Join(u.home, "Library/Application Support/Preen/updates/out")); err == nil {
				t.Error("written outside")
			}
		})
	}
}

func TestContentRefused(t *testing.T) {
	link := func(target, at string) func(*update, string) {
		return func(u *update, app string) {
			if err := os.Symlink(target, filepath.Join(app, at)); err != nil {
				u.t.Fatal(err)
			}
		}
	}
	cases := map[string]struct {
		want Reason
		do   func(u *update, app string)
	}{
		"link to an absolute path": {ReasonUnsafeContent, link("/etc/hosts", "Contents/l")},
		"link above the app":       {ReasonUnsafeContent, link("../../x", "Contents/l")},
		"link through a link": {ReasonUnsafeContent, func(u *update, app string) {
			link("..", "Contents/up")(u, app)
			// As text this stays inside; followed, it is the folder above the app.
			link("Contents/up/..", "l")(u, app)
		}},
		"link to itself": {ReasonUnsafeContent, link("l", "l")},
		"second app": {ReasonUnsafeContent, func(u *update, app string) {
			makeApp(u.t, filepath.Join(u.stageDir, "Tool 2.app"), program(cpuArm))
		}},
		"other bundle id": {ReasonNotFound, func(u *update, app string) {
			makeApp(u.t, app, program(cpuArm), "CFBundleIdentifier", "com.example.other")
		}},
		"same version": {ReasonVersion, func(u *update, app string) {
			makeApp(u.t, app, program(cpuArm), "CFBundleVersion", "100")
			u.rel.Build = "100"
		}},
		"lower version": {ReasonVersion, func(u *update, app string) {
			makeApp(u.t, app, program(cpuArm), "CFBundleVersion", "50")
		}},
		"not the version of the feed": {ReasonVersion, func(u *update, app string) {
			makeApp(u.t, app, program(cpuArm), "CFBundleVersion", "201")
		}},
		"newer macOS": {ReasonNeedsNewerMacOS, func(u *update, app string) {
			makeApp(u.t, app, program(cpuArm), "LSMinimumSystemVersion", "99.0")
		}},
		"Intel only":            {ReasonProcessor, func(u *update, app string) { makeApp(u.t, app, program(cpuIntel)) }},
		"not a program":         {ReasonProcessor, func(u *update, app string) { makeApp(u.t, app, []byte("#!/bin/sh\n")) }},
		"Apple only, Intel Mac": {ReasonProcessor, func(u *update, app string) { u.d.sys.arm64 = false }},
		"program outside": {ReasonProcessor, func(u *update, app string) {
			makeApp(u.t, app, program(cpuArm), "CFBundleExecutable", "../MacOS/tool")
		}},
		"too many entries": {ReasonUnsafeContent, func(u *update, app string) { u.d.sys.maxEntries = 4 }},
		"unsigned":         {ReasonNotSigned, func(u *update, app string) { u.newKind = codesig.Unsigned }},
		"broken":           {ReasonGatekeeper, func(u *update, app string) { u.newKind = codesig.Broken }},
		"ad hoc":           {ReasonNotSigned, func(u *update, app string) { u.newKind = codesig.AdHoc }},
		"other team":       {ReasonTeam, func(u *update, app string) { u.newTeam = "TEAMBBBBBB" }},
		"no team":          {ReasonTeam, func(u *update, app string) { u.newTeam = "" }},
		"gatekeeper":       {ReasonGatekeeper, func(u *update, app string) { u.spctl = errTool }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			app := u.newApp()
			u.rel.Build = ""
			c.do(u, app)
			build := u.rel.Build
			u.zipped()
			if build != "" {
				u.rel.Build = build
			}
			u.refused(c.want)
		})
	}
}

// Links that stay inside are what frameworks are made of, and an Intel app may
// follow an Intel app.
func TestContentAllowed(t *testing.T) {
	u := newUpdate(t)
	makeApp(t, u.installed, program(cpuIntel), "CFBundleVersion", "100", "SUPublicEDKey", u.app.PublicKey,
		"CFBundleShortVersionString", "1.0")
	app := u.newApp("LSMinimumSystemVersion", "15")
	makeApp(t, app, program(cpuIntel))
	v := filepath.Join(app, "Contents/Frameworks/F.framework")
	write(t, filepath.Join(v, "Versions/A/F"), []byte("f"), 0o755)
	for at, to := range map[string]string{"Versions/Current": "A", "F": "Versions/Current/F", "gone": "nothing/here"} {
		if err := os.Symlink(to, filepath.Join(v, at)); err != nil {
			t.Fatal(err)
		}
	}
	u.zipped()
	p := u.good(t)
	defer p.Close()
	if to, err := os.Readlink(filepath.Join(p.Path, "Contents/Frameworks/F.framework/F")); err != nil || to != "Versions/Current/F" {
		t.Error(to, err)
	}
}

// These are put on the unpacked app: ditto does not make them from a zip.
func TestSpecialFilesRefused(t *testing.T) {
	for name, do := range map[string]func(app string) error{
		"setuid":        func(app string) error { return unix.Chmod(filepath.Join(app, "Contents/MacOS/tool"), 0o4755) },
		"setgid":        func(app string) error { return unix.Chmod(filepath.Join(app, "Contents/MacOS/tool"), 0o2755) },
		"setgid folder": func(app string) error { return unix.Chmod(filepath.Join(app, "Contents"), 0o2755) },
		"pipe":          func(app string) error { return unix.Mkfifo(filepath.Join(app, "Contents/pipe"), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			u.newApp()
			u.zipped()
			u.at("walk", func(app string) {
				if err := do(app); err != nil {
					t.Error(err)
				}
			})
			u.refused(ReasonUnsafeContent)
		})
	}
}

// An app that may not be written or is locked does not stay behind.
func TestLockedContentIsRemoved(t *testing.T) {
	u := newUpdate(t)
	u.newApp()
	u.zipped()
	u.at("walk", func(app string) {
		if err := unix.Chflags(filepath.Join(app, "Contents/Resources/data"), unix.UF_IMMUTABLE); err != nil {
			t.Error(err)
		}
		os.Chmod(filepath.Join(app, "Contents/Resources"), 0o500)
		os.Chmod(filepath.Join(app, "Contents/MacOS"), 0)
		unix.Chflags(filepath.Join(app, "Contents"), unix.UF_APPEND)
	})
	p, err := u.prepare(t.Context())
	if err == nil {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestAppsExchangedDuringTheWork(t *testing.T) {
	for name, do := range map[string]func(u *update, path string){
		"installed replaced": func(u *update, _ string) {
			os.Rename(u.installed, filepath.Join(u.root, "old.app"))
			makeApp(u.t, u.installed, program(cpuArm), "CFBundleVersion", "100", "SUPublicEDKey", u.app.PublicKey)
		},
		"installed updated": func(u *update, _ string) {
			makeApp(u.t, u.installed, program(cpuArm), "CFBundleVersion", "150", "SUPublicEDKey", u.app.PublicKey)
		},
		"new replaced": func(u *update, path string) {
			os.Rename(path, path+".old")
			makeApp(u.t, path, program(cpuArm))
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			u.newApp()
			u.zipped()
			u.at("last", func(path string) { do(u, path) })
			u.refused(ReasonChanged)
		})
	}
}

func TestCancelInEachStep(t *testing.T) {
	steps := map[string][]string{
		"zip": {"installed", "folder", "download", "signature", "mapped", "unpack", "ditto", "walk", "verify", "gatekeeper", "version", "last"},
		"dmg": {"attach", "copy"},
	}
	for kind, list := range steps {
		for _, step := range list {
			t.Run(kind+" "+step, func(t *testing.T) {
				u := newUpdate(t)
				u.newApp()
				if kind == "dmg" {
					u.imaged()
				} else {
					u.zipped()
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				u.at(step, func(string) { cancel() })
				p, err := u.prepare(ctx)
				var e *Error
				if p != nil || !errors.As(err, &e) || e.Reason != ReasonCancelled || !errors.Is(err, context.Canceled) {
					t.Error(p, err)
				}
			})
		}
	}
	t.Run("while bytes come", func(t *testing.T) {
		u := newUpdate(t)
		u.offer("Tool.zip", make([]byte, 100))
		u.serve = func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
		ctx, cancel := context.WithCancel(t.Context())
		_, err := Prepare(ctx, u.d, u.app, u.rel, func(int64, int64) { cancel() })
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}

func TestImageRefused(t *testing.T) {
	cases := map[string]struct {
		want Reason
		do   func(u *update)
	}{
		"not an image": {ReasonUnpack, func(u *update) { u.offer("Tool.dmg", []byte("no image")) }},
		// udifrez here makes no image that asks, so what imageinfo says of one is
		// a stand-in. The image is then not attached.
		"licence": {ReasonLicence, func(u *update) {
			u.newApp()
			u.imaged()
			u.d.run = func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
				if args[0] == "imageinfo" {
					return []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>Properties</key><dict>` +
						`<key>Software License Agreement</key><true/></dict></dict></plist>`), nil
				}
				if args[0] == "attach" {
					u.t.Error("attached an image that wants a licence")
				}
				return u.run(ctx, limit, path, args...)
			}
		}},
		"installer": {ReasonInstaller, func(u *update) {
			write(u.t, filepath.Join(u.stageDir, "Tool.pkg"), []byte("x"), 0o644)
			u.imaged()
		}},
		"a link as app": {ReasonNotFound, func(u *update) {
			os.Symlink("/Applications/Safari.app", filepath.Join(u.stageDir, "Tool.app"))
			u.imaged()
		}},
		"an app in a folder": {ReasonNotFound, func(u *update) {
			makeApp(u.t, filepath.Join(u.stageDir, "more", "Tool.app"), program(cpuArm))
			u.imaged()
		}},
		"no room for the copy": {ReasonNoSpace, func(u *update) {
			app := u.newApp()
			write(u.t, filepath.Join(app, "Contents/zeros"), make([]byte, 4<<20), 0o644)
			u.imaged()
			u.d.sys.free = func(int) (uint64, error) { return uint64(4 * u.rel.Length), nil }
		}},
		"detach by force": {ReasonFailed, func(u *update) {
			u.newApp()
			u.imaged()
			u.d.run = func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
				if len(args) == 2 && args[0] == "detach" {
					return nil, errTool
				}
				if len(args) == 3 && args[0] == "detach" {
					execTool(ctx, limit, path, args...)
					return nil, errTool
				}
				return u.run(ctx, limit, path, args...)
			}
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			u := newUpdate(t)
			c.do(u)
			u.refused(c.want)
		})
	}
}

// An image in use is let go with force.
func TestDetachTriesForce(t *testing.T) {
	u := newUpdate(t)
	u.newApp()
	u.imaged()
	var forced bool
	u.d.run = func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "detach" {
			if args[len(args)-1] != "-force" {
				return nil, errTool
			}
			forced = true
		}
		return u.run(ctx, limit, path, args...)
	}
	p := u.good(t)
	p.Close()
	if !forced {
		t.Error("no second try")
	}
}

func TestSweep(t *testing.T) {
	u := newUpdate(t)
	uid := uint32(os.Getuid())
	updates := filepath.Join(u.home, "Library/Application Support/Preen/updates")
	// Before the first update there is nothing, and nothing is made.
	if _, err := sweep(context.Background(), u.home, uid, time.Now(), execTool, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(updates)); err == nil {
		t.Fatal("Sweep made a folder")
	}
	old, err := newWork(u.home, uid)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(old.path, "unpacked/a"), []byte("x"), 0o400)
	// A mounted image, as an engine that ended in the middle leaves it.
	u.newApp()
	u.imaged()
	data, err := os.ReadFile(filepath.Join(u.root, "new.dmg"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(old.path, "archive.dmg"), data, 0o600)
	os.Mkdir(filepath.Join(old.path, mountName), 0o700)
	if _, err := attach(t.Context(), execTool, filepath.Join(old.path, "archive.dmg"), filepath.Join(old.path, mountName)); err != nil {
		t.Fatal(err)
	}
	inUse, err := newWork(u.home, uid)
	if err != nil {
		t.Fatal(err)
	}
	old.release()
	other := filepath.Join(updates, "not-ours")
	write(t, filepath.Join(other, "keep"), []byte("x"), 0o600)
	elsewhere := filepath.Join(u.root, "elsewhere")
	write(t, filepath.Join(elsewhere, "keep"), []byte("x"), 0o600)
	os.Symlink(elsewhere, filepath.Join(updates, strings.Repeat("ab", 16)))

	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	if _, err := sweep(context.Background(), u.home, uid, time.Now().Add(23*time.Hour), execTool, nil, nil, nil); err != nil || !exists(old.path) {
		t.Fatal("a young folder:", err)
	}
	if _, err := sweep(context.Background(), u.home, uid, time.Now().Add(25*time.Hour), execTool, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if exists(old.path) || !exists(inUse.path) || !exists(filepath.Join(other, "keep")) || !exists(filepath.Join(elsewhere, "keep")) {
		t.Error("removed the wrong ones", exists(old.path), exists(inUse.path))
	}
	if mounted(t, u.root) {
		t.Error("still mounted")
	}
	if err := inUse.remove(execTool); err != nil {
		t.Error(err)
	}
	os.RemoveAll(other)
	os.Remove(filepath.Join(updates, strings.Repeat("ab", 16)))
}

func TestListed(t *testing.T) {
	m := newMac(t)
	for path, want := range map[string]bool{
		m.apps + "/A.app": true, m.apps + "/Folder/A.app": true, m.home + "/A.app": true,
		m.apps + "/Folder/Deeper/A.app": false, m.home + "/Folder/A.app": false, m.apps + "/B.app/A.app": false,
		m.apps + "/A": false, m.apps + "/../A.app": false, "/tmp/A.app": false, m.apps: false,
	} {
		if listed(m.roots(), path) != want {
			t.Error(path, !want)
		}
	}
}

// A zip that gives out more than it names is stopped while it is unpacked, and
// nothing of the work stays.
func TestUnzipStopsWhenMoreComesOutThanNamed(t *testing.T) {
	old := unpackLook
	unpackLook = 10 * time.Millisecond
	t.Cleanup(func() { unpackLook = old })
	u := newUpdate(t)
	u.newApp()
	u.zipped()
	var stopped bool
	var into string
	u.d.run = func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
		if path != ditto {
			return u.run(ctx, limit, path, args...)
		}
		into = args[len(args)-1]
		write(t, filepath.Join(into, "more"), make([]byte, 8<<20), 0o644)
		select {
		case <-ctx.Done():
			stopped = true
		case <-time.After(5 * time.Second):
		}
		return nil, ctx.Err()
	}
	u.refused(ReasonUnsafeContent)
	if !stopped {
		t.Error("the unpacking went on")
	}
	if _, err := os.Lstat(into); err == nil {
		t.Error("the unpacked folder stays")
	}
}
