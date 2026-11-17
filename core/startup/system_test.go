//go:build preentest

package startup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/codesig"
)

const sysUID = 502 // the person of these tests; the engine's own id is 501

func (m *fakeMac) person(t *testing.T) Person {
	t.Helper()
	h, err := filepath.EvalSymlinks(m.home)
	if err != nil {
		t.Fatal(err)
	}
	return Person{UID: sysUID, Home: h}
}

func (m *fakeMac) agentsAll() string { return filepath.Join(m.sys, "Library/LaunchAgents") }

// baseFor answers the questions about the domains of person 502.
func (m *fakeMac) baseFor() {
	m.set("print gui/502", 0, domainText("gui/502"))
	m.set("print-disabled gui/502", 0, disabledText(nil))
	m.set("print-disabled system", 0, disabledText(nil))
}

// job puts a plist of label in dir and, when program is not empty, the program
// file below the fake system root.
func (m *fakeMac) job(t *testing.T, dir, label, program string) string {
	t.Helper()
	p := filepath.Join(dir, label+".plist")
	put(t, p, agentPlist(label, program, ""))
	if program != "" {
		put(t, filepath.Join(m.sys, program), "x")
	}
	return p
}

// signers sets the signer: the answer of each path, and an error for a path
// that is not in the table. It records the paths it was asked about.
type signers struct {
	mu    sync.Mutex
	facts map[string]codesig.Facts
	errs  map[string]error
	asked []string
}

func (s *signers) fn(path string) (codesig.Facts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, path)
	if e, ok := s.errs[path]; ok {
		return codesig.Facts{Kind: codesig.Unknown}, e
	}
	if f, ok := s.facts[path]; ok {
		return f, nil
	}
	return codesig.Facts{Kind: codesig.Unknown}, errors.New("not in the table")
}

func newSigners(t *testing.T) *signers {
	s := &signers{facts: map[string]codesig.Facts{}, errs: map[string]error{}}
	t.Cleanup(SetSignerForTest(s.fn))
	return s
}

func byLabel(l SystemList) map[string]Row {
	out := map[string]Row{}
	for _, r := range l.Rows {
		out[r.Label] = r
	}
	return out
}

func TestSystemRowsListsBothFoldersAndNothingElse(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	newSigners(t)
	m.job(t, m.daemonDir(), "com.example.daemon", "/opt/example/daemon")
	m.job(t, m.agentsAll(), "com.example.agent", "/opt/example/agent")
	// A subfolder with a plist in it, a folder named like a plist, a file that
	// is not a plist and a hidden plist are not rows.
	m.job(t, filepath.Join(m.daemonDir(), "sub"), "com.example.deep", "/opt/example/deep")
	if err := os.MkdirAll(filepath.Join(m.daemonDir(), "dir.plist"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(m.daemonDir(), "readme.txt"), "x")
	put(t, filepath.Join(m.daemonDir(), ".hidden.plist"), agentPlist("com.example.hidden", "/opt/x", ""))
	// A plist that is a link is not read.
	target := filepath.Join(t.TempDir(), "real.plist")
	put(t, target, agentPlist("com.example.linked", "/opt/example/linked", ""))
	if err := os.Symlink(target, filepath.Join(m.daemonDir(), "com.example.linked.plist")); err != nil {
		t.Fatal(err)
	}
	// The person's own agents are not part of this reading.
	m.job(t, m.agentDir(), "com.example.mine", "/opt/example/mine")

	before := hashTree(t, m.home, m.sys)
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	if after := hashTree(t, m.home, m.sys); !equalMaps(before, after) {
		t.Error("SystemRows changed a file")
	}
	got := byLabel(list)
	if len(got) != 3 {
		t.Fatalf("rows: %v", labels(list.Rows))
	}
	d, a, l := got["com.example.daemon"], got["com.example.agent"], got["com.example.linked"]
	if d.Kind != KindDaemon || d.Scope != ScopeSystem || d.Domain != "system" || d.Change != ChangeAdministrator || d.Program != "/opt/example/daemon" {
		t.Errorf("daemon: %+v", d)
	}
	if a.Kind != KindAgent || a.Scope != ScopeAllUsers || a.Domain != "gui" || a.Program != "/opt/example/agent" {
		t.Errorf("agent: %+v", a)
	}
	if l.State != StateUnreadable || !hasLock(l, ReasonLink) || l.Program != "" || l.Signature != "" {
		t.Errorf("link: %+v", l)
	}
	for _, r := range list.Rows {
		if !strings.HasPrefix(r.Plist, m.daemonDir()) && !strings.HasPrefix(r.Plist, m.agentsAll()) {
			t.Errorf("a row of another folder: %s", r.Plist)
		}
	}
	if list.More != 0 || len(list.Notes) != 0 {
		t.Errorf("notes %v more %d", list.Notes, list.More)
	}
}

// The agent's domain is gui/<uid> with the uid that was passed, and only the
// read forms run.
func TestSystemRowsAsksForThePassedUID(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	newSigners(t)
	m.job(t, m.agentsAll(), "com.example.agent", "/opt/example/agent")
	m.job(t, m.daemonDir(), "com.example.daemon", "/opt/example/daemon")
	m.set("print gui/502/com.example.agent", 0, serviceText("gui/502", "com.example.agent", filepath.Join(m.agentsAll(), "com.example.agent.plist"), "pid = 77"))
	m.set("print-disabled gui/502", 0, disabledText(map[string]bool{"com.example.agent": true}, "com.example.agent"))
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	a := byLabel(list)["com.example.agent"]
	if a.Loaded != Yes || a.Enabled != Off || a.Running != Yes || a.PID != 77 {
		t.Errorf("agent state: %+v", a)
	}
	asked := strings.Join(m.lc.calls, "\n")
	for _, want := range []string{"print gui/502", "print-disabled gui/502", "print gui/502/com.example.agent", "print system/com.example.daemon", "print-disabled system"} {
		if !strings.Contains(asked, want) {
			t.Errorf("not asked: %s\n%s", want, asked)
		}
	}
	for _, c := range m.lc.calls {
		f := strings.Fields(c)
		if f[0] != "print" && f[0] != "print-disabled" {
			t.Errorf("launchctl %s", c)
		}
		if strings.Contains(c, "gui/501") {
			t.Errorf("the engine's own id: %s", c)
		}
	}
}

// What the plists say is dropped as the list of the person drops it: a token
// in the arguments or the environment is in no row, note or line.
func TestSystemRowsDropSecrets(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	s := newSigners(t)
	put(t, filepath.Join(m.sys, "usr/local/bin/tunnel"), "x")
	s.facts["/usr/local/bin/tunnel"] = codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd"}
	put(t, filepath.Join(m.daemonDir(), "com.cloudflare.cloudflared.plist"), secretPlist("com.cloudflare.cloudflared"))
	m.set("print system/com.cloudflare.cloudflared", 0, serviceText("system", "com.cloudflare.cloudflared", filepath.Join(m.daemonDir(), "com.cloudflare.cloudflared.plist"), "pid = 55"))
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(list)
	if strings.Contains(string(b), "TOKEN") || strings.Contains(string(b), "--token") {
		t.Errorf("a secret is in the list: %s", b)
	}
	d := byLabel(list)["com.cloudflare.cloudflared"]
	if d.Program != "/usr/local/bin/tunnel" || d.Running != Yes || d.Signature != "developer-id" {
		t.Errorf("daemon: %+v", d)
	}
	for _, c := range s.asked {
		if strings.Contains(c, "TOKEN") {
			t.Errorf("the signer was asked about %s", c)
		}
	}
}

// The tie rules are the ones of the person's list: the same plists give the
// same answers in the system folders and in the person's folder.
func TestSystemRowsTieLikeThePersonsRows(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	newSigners(t)
	app := filepath.Join(m.sys, "Applications", "Foo.app")
	put(t, filepath.Join(app, "Contents/Info.plist"), m.plistInfo("Foo", "com.foo.app"))
	put(t, filepath.Join(app, "Contents/MacOS/helper"), "x")
	put(t, filepath.Join(app, "Contents/Info.plist"), m.plistInfo("Foo", "com.foo.app"))
	resolved, _ := filepath.EvalSymlinks(app)
	bodies := map[string]string{
		// rule 1: the program lies inside the app
		"com.vendor.inside": launchPlistText(`<key>Label</key><string>com.vendor.inside</string><key>ProgramArguments</key><array><string>` + resolved + `/Contents/MacOS/helper</string></array>`),
		// rule 3: the plist declares the app
		"com.vendor.declared": launchPlistText(`<key>Label</key><string>com.vendor.declared</string><key>ProgramArguments</key><array><string>/opt/x/d</string></array><key>AssociatedBundleIdentifiers</key><string>com.foo.app</string>`),
		// rule 4: the label is the app's id
		"com.foo.app": agentPlist("com.foo.app", "/opt/x/e", ""),
		// the app it names is gone
		"com.vendor.gone": launchPlistText(`<key>Label</key><string>com.vendor.gone</string><key>ProgramArguments</key><array><string>/opt/x/g</string></array><key>AssociatedBundleIdentifiers</key><string>com.gone.app</string>`),
	}
	put(t, filepath.Join(m.sys, "opt/x/d"), "x")
	put(t, filepath.Join(m.sys, "opt/x/e"), "x")
	put(t, filepath.Join(m.sys, "opt/x/g"), "x")
	for l, b := range bodies {
		put(t, filepath.Join(m.daemonDir(), l+".plist"), b)
	}
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	sys := byLabel(list)
	// The same plists in the person's folder, read by the person's list.
	for l := range bodies {
		if err := os.Remove(filepath.Join(m.daemonDir(), l+".plist")); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(m.agentDir(), l+".plist"), bodies[l])
	}
	m.base()
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	own := map[string]Row{}
	for _, r := range snap.Rows {
		own[r.Label] = r
	}
	wantMatch := map[string]string{"com.vendor.inside": MatchProgram, "com.vendor.declared": MatchDeclared, "com.foo.app": MatchID, "com.vendor.gone": ""}
	for l, wm := range wantMatch {
		s, o := sys[l], own[l]
		if s.Match != wm || s.App != o.App || s.AppName != o.AppName || s.AppPath != o.AppPath || s.Match != o.Match ||
			s.GoneApp != o.GoneApp || s.Broken != o.Broken || s.BrokenWhy != o.BrokenWhy || s.ProgramState != o.ProgramState {
			t.Errorf("%s:\nsystem %+v\nperson %+v", l, s, o)
		}
	}
	if r := sys["com.vendor.gone"]; !r.Broken || r.GoneApp != "com.gone.app" {
		t.Errorf("gone app: %+v", r)
	}
	if r := sys["com.vendor.inside"]; r.App != "com.foo.app" {
		t.Errorf("inside: %+v", r)
	}
}

func TestSystemRowsCarryEachSignatureKind(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	s := newSigners(t)
	kinds := []struct {
		label string
		f     codesig.Facts
		err   error
		want  string
		by    string
	}{
		{"com.k.devid", codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd"}, nil, "developer-id", "Example Ltd"},
		{"com.k.store", codesig.Facts{Kind: codesig.AppStore, SignedBy: "Store Dev"}, nil, "app-store", "Store Dev"},
		{"com.k.adhoc", codesig.Facts{Kind: codesig.AdHoc}, nil, "ad-hoc", ""},
		{"com.k.unsigned", codesig.Facts{Kind: codesig.Unsigned}, nil, "unsigned", ""},
		{"com.k.broken", codesig.Facts{Kind: codesig.Broken, SignedBy: "Broken Ltd"}, nil, "broken", "Broken Ltd"},
		{"com.k.unknown", codesig.Facts{Kind: codesig.Unknown}, nil, "unknown", ""},
		{"com.k.weird", codesig.Facts{Kind: codesig.Kind("weird"), SignedBy: "X"}, nil, "unknown", ""},
		{"com.k.ctl", codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Bad\nName"}, nil, "developer-id", ""},
		{"com.k.fail", codesig.Facts{}, errors.New("framework failed"), "unknown", ""},
		{"com.k.link", codesig.Facts{}, codesig.ErrLink, "unknown", ""},
		{"com.k.budget", codesig.Facts{}, codesig.ErrBudget, "unknown", ""},
		{"com.k.busy", codesig.Facts{}, codesig.ErrBusy, "unknown", ""},
		{"com.k.timeout", codesig.Facts{}, codesig.ErrTimeout, "unknown", ""},
	}
	for _, k := range kinds {
		prog := "/opt/k/" + k.label
		m.job(t, m.daemonDir(), k.label, prog)
		if k.err != nil {
			s.errs[prog] = k.err
		} else {
			s.facts[prog] = k.f
		}
	}
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	got := byLabel(list)
	if len(got) != len(kinds) {
		t.Fatalf("rows: %v", labels(list.Rows))
	}
	for _, k := range kinds {
		r := got[k.label]
		if r.Signature != k.want || r.SignedBy != k.by {
			t.Errorf("%s: signature %q signed_by %q, want %q %q", k.label, r.Signature, r.SignedBy, k.want, k.by)
		}
	}
}

// An interpreter job is checked by its program, not its script. A program that
// is missing is not asked about, and a row with no program has no signature.
func TestSystemRowsSignTheProgramOnly(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	s := newSigners(t)
	put(t, filepath.Join(m.sys, "opt/tools/job.sh"), "x")
	put(t, filepath.Join(m.daemonDir(), "com.s.script.plist"), launchPlistText(
		`<key>Label</key><string>com.s.script</string><key>ProgramArguments</key><array><string>/bin/bash</string><string>/opt/tools/job.sh</string></array>`))
	s.facts["/bin/bash"] = codesig.Facts{Kind: codesig.Apple}
	m.job(t, m.daemonDir(), "com.s.gone", "")
	put(t, filepath.Join(m.daemonDir(), "com.s.gone.plist"), agentPlist("com.s.gone", "/opt/nowhere/x", ""))
	put(t, filepath.Join(m.daemonDir(), "com.s.noprog.plist"), launchPlistText(`<key>Label</key><string>com.s.noprog</string>`))
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	got := byLabel(list)
	if r := got["com.s.script"]; r.Program != "/bin/bash" || r.Script != "/opt/tools/job.sh" || r.Signature != "apple" {
		t.Errorf("script job: %+v", r)
	}
	if r := got["com.s.gone"]; r.ProgramState != ProgramMissing || r.Signature != "unknown" || r.SignedBy != "" {
		t.Errorf("missing program: %+v", r)
	}
	if r := got["com.s.noprog"]; r.Program != "" || r.Signature != "" || r.SignedBy != "" {
		t.Errorf("no program: %+v", r)
	}
	for _, p := range s.asked {
		if p == "/opt/tools/job.sh" || p == "/opt/nowhere/x" || p == "" {
			t.Errorf("the signer was asked about %q", p)
		}
	}
}

// Over budget the signer says so for the rest: those rows are unknown, still
// listed, and the reading does not fail.
func TestSystemRowsOverBudgetAreUnknown(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	var mu sync.Mutex
	n := 0
	t.Cleanup(SetSignerForTest(func(path string) (codesig.Facts, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		if n > 2 {
			return codesig.Facts{Kind: codesig.Unknown}, codesig.ErrBudget
		}
		return codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd"}, nil
	}))
	for i := 0; i < 5; i++ {
		m.job(t, m.daemonDir(), fmt.Sprintf("com.b.j%d", i), fmt.Sprintf("/opt/b/p%d", i))
	}
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 5 {
		t.Fatalf("rows %d", len(list.Rows))
	}
	c := map[string]int{}
	for _, r := range list.Rows {
		c[r.Signature]++
	}
	if c["developer-id"] != 2 || c["unknown"] != 3 {
		t.Errorf("signatures: %v", c)
	}
}

// With no signer answering at all, every row is unknown and every row is listed.
func TestSystemRowsWithASignerThatFails(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	m.job(t, m.daemonDir(), "com.f.one", "/opt/f/one")
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	if r := byLabel(list)["com.f.one"]; r.Signature != "unknown" {
		t.Errorf("%+v", r)
	}
}

func TestAnAppleProgramUnderAnotherLabelIsLocked(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	s := newSigners(t)
	m.job(t, m.daemonDir(), "com.vendor.sneaky", "/opt/v/sneaky")
	m.job(t, m.daemonDir(), "com.vendor.plain", "/opt/v/plain")
	m.job(t, m.daemonDir(), "com.apple.real", "/opt/v/real")
	s.facts["/opt/v/sneaky"] = codesig.Facts{Kind: codesig.Apple, SignedBy: "Software Signing"}
	s.facts["/opt/v/plain"] = codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd"}
	s.facts["/opt/v/real"] = codesig.Facts{Kind: codesig.Apple}
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	got := byLabel(list)
	if r := got["com.vendor.sneaky"]; !hasLock(r, ReasonApple) || r.WhyNot != ReasonApple || r.Locks[0] != ReasonApple {
		t.Errorf("sneaky: %+v", r)
	}
	if r := got["com.vendor.plain"]; hasLock(r, ReasonApple) || r.WhyNot != "" {
		t.Errorf("plain: %+v", r)
	}
	// A label that is Apple's has the lock once.
	if r := got["com.apple.real"]; len(r.Locks) != 1 || r.Locks[0] != ReasonApple {
		t.Errorf("real: %+v", r)
	}
}

func TestSystemRowsAreBoundedAndSayWhat(t *testing.T) {
	if MaxSystemRows != 1000 {
		t.Fatalf("the bound is %d", MaxSystemRows)
	}
	m := newMac(t)
	m.baseFor()
	newSigners(t)
	for i := 0; i < 5; i++ {
		m.job(t, m.daemonDir(), fmt.Sprintf("com.c.j%d", i), "")
	}
	defer func(v int) { maxSystemRows = v }(maxSystemRows)
	maxSystemRows = 3
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 3 || list.More != 2 {
		t.Fatalf("rows %d more %d", len(list.Rows), list.More)
	}
	for i, r := range list.Rows {
		if r.ID != fmt.Sprintf("r%d", i+1) {
			t.Errorf("id %s", r.ID)
		}
	}
	say := strings.Join(list.Notes, "\n")
	if !strings.Contains(say, "only the first 3 are listed and 2 are not") {
		t.Errorf("notes: %v", list.Notes)
	}
}

func TestSystemRowsAtTheRealBound(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	newSigners(t)
	for i := 0; i < MaxSystemRows+5; i++ {
		put(t, filepath.Join(m.daemonDir(), fmt.Sprintf("com.n.j%04d.plist", i)), launchPlistText(fmt.Sprintf(`<key>Label</key><string>com.n.j%04d</string>`, i)))
	}
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != MaxSystemRows || list.More != 5 {
		t.Errorf("rows %d more %d", len(list.Rows), list.More)
	}
	found := false
	for _, n := range list.Notes {
		found = found || strings.Contains(n, "so only the first 1000 are listed and 5 are not")
	}
	if !found {
		t.Errorf("notes: %v", list.Notes)
	}
}

func TestARowHoldsNothingOfTheCertificateOwner(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	s := newSigners(t)
	m.job(t, m.daemonDir(), "com.t.one", "/opt/t/one")
	s.facts["/opt/t/one"] = codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd", Identifier: "com.t.one", CDHash: "00ff"}
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(list)
	low := strings.ToLower(string(b))
	for _, w := range []string{`"team`, "team_id", "teamid", "cdhash", "00ff", `"identifier`} {
		if strings.Contains(low, w) {
			t.Errorf("the list holds %q: %s", w, b)
		}
	}
	if s := fmt.Sprintf("%+v %#v", list.Rows[0], list.Rows[0]); strings.Contains(strings.ToLower(s), "team:") {
		t.Errorf("printed: %s", s)
	}
	if !strings.Contains(string(b), `"signature":"developer-id"`) || !strings.Contains(string(b), `"signed_by":"Example Ltd"`) {
		t.Errorf("fields missing: %s", b)
	}
}

// The new fields are additive: the rows of the person's own list do not have
// them in their JSON.
func TestTheNewFieldsAreOmittedWhenEmpty(t *testing.T) {
	b, _ := json.Marshal(Row{ID: "r1"})
	if strings.Contains(string(b), "signature") || strings.Contains(string(b), "signed_by") {
		t.Errorf("%s", b)
	}
	m := newMac(t)
	m.base()
	m.job(t, m.agentDir(), "com.mine.one", "/opt/mine/one")
	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(snap)
	if strings.Contains(string(j), "signature") || strings.Contains(string(j), "signed_by") {
		t.Errorf("Take rows carry a signature: %s", j)
	}
}

func TestSystemRowsRefuseABadPersonAndAnEndedContext(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	newSigners(t)
	p := m.person(t)
	for name, bad := range map[string]Person{
		"root":          {UID: 0, Home: p.Home},
		"relative home": {UID: sysUID, Home: "Users/x"},
		"unclean home":  {UID: sysUID, Home: p.Home + "/../x"},
		"no home":       {UID: sysUID},
	} {
		if _, err := SystemRows(context.Background(), bad); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SystemRows(ctx, p); err == nil {
		t.Error("an ended context is accepted")
	}
	if len(m.lc.calls) != 0 {
		t.Errorf("launchctl was run: %v", m.lc.calls)
	}
}

// The lock managed is named and has a plain sentence, and nothing sets it.
func TestTheManagedLockIsReserved(t *testing.T) {
	if ReasonManaged != "managed" {
		t.Errorf("%q", ReasonManaged)
	}
	found := false
	for _, r := range lockOrder {
		found = found || r == ReasonManaged
	}
	if !found {
		t.Error("managed is not in the order of the locks")
	}
	m := newMac(t)
	m.baseFor()
	newSigners(t)
	m.job(t, m.daemonDir(), "com.m.one", "/opt/m/one")
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list.Rows {
		if hasLock(r, ReasonManaged) {
			t.Errorf("%+v", r)
		}
	}
}

// vetArgsFor accepts the person's domain and no other, and the engine's own
// check is unchanged.
func TestVetForAPersonPinsThatPerson(t *testing.T) {
	if vetArgsFor([]string{"print", "gui/502"}, 502) != nil || vetArgsFor([]string{"print", "gui/501"}, 502) == nil {
		t.Error("the person's domain is not pinned")
	}
	if vetArgsFor([]string{"print", "gui/502/com.x.y"}, 502) != nil || vetArgsFor([]string{"print", "gui/501/com.x.y"}, 502) == nil {
		t.Error("the person's service is not pinned")
	}
	if vetArgsFor([]string{"disable", "gui/502/com.x.y"}, 502) == nil || vetArgsFor([]string{"print", "gui/502", "x"}, 502) == nil {
		t.Error("another form passes")
	}
	if vetArgs([]string{"print", "gui/501"}) != nil || vetArgs([]string{"print", "gui/502"}) == nil {
		t.Error("the engine's own check changed")
	}
}

// The person's path pins the person it was given: an asker that was built with
// another user id by mistake gets its form refused, and launchctl is not run.
func TestThePersonsPathRefusesAnotherUID(t *testing.T) {
	m := newMac(t)
	a := &asker{ctx: context.Background(), uid: 777, forPerson: true, person: sysUID}
	for _, f := range []form{formPrintGUI, formPrintDisabledGUI} {
		r, err := a.ask(f, "")
		if err != nil || r.Status != answerUnknown {
			t.Errorf("form %d: %+v %v", f, r, err)
		}
	}
	r, err := a.ask(formPrintGUIService, "com.x.y")
	if err != nil || r.Status != answerUnknown {
		t.Errorf("service: %+v %v", r, err)
	}
	if len(m.lc.calls) != 0 {
		t.Errorf("launchctl was run: %v", m.lc.calls)
	}
	// An ordinary asker is still pinned to the engine's own id (501).
	b := &asker{ctx: context.Background(), uid: sysUID}
	if r, _ := b.ask(formPrintGUI, ""); r.Status != answerUnknown || len(m.lc.calls) != 0 {
		t.Errorf("the engine's own check is gone: %+v %v", r, m.lc.calls)
	}
}

// The signing step has one budget for all rows: after it the rest are unknown
// and one note says so.
func TestSigningHasOneOverallBudget(t *testing.T) {
	m := newMac(t)
	m.baseFor()
	var mu sync.Mutex
	n := 0
	t.Cleanup(SetSignerForTest(func(path string) (codesig.Facts, error) {
		mu.Lock()
		n++
		mu.Unlock()
		time.Sleep(40 * time.Millisecond)
		return codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd"}, nil
	}))
	for i := 0; i < 8; i++ {
		m.job(t, m.daemonDir(), fmt.Sprintf("com.q.j%d", i), fmt.Sprintf("/opt/q/p%d", i))
	}
	defer func(v time.Duration) { signBudget = v }(signBudget)
	signBudget = 100 * time.Millisecond
	list, err := SystemRows(context.Background(), m.person(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 8 {
		t.Fatalf("rows %d", len(list.Rows))
	}
	signed, unknown := 0, 0
	for _, r := range list.Rows {
		switch r.Signature {
		case "developer-id":
			signed++
		case "unknown":
			unknown++
		}
	}
	if signed == 0 || unknown == 0 || signed+unknown != 8 || n != signed {
		t.Errorf("signed %d unknown %d asked %d", signed, unknown, n)
	}
	notes := 0
	for _, x := range list.Notes {
		if strings.Contains(x, "were not checked") {
			notes++
		}
	}
	if notes != 1 {
		t.Errorf("notes: %v", list.Notes)
	}
}

func TestTheSigningBudgetIsTwentySeconds(t *testing.T) {
	if signBudget != 20*time.Second {
		t.Errorf("%v", signBudget)
	}
}
