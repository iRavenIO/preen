//go:build preentest

package startup

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
)

const cellarProgram = "/opt/homebrew/Cellar/cloudflared/2026.1.0/bin/cloudflared"

// linkWorld puts a program behind links on the fake Mac: the real file in the
// Cellar, a link to it in /opt/homebrew/bin and a chain of two links in
// /usr/local/bin.
func linkWorld(t *testing.T) *fakeMac {
	m := newMac(t)
	put(t, filepath.Join(m.sys, cellarProgram), "x")
	mk := func(link, target string) {
		p := filepath.Join(m.sys, link)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	mk("opt/homebrew/bin/cloudflared", "../Cellar/cloudflared/2026.1.0/bin/cloudflared")
	mk("opt/homebrew/bin/step2", "cloudflared")
	mk("usr/local/bin/chain", "/opt/homebrew/bin/step2")
	mk("opt/homebrew/bin/nowhere", "../Cellar/gone/bin/gone")
	return m
}

func judgeProgram(t *testing.T, program string) DaemonJudgement {
	t.Helper()
	k := apps.LaunchKeys{Label: "com.cloudflare.cloudflared", Program: program}
	return JudgeDaemon(DaemonFacts{Label: k.Label, Keys: k, Index: &fakeIndex{}, Protected: protectedIs(), SelfExe: "/opt/preen"})
}

// Rule 14. A program reached through a link is judged by the path the link
// leads to, and the row shows that path. It is no longer "cannot be told".
// Mutation caught: the look-up does not follow links; the row keeps the link.
func TestAProgramThroughALinkIsJudgedByWhereItLeads(t *testing.T) {
	linkWorld(t)
	for _, program := range []string{"/opt/homebrew/bin/cloudflared", "/opt/homebrew/bin/step2", "/usr/local/bin/chain"} {
		j := judgeProgram(t, program)
		if j.ProgramWhy != "" || j.Judged != cellarProgram || j.Program != cellarProgram {
			t.Errorf("%s: judged %q program %q why %q", program, j.Judged, j.Program, j.ProgramWhy)
		}
	}
}

// A link that leads nowhere is a program that is gone: the row is broken for
// that, and it is not "cannot be told".
func TestALinkThatLeadsNowhereIsAProgramThatIsGone(t *testing.T) {
	m := linkWorld(t)
	put(t, filepath.Join(m.daemonDir(), "com.cloudflare.cloudflared.plist"), agentPlist("com.cloudflare.cloudflared", "/opt/homebrew/bin/nowhere", ""))
	m.base()
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := rowNamed(t, snap, "com.cloudflare.cloudflared")
	if r.ProgramState != ProgramMissing || !r.Broken || r.BrokenWhy != "its program is missing" {
		t.Errorf("%+v", r)
	}
	if j := judgeProgram(t, "/opt/homebrew/bin/nowhere"); j.ProgramWhy != "" {
		t.Errorf("why %q", j.ProgramWhy)
	}
}

// The list shows the path the link leads to, for a daemon whose program is a
// link a person owns.
func TestTheRowShowsThePathTheLinkLeadsTo(t *testing.T) {
	m := linkWorld(t)
	put(t, filepath.Join(m.daemonDir(), "com.cloudflare.cloudflared.plist"), agentPlist("com.cloudflare.cloudflared", "/opt/homebrew/bin/cloudflared", ""))
	m.base()
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := rowNamed(t, snap, "com.cloudflare.cloudflared")
	if r.Program != cellarProgram || r.ProgramState != ProgramPresent || r.Broken {
		t.Errorf("%+v", r)
	}
}

// A program that is not a link stays as written.
func TestAProgramThatIsNotALinkStaysAsWritten(t *testing.T) {
	m := linkWorld(t)
	put(t, filepath.Join(m.sys, "usr/local/bin/plain"), "x")
	if j := judgeProgram(t, "/usr/local/bin/plain"); j.Program != "/usr/local/bin/plain" || j.Judged != "/usr/local/bin/plain" {
		t.Errorf("%+v", j)
	}
	_ = m
}

// Rule 18. A service that launchd reports and a login helper of the same label
// are one row, with the facts of both.
// Mutation caught: the helper makes a second row; the merged row loses the
// helper's path, its app or its record.
func TestAServiceAndALoginHelperOfTheSameLabelAreOneRow(t *testing.T) {
	copy := theApp("com.fiplab.clipboard", "CopyClip")
	w := newWorld(copy)
	label := "com.fiplab.clipboardhelper"
	path := "/Applications/CopyClip.app/Contents/Library/LoginItems/CopyClipHelper.app"
	info := svcInfo{Path: "(submitted by smd.9)", ManagedBy: smManager, Parent: "com.fiplab.clipboard"}
	w.in.LD.AppServices = []domainService{{Domain: "gui", Label: label, Info: info}}
	w.in.LD.Svc["gui/"+label] = svcAnswer{Status: answerOK, Parsed: true, Info: info}
	w.in.Helpers = []helperItem{{ID: label, Name: "CopyClipHelper.app", Path: path, App: &w.idx.list[0]}}
	w.in.Records = loginRecords{Records: map[string]string{label: "com.fiplab.clipboard"}}
	rows := w.rows()
	if n := countLabel(rows, label); n != 1 || len(rows) != 1 {
		t.Fatalf("rows %v", labels(rows))
	}
	r := rowOf(t, rows, label)
	if r.Kind != KindAppService || r.Program != path || r.Loaded != Yes || r.App != "com.fiplab.clipboard" ||
		r.Change != ChangeSystemSettings || r.Match != MatchProgram {
		t.Errorf("%+v", r)
	}
}

// A service with another label than the helper stays a row of its own, and so
// does a helper with no service.
func TestAServiceAndAHelperOfOtherLabelsStayTwoRows(t *testing.T) {
	copy := theApp("com.fiplab.clipboard", "CopyClip")
	w := newWorld(copy)
	info := svcInfo{Path: "(submitted by smd.9)", ManagedBy: smManager, Parent: "com.fiplab.clipboard", Program: "/Applications/CopyClip.app/Contents/MacOS/x", HasProgram: true}
	w.in.LD.AppServices = []domainService{{Domain: "gui", Label: "com.fiplab.service", Info: info}}
	w.in.LD.Svc["gui/com.fiplab.service"] = svcAnswer{Status: answerOK, Parsed: true, Info: info}
	w.in.Helpers = []helperItem{{ID: "com.fiplab.helper", Name: "H.app", Path: "/Applications/CopyClip.app/Contents/Library/LoginItems/H.app", App: &w.idx.list[0]}}
	if rows := w.rows(); len(rows) != 2 {
		t.Errorf("rows %v", labels(rows))
	}
}

// Rule 18, with a helper of another app: the merge is only for the app the
// service is registered for, so two copies, or another app's helper of the same
// label, stay two rows and the service is not tied to the wrong one.
func TestAHelperOfAnotherAppIsNotMergedIntoTheService(t *testing.T) {
	one := theApp("com.fiplab.clipboard", "CopyClip")
	two := theApp("com.fiplab.clipboard.lite", "CopyClip Lite")
	w := newWorld(one, two)
	label := "com.fiplab.clipboardhelper"
	info := svcInfo{Path: "(submitted by smd.9)", ManagedBy: smManager, Parent: "com.fiplab.clipboard"}
	w.in.LD.AppServices = []domainService{{Domain: "gui", Label: label, Info: info}}
	w.in.LD.Svc["gui/"+label] = svcAnswer{Status: answerOK, Parsed: true, Info: info}
	w.in.Helpers = []helperItem{{ID: label, Name: "H.app", Path: "/Applications/CopyClip Lite.app/Contents/Library/LoginItems/H.app", App: &w.idx.list[1]}}
	rows := w.rows()
	if n := countLabel(rows, label); n != 2 {
		t.Fatalf("rows %v", labels(rows))
	}
	for _, r := range rows {
		if r.Label == label && r.Kind == KindAppService && r.App == "com.fiplab.clipboard.lite" {
			t.Errorf("the service is tied to the wrong app: %+v", r)
		}
	}
}

// The row keeps the program as the plist names it, besides the path a link
// leads to.
func TestTheRowKeepsTheProgramAsWritten(t *testing.T) {
	m := linkWorld(t)
	put(t, filepath.Join(m.daemonDir(), "com.cloudflare.cloudflared.plist"), agentPlist("com.cloudflare.cloudflared", "/opt/homebrew/bin/cloudflared", ""))
	m.base()
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := rowNamed(t, snap, "com.cloudflare.cloudflared")
	if r.Program != cellarProgram || r.ProgramAsWritten != "/opt/homebrew/bin/cloudflared" {
		t.Errorf("%q %q", r.Program, r.ProgramAsWritten)
	}
}
