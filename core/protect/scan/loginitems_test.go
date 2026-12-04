package scan

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func loginSrc(items ...loginItem) loginSource {
	return func(context.Context) ([]loginItem, int, error) { return items, 0, nil }
}

func TestLoginItemProgramIsScanned(t *testing.T) {
	x := newFx(t)
	data := macho("login-sample")
	x.put("/opt/login/evil", data, 0o755)
	o := x.opts(hashRule("test.login", string(data)))
	o.LoginItems = loginSrc(loginItem{Label: "Evil Helper", Program: "/opt/login/evil"})
	r := x.scan(o)
	f := find(r, "/opt/login/evil")
	if f == nil || f.StartedBy != "Login item Evil Helper" || r.Counts.LoginItems != 1 {
		t.Fatalf("findings %+v counts %+v", r.Findings, r.Counts)
	}
}

func TestLoginItemStartsAtLogin(t *testing.T) {
	// No rule matches. The item starts at login and has no valid signature:
	// that makes it Suspicious, which proves the login flag was set.
	x := newFx(t)
	x.put("/opt/login/prog", macho("unknown"), 0o755)
	o := x.opts()
	o.LoginItems = loginSrc(loginItem{Label: "Helper", Program: "/opt/login/prog"})
	r := x.scan(o)
	f := find(r, "/opt/login/prog")
	if f == nil || f.Group != GroupSuspicious || !strings.Contains(strings.Join(f.Reasons, " "), reasonLogin) {
		t.Errorf("findings = %+v", r.Findings)
	}
	// The same program, not a login item: nothing.
	o.LoginItems = loginSrc()
	if r := x.scan(o); len(r.Findings) != 0 {
		t.Errorf("findings = %+v", r.Findings)
	}
}

func TestLoginItemSourceErrorIsNeverClean(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	if tagged {
		if r := x.scan(o); r.Verdict != VerdictClean {
			t.Fatalf("baseline is %s: %v %v", r.Verdict, r.NotRead, r.Notes)
		}
	}
	o.LoginItems = func(context.Context) ([]loginItem, int, error) { return nil, 0, errors.New("boom /secret") }
	r := x.scan(o)
	if r.Verdict == VerdictClean || !notReadHas(r, "login items") {
		t.Errorf("verdict %s, not read %v", r.Verdict, r.NotRead)
	}
	if len(r.Notes) == 0 || strings.Contains(strings.Join(r.Notes, ""), "secret") {
		t.Errorf("notes = %v", r.Notes)
	}
	// Records that could not be read count the same.
	o.LoginItems = func(context.Context) ([]loginItem, int, error) { return nil, 2, nil }
	if r := x.scan(o); r.Verdict == VerdictClean || !notReadHas(r, "2 records") {
		t.Errorf("unread records: %s %v", r.Verdict, r.NotRead)
	}
}

func TestLoginItemWithNoNamedProgramIsListed(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	o.LoginItems = loginSrc(
		loginItem{Label: "NoProgram"},
		loginItem{Label: "Hidden", Hidden: true},
		loginItem{Label: "Relative", Program: "bin/x"},
		loginItem{Label: "Bad\x01Name"},
		loginItem{Label: "HiddenScript", Hidden: true, Script: "/opt/x.sh"},
	)
	r := x.scan(o)
	for _, w := range []string{"Login item NoProgram", "Login item Hidden", "Login item Relative", "Login item HiddenScript", `"Login item Bad\x01Name"`} {
		if !notReadHas(r, w) {
			t.Errorf("missing %q in %v", w, r.NotRead)
		}
	}
	if r.Verdict == VerdictClean {
		t.Error("clean")
	}
}

func TestLoginItemLinkIsNotReadThrough(t *testing.T) {
	x := newFx(t)
	data := macho("linked-login")
	x.put("/opt/real/prog", data, 0o755)
	x.dir("/opt/login")
	x.link("/opt/login/run", x.disk("/opt/real/prog"))
	o := x.opts(hashRule("test.link", string(data)))
	o.LoginItems = loginSrc(loginItem{Label: "Linked", Program: "/opt/login/run"})
	r := x.scan(o)
	if len(r.Findings) != 0 || find(r, "/opt/real/prog") != nil {
		t.Errorf("read through a link: %+v", r.Findings)
	}
	if !notReadHas(r, "Login item Linked", "a link, not followed") || r.Verdict == VerdictClean {
		t.Errorf("verdict %s, not read %v", r.Verdict, r.NotRead)
	}
}

func TestDisabledLoginItemDoesNotStartAtLogin(t *testing.T) {
	for enabled, want := range map[string]bool{"off": false, "on": true, "unknown": true} {
		x := newFx(t)
		x.put("/opt/login/prog", macho("unknown"), 0o755)
		o := x.opts()
		o.LoginItems = loginSrc(loginItem{Label: "H", Program: "/opt/login/prog", Enabled: enabled})
		r := x.scan(o)
		if got := find(r, "/opt/login/prog") != nil; got != want {
			t.Errorf("enabled %q: suspicious = %v, want %v (%+v)", enabled, got, want, r.Findings)
		}
	}
}

func TestLoginItemWithoutProgramBranches(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	o.LoginItems = loginSrc(
		loginItem{Label: "GoneApp", Gone: true},
		loginItem{Label: "GoneToo", Gone: true},
		loginItem{Label: "RunsNow", Running: true},
		loginItem{Label: "Unknown"},
		loginItem{Label: "HiddenGone", Gone: true, Hidden: true},
	)
	r := x.scan(o)
	if notReadHas(r, "GoneApp") || notReadHas(r, "GoneToo") || notReadHas(r, "RunsNow") {
		t.Errorf("a quiet case is in NotRead: %v", r.NotRead)
	}
	if !notReadHas(r, "Login item Unknown") || !notReadHas(r, "HiddenGone") || r.Verdict == VerdictClean {
		t.Errorf("not read %v", r.NotRead)
	}
	if !strings.Contains(strings.Join(r.Notes, "|"), "2 login items belong to an app that is not installed") {
		t.Errorf("notes = %v", r.Notes)
	}
	// with only the quiet cases the notes are the only trace
	o.LoginItems = loginSrc(loginItem{Label: "GoneApp", Gone: true}, loginItem{Label: "RunsNow", Running: true})
	if r := x.scan(o); len(r.NotRead) != 0 {
		t.Errorf("not read %v", r.NotRead)
	}
}

func TestAppServiceIsLabelledAsOne(t *testing.T) {
	x := newFx(t)
	data := macho("service")
	x.put("/opt/svc/prog", data, 0o755)
	o := x.opts(hashRule("test.svc", string(data)))
	o.LoginItems = loginSrc(loginItem{Kind: "app-service", Label: "com.x.daemon", Program: "/opt/svc/prog"})
	if f := find(x.scan(o), "/opt/svc/prog"); f == nil || f.StartedBy != "App service com.x.daemon" {
		t.Errorf("finding = %+v", f)
	}
}

func TestMoreLoginItemsThanTheCapAreListed(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	items := make([]loginItem, MaxLoginItems+1)
	for i := range items {
		items[i] = loginItem{Label: "g", Gone: true}
	}
	o.LoginItems = loginSrc(items...)
	r := x.scan(o)
	if !notReadHas(r, "login items", "the rest were not read") || r.Counts.LoginItems != MaxLoginItems {
		t.Errorf("not read %v counts %d", r.NotRead, r.Counts.LoginItems)
	}
}
