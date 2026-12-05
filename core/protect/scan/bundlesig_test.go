package scan

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"gitlab.com/koushamad/preen/core/codesig"
)

// sigCalls records each call a scan makes to its signer.
type sigCalls struct {
	mu    sync.Mutex
	calls []string
}

func (r *sigCalls) wrap(sig Sig, err error) Signer {
	return func(path string, bundle bool) (Sig, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		k := "file "
		if bundle {
			k = "bundle "
		}
		r.calls = append(r.calls, k+path)
		return sig, err
	}
}

func (r *sigCalls) bundleCalls(suffix string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if strings.HasPrefix(c, "bundle ") && strings.HasSuffix(c, suffix) {
			n++
		}
	}
	return n
}

const weatherMenu = "/System/Applications/Weather.app/Contents/Library/LoginItems/WeatherMenu.app"

func TestLoginItemBundleSignedByAppleIsNotSuspicious(t *testing.T) {
	x := newFx(t)
	x.dir(weatherMenu + "/Contents/MacOS")
	o := x.opts()
	rec := &sigCalls{}
	o.Signer = rec.wrap(Sig{Kind: codesig.Apple, Valid: true}, nil)
	o.LoginItems = loginSrc(loginItem{Label: "com.apple.weather.menu", Program: weatherMenu})
	r := x.scan(o)
	if f := find(r, weatherMenu); f != nil {
		t.Fatalf("an Apple-signed bundle was listed: %+v", f)
	}
	if rec.bundleCalls("/WeatherMenu.app") != 1 || r.Counts.Unreadable != 0 {
		t.Fatalf("the bundle signature was not read as a bundle: %v, counts %+v", rec.calls, r.Counts)
	}
}

func TestLoginItemBundleAdHocWithAppleNameIsSuspicious(t *testing.T) {
	// No pass by place: the same bundle under /System/ signed ad hoc is listed.
	for _, p := range []string{weatherMenu, "/opt/x/Fake.APP", "/opt/x/Ext.appex", "/opt/x/S.xpc"} {
		x := newFx(t)
		x.dir(p + "/Contents")
		o := x.opts()
		o.Signer = (&sigCalls{}).wrap(Sig{Kind: codesig.AdHoc, Valid: true}, nil)
		o.LoginItems = loginSrc(loginItem{Label: "com.apple.fake", Program: p})
		r := x.scan(o)
		f := find(r, p)
		if f == nil || f.Group != GroupSuspicious || f.Signature != string(codesig.AdHoc) {
			t.Fatalf("%s: findings = %+v", p, r.Findings)
		}
		got := strings.Join(f.Reasons, "|")
		for _, want := range []string{reasonNoSig, reasonLogin, reasonImitate} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: reasons %q lack %q", p, got, want)
			}
		}
	}
}

func TestLoginItemBundleUnknownSignatureAsBefore(t *testing.T) {
	for _, sg := range []Signer{
		(&sigCalls{}).wrap(Sig{Kind: codesig.Unknown}, errors.New("timeout")),
		(&sigCalls{}).wrap(Sig{Kind: codesig.Unknown}, nil),
	} {
		x := newFx(t)
		x.dir(weatherMenu + "/Contents")
		o := x.opts()
		o.Signer = sg
		o.LoginItems = loginSrc(loginItem{Label: "com.apple.weather.menu", Program: weatherMenu})
		r := x.scan(o)
		f := find(r, weatherMenu)
		if f == nil || f.Group != GroupSuspicious || f.Signature != "" {
			t.Fatalf("findings = %+v", r.Findings)
		}
		if got := strings.Join(f.Reasons, "|"); got != reasonLogin+"|"+reasonImitate {
			t.Errorf("reasons = %q", got)
		}
		if r.Counts.Unreadable != 1 || r.Verdict == VerdictClean {
			t.Errorf("counts %+v verdict %v", r.Counts, r.Verdict)
		}
	}
	// A folder with no bundle name is not read for a signature.
	x := newFx(t)
	x.dir("/opt/x/plain")
	o := x.opts()
	rec := &sigCalls{}
	o.Signer = rec.wrap(Sig{Kind: codesig.Apple, Valid: true}, nil)
	o.LoginItems = loginSrc(loginItem{Label: "com.apple.plain", Program: "/opt/x/plain"})
	r := x.scan(o)
	if f := find(r, "/opt/x/plain"); f == nil || f.Group != GroupSuspicious || len(rec.calls) != 0 {
		t.Fatalf("findings = %+v calls %v", r.Findings, rec.calls)
	}
	// A file named like a bundle is a file: no bundle read.
	x = newFx(t)
	x.put("/opt/x/File.app", macho("f"), 0o755)
	o = x.opts()
	rec = &sigCalls{}
	o.Signer = rec.wrap(Sig{Kind: codesig.Apple, Valid: true}, nil)
	o.LoginItems = loginSrc(loginItem{Label: "com.apple.file", Program: "/opt/x/File.app"})
	x.scan(o)
	if rec.bundleCalls("File.app") != 0 {
		t.Fatalf("a file was read as a bundle: %v", rec.calls)
	}
}

func TestBundleSignatureIsCached(t *testing.T) {
	x := newFx(t)
	x.dir(weatherMenu + "/Contents")
	o := x.opts()
	rec := &sigCalls{}
	o.Signer = rec.wrap(Sig{Kind: codesig.Apple, Valid: true}, nil)
	o.LoginItems = loginSrc(
		loginItem{Label: "com.apple.weather.menu", Program: weatherMenu},
		loginItem{Label: "com.apple.weather.other", Program: weatherMenu},
	)
	r := x.scan(o)
	if find(r, weatherMenu) != nil {
		t.Fatalf("findings = %+v", r.Findings)
	}
	if n := rec.bundleCalls("/WeatherMenu.app"); n != 1 || r.Counts.Signatures != 1 {
		t.Fatalf("bundle reads %d, counted %d: %v", n, r.Counts.Signatures, rec.calls)
	}
}
