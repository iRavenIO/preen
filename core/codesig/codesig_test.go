package codesig

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeTeam = "AAAAAAAAAA"

func leaf(t *testing.T, org string) []byte {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{Organization: []string{org}, CommonName: "Made Up"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func fixed(i Info, err error) Reader { return func(string, bool) (Info, error) { return i, err } }

func prog(t *testing.T) string {
	t.Helper()
	p := filepath.Join(tmp(t), "tool")
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEveryKindThroughTheSeam(t *testing.T) {
	cert := leaf(t, "Made Up Maker Ltd")
	cases := []struct {
		name string
		in   Info
		want Kind
		by   string
		ok   bool
	}{
		{"apple", Info{Apple: true, Identifier: "com.example.a", Leaf: cert, team: teamPtr(fakeTeam)}, Apple, "Made Up Maker Ltd", true},
		{"developer-id", Info{DeveloperI: true, Identifier: "com.example.d", Leaf: cert, team: teamPtr(fakeTeam)}, DeveloperID, "Made Up Maker Ltd", true},
		{"app-store", Info{AppStore: true, Leaf: cert}, AppStore, "Made Up Maker Ltd", true},
		{"ad-hoc", Info{Adhoc: true, Leaf: cert}, AdHoc, "", true},
		{"unsigned", Info{Status: StatusUnsigned, Identifier: "x"}, Unsigned, "", false},
		{"broken", Info{Status: -67061, Identifier: "com.example.b", Leaf: cert}, Broken, "Made Up Maker Ltd", false},
		{"not code", Info{Status: StatusBadFormat}, Unknown, "", false},
		{"other signer", Info{Leaf: cert}, Unknown, "Made Up Maker Ltd", true},
		{"bad certificate", Info{Apple: true, Leaf: []byte("junk")}, Apple, "", true},
	}
	for _, c := range cases {
		f, err := newWith(fixed(c.in, nil), time.Second, 5, 1<<20).Program(prog(t))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if f.Kind != c.want || f.SignedBy != c.by || f.Valid != c.ok {
			t.Errorf("%s: got %v", c.name, f)
		}
	}
}

type holder struct{ sig Facts }
type infoHolder struct{ in Info }

func TestCDHashAndTeamNeverPrinted(t *testing.T) {
	f, err := newWith(fixed(Info{DeveloperI: true, team: teamPtr(fakeTeam), CDHash: []byte{1, 0xab}}, nil), time.Second, 5, 1<<20).Program(prog(t))
	if err != nil {
		t.Fatal(err)
	}
	if f.CDHash != "01ab" || f.Team() != fakeTeam {
		t.Fatalf("facts %v", f)
	}
	in := Info{team: teamPtr(fakeTeam), Identifier: "x"}
	j, _ := json.Marshal(f)
	ji, _ := json.Marshal(in)
	shown := []string{string(j), string(ji)}
	for _, v := range []any{f, in, &f, holder{f}, &holder{f}, infoHolder{in}, []Facts{f}, map[string]Facts{"a": f}, struct{ x any }{f}} {
		for _, form := range []string{"%v", "%+v", "%#v", "%s"} {
			shown = append(shown, fmt.Sprintf(form, v))
		}
	}
	for _, s := range shown {
		if strings.Contains(s, fakeTeam) {
			t.Errorf("team id in %q", s)
		}
	}
	if !strings.Contains(string(j), `"signature"`) {
		t.Errorf("json: %s", j)
	}
}

func TestBundleKindsAndDeepFlag(t *testing.T) {
	d := tmp(t)
	app := filepath.Join(d, "Made Up.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	var gotPath string
	var gotDeep bool
	c := newWith(func(p string, deep bool) (Info, error) {
		gotPath, gotDeep = p, deep
		return Info{DeveloperI: true}, nil
	}, time.Second, 5, 1<<20)
	if f, err := c.Bundle(app); err != nil || f.Kind != DeveloperID || gotDeep {
		t.Fatalf("bundle: %v %v deep=%v", f, err, gotDeep)
	}
	if _, err := c.VerifyBundle(app); err != nil || !gotDeep {
		t.Fatalf("verify: %v deep=%v", err, gotDeep)
	}
	// A program inside the bundle is read as part of the bundle.
	inner := filepath.Join(app, "Contents", "MacOS", "tool")
	if err := os.WriteFile(inner, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Program(inner); err != nil || gotPath != app {
		t.Fatalf("program in bundle read %q: %v", gotPath, err)
	}
	// A file is not a bundle.
	if _, err := c.Bundle(inner); !errors.Is(err, ErrNotDir) {
		t.Errorf("file as bundle: %v", err)
	}
}

func TestBundleThatDoesNotVerify(t *testing.T) {
	app := filepath.Join(tmp(t), "Made Up.app")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := newWith(fixed(Info{Status: -67054, Identifier: "com.example.b", CDHash: []byte{9}}, nil), time.Second, 5, 1<<20).VerifyBundle(app)
	if err != nil || f.Kind != Broken || f.Valid {
		t.Fatalf("got %v %v", f, err)
	}
}

func TestLinksAreRefused(t *testing.T) {
	d := tmp(t)
	p := prog(t)
	l := filepath.Join(d, "link")
	if err := os.Symlink(p, l); err != nil {
		t.Fatal(err)
	}
	called := false
	c := newWith(func(string, bool) (Info, error) { called = true; return Info{}, nil }, time.Second, 5, 1<<20)
	if f, err := c.Program(l); !errors.Is(err, ErrLink) || f.Kind != Unknown {
		t.Errorf("program link: %v %v", f, err)
	}
	if _, err := c.Bundle(l); !errors.Is(err, ErrLink) {
		t.Errorf("bundle link: %v", err)
	}
	// A link inside a bundle.
	app := filepath.Join(d, "A.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p, filepath.Join(app, "Contents", "MacOS")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Program(filepath.Join(app, "Contents", "MacOS")); !errors.Is(err, ErrLink) {
		t.Errorf("link in bundle: %v", err)
	}
	if called {
		t.Error("the framework was asked about a link")
	}
}

func TestPathShapeAndFileKind(t *testing.T) {
	c := newWith(fixed(Info{}, nil), time.Second, 5, 1<<20)
	for _, p := range []string{"", "relative/x", "/a/../b", "/a//b"} {
		if _, err := c.Program(p); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%q: %v", p, err)
		}
	}
	if _, err := c.Program(tmp(t)); !errors.Is(err, ErrNotFile) {
		t.Errorf("folder as program: %v", err)
	}
}

func TestFileOverTheBound(t *testing.T) {
	p := filepath.Join(tmp(t), "big")
	if err := os.WriteFile(p, make([]byte, 100), 0o755); err != nil {
		t.Fatal(err)
	}
	called := false
	c := newWith(func(string, bool) (Info, error) { called = true; return Info{}, nil }, time.Second, 5, 99)
	if f, err := c.Program(p); !errors.Is(err, ErrTooLarge) || f.Kind != Unknown || called {
		t.Fatalf("got %v %v called=%v", f, err, called)
	}
	if MaxProgramBytes <= 0 || MaxPerSnapshot != 200 || PerProgramTimeout != 2*time.Second {
		t.Error("the design's bounds changed")
	}
}

func TestFrameworkError(t *testing.T) {
	boom := errors.New("status -1")
	f, err := newWith(fixed(Info{}, boom), time.Second, 5, 1<<20).Program(prog(t))
	if !errors.Is(err, boom) || f.Kind != Unknown || f.Valid {
		t.Fatalf("got %v %v", f, err)
	}
}

func TestTimeoutAndBudget(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	slow := newWith(func(string, bool) (Info, error) { <-block; return Info{}, nil }, 20*time.Millisecond, 5, 1<<20)
	if f, err := slow.Program(prog(t)); !errors.Is(err, ErrTimeout) || f.Kind != Unknown {
		t.Fatalf("slow: %v %v", f, err)
	}
	c := newWith(fixed(Info{Apple: true}, nil), time.Second, 2, 1<<20)
	p := prog(t)
	for i := 0; i < 2; i++ {
		if f, err := c.Program(p); err != nil || f.Kind != Apple {
			t.Fatalf("read %d: %v %v", i, f, err)
		}
	}
	if f, err := c.Program(p); !errors.Is(err, ErrBudget) || f.Kind != Unknown {
		t.Fatalf("third read: %v %v", f, err)
	}
}

func TestPathChangedDuringTheRead(t *testing.T) {
	p := prog(t)
	c := newWith(func(string, bool) (Info, error) {
		_ = os.Remove(p)
		_ = os.WriteFile(p, []byte("y"), 0o755)
		return Info{Apple: true}, nil
	}, time.Second, 5, 1<<20)
	if f, err := c.Program(p); !errors.Is(err, ErrChanged) || f.Kind != Unknown {
		t.Fatalf("got %v %v", f, err)
	}
}

// tmp is a temporary folder with every link resolved: the package refuses a
// link anywhere in a path, and the system's temporary folder lies below one.
func tmp(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestFolderAboveIsALink(t *testing.T) {
	d := tmp(t)
	real := filepath.Join(d, "real")
	if err := os.MkdirAll(filepath.Join(real, "A.app", "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(real, "tool")
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(d, "via")); err != nil {
		t.Fatal(err)
	}
	called := false
	c := newWith(func(string, bool) (Info, error) { called = true; return Info{}, nil }, time.Second, 5, 1<<20)
	if _, err := c.Program(filepath.Join(d, "via", "tool")); !errors.Is(err, ErrLink) {
		t.Errorf("program below a linked folder: %v", err)
	}
	if _, err := c.Bundle(filepath.Join(d, "via", "A.app")); !errors.Is(err, ErrLink) {
		t.Errorf("bundle below a linked folder: %v", err)
	}
	if called {
		t.Error("the framework was asked about a path with a link")
	}
	if _, err := c.Program(p); err != nil || !called {
		t.Errorf("the real path: %v", err)
	}
}

func TestInnermostBundleWins(t *testing.T) {
	d := tmp(t)
	login := filepath.Join(d, "X.app", "Contents", "Library", "LoginItems", "H.app")
	exe := filepath.Join(login, "Contents", "MacOS", "H")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	var got string
	c := newWith(func(p string, _ bool) (Info, error) { got = p; return Info{Apple: true}, nil }, time.Second, 5, 1<<20)
	if _, err := c.Program(exe); err != nil || got != login {
		t.Fatalf("read %q: %v", got, err)
	}
	for in, want := range map[string]string{
		"/a/B.app/Contents/MacOS/b":     "/a/B.app",
		"/a/B.app/Contents":             "",
		"/a/B.app/Other/x":              "",
		"/a/B.app/Contents/x/C.app/y/z": "/a/B.app",
		"/usr/bin/ls":                   "",
	} {
		if g := enclosingBundle(in); g != want {
			t.Errorf("enclosingBundle(%q) = %q, want %q", in, g, want)
		}
	}
}

func TestOneReadAtATimeAfterATimeout(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	starts := 0
	c := newWith(func(string, bool) (Info, error) {
		mu.Lock()
		starts++
		mu.Unlock()
		<-release
		return Info{Apple: true}, nil
	}, 20*time.Millisecond, 3, 1<<20)
	p := prog(t)
	if _, err := c.Program(p); !errors.Is(err, ErrTimeout) {
		t.Fatalf("first: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := c.Program(p); !errors.Is(err, ErrBusy) {
			t.Fatalf("while the first read lives: %v", err)
		}
	}
	mu.Lock()
	n := starts
	mu.Unlock()
	if n != 1 {
		t.Fatalf("%d reads started, want 1", n)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		f, err := c.Program(p)
		if err == nil {
			if f.Kind != Apple {
				t.Fatalf("got %v", f)
			}
			break
		}
		if !errors.Is(err, ErrBusy) || time.Now().After(deadline) {
			t.Fatalf("after the first read ended: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Budget: the first read and this one were spent; the busy calls were not.
	if c.left != 1 {
		t.Errorf("budget left %d, want 1", c.left)
	}
}
