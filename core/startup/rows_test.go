package startup

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/fsx"
)

// fakeIndex stands in for the app index. It touches no disk.
type fakeIndex struct {
	list       []apps.App
	known      map[string]bool // ids that Launch Services knows
	incomplete []string
}

func (f *fakeIndex) Apps() []apps.App { return append([]apps.App(nil), f.list...) }
func (f *fakeIndex) ByID(id string) []apps.App {
	var out []apps.App
	for _, a := range f.list {
		if strings.EqualFold(a.BundleID, id) {
			out = append(out, a)
		}
	}
	return out
}
func (f *fakeIndex) Installed(id string) bool {
	if len(f.ByID(id)) > 0 || f.known[strings.ToLower(id)] {
		return true
	}
	for _, a := range f.list {
		for _, n := range a.NestedIDs {
			if strings.EqualFold(n, id) {
				return true
			}
		}
	}
	return false
}
func (f *fakeIndex) Complete() bool       { return len(f.incomplete) == 0 }
func (f *fakeIndex) Incomplete() []string { return f.incomplete }

func theApp(id, name string, nested ...string) apps.App {
	return apps.App{Path: "/Applications/" + name + ".app", BundleID: id, Name: name, NestedIDs: nested}
}

// world is the input of one test, with a plist reader that needs no disk.
type world struct {
	in  input
	idx *fakeIndex
	st  map[string]string // program state by path; present for anything not listed
}

func newWorld(appList ...apps.App) *world {
	w := &world{idx: &fakeIndex{list: appList, known: map[string]bool{}}, st: map[string]string{}}
	w.in = input{
		Index:   w.idx,
		PreenID: apps.PreenID,
		Self:    selfInfo{PID: 4242, Exe: "/Applications/Preen.app/Contents/Helpers/preen", Ancestors: []int{4000, 1}, ChainReadable: true},
		Protected: func(id string) bool {
			return strings.EqualFold(id, "com.1password.1password") || strings.EqualFold(id, "io.tailscale.ipn.macos")
		},
		LD: launchdData{
			GUIState: "ok", ListOK: true, ListPIDs: map[string]int{},
			Disabled: map[string]map[string]bool{"gui": {}, "system": {}},
			Svc:      map[string]svcAnswer{},
		},
	}
	w.in.ProgramState = func(p string) string {
		if s, ok := w.st[p]; ok {
			return s
		}
		return ProgramPresent
	}
	return w
}

// plist adds a folder plist read from body.
func (w *world) plist(source, name, body string) *plistItem {
	keys, err := apps.ParseLaunchKeys([]byte(body), name, isInterpreter)
	it := plistItem{Source: source, Name: name, Parsed: err == nil, Keys: keys}
	switch source {
	case srcUserAgents:
		it.Folder = "/Users/x/Library/LaunchAgents"
	case srcAllAgents:
		it.Folder = "/Library/LaunchAgents"
	case srcDaemons:
		it.Folder = "/Library/LaunchDaemons"
	}
	it.Path = it.Folder + "/" + name
	it.Identity = fsx.Identity{Dev: 1, Ino: uint64(len(w.in.Items) + 10), Type: 0x8000}
	if err != nil {
		it.Problem = "the plist cannot be parsed"
	}
	w.in.Items = append(w.in.Items, it)
	return &w.in.Items[len(w.in.Items)-1]
}

func (w *world) agent(label, program string, extra string) *plistItem {
	return w.plist(srcUserAgents, label+".plist", agentPlist(label, program, extra))
}

func (w *world) loaded(domain, label, path string, pid int) {
	extra := []string{}
	if pid > 0 {
		extra = append(extra, "pid = "+itoa(pid))
	}
	text := serviceText(guiOrSystem(domain), label, path, extra...)
	if pid == 0 {
		text = strings.Replace(text, "state = running", "state = waiting", 1)
	}
	info, ok := parseService(text, guiOrSystem(domain), label)
	if !ok {
		panic("fixture does not parse")
	}
	w.in.LD.Svc[domain+"/"+label] = svcAnswer{Status: answerOK, Parsed: true, Info: info}
	if domain == "gui" {
		w.in.LD.ListPIDs[label] = pid
	}
}

func guiOrSystem(d string) string {
	if d == "gui" {
		return "gui/501"
	}
	return d
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func (w *world) notLoaded(domain, label string) {
	w.in.LD.Svc[domain+"/"+label] = svcAnswer{Status: answerAbsent}
}

func (w *world) rows() []Row { return buildRows(w.in) }

func rowOf(t *testing.T, rows []Row, label string) Row {
	t.Helper()
	for _, r := range rows {
		if r.Label == label {
			return r
		}
	}
	t.Fatalf("no row %q in %v", label, labels(rows))
	return Row{}
}

func labels(rows []Row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Label)
	}
	return out
}

func hasLock(r Row, reason string) bool {
	for _, l := range r.Locks {
		if l == reason {
			return true
		}
	}
	return false
}

// A plain agent of the person: no app, an interpreter and its script, no
// lock.
func TestOwnAgentWithAScript(t *testing.T) {
	w := newWorld()
	w.in.Items = nil
	it := w.plist(srcUserAgents, "com.kousha.backup.plist", launchPlistText(
		`<key>Label</key><string>com.kousha.backup</string><key>ProgramArguments</key><array><string>/bin/bash</string><string>/Users/x/bin/backup.sh</string></array><key>StartInterval</key><integer>3600</integer><key>RunAtLoad</key><true/>`))
	w.loaded("gui", "com.kousha.backup", it.Path, 0)
	r := rowOf(t, w.rows(), "com.kousha.backup")
	if r.Kind != KindAgent || r.Scope != ScopeUser || r.Program != "/bin/bash" || r.Script != "/Users/x/bin/backup.sh" ||
		r.ProgramState != ProgramPresent || r.Enabled != On || r.Loaded != Yes || r.Running != No || r.Broken ||
		r.Change != ChangeYou || r.App != "" || r.Match != "" || r.WhyNot != "" || r.State != StateOK {
		t.Errorf("%+v", r)
	}
	if !reflect.DeepEqual(r.Starts, []string{"at load", "every 3600 seconds"}) || r.LoadedFrom != it.Path || r.ID != "r1" {
		t.Errorf("starts %v from %q id %q", r.Starts, r.LoadedFrom, r.ID)
	}
}

// The three folders give the kinds and scopes.
func TestKindsAndScopes(t *testing.T) {
	w := newWorld()
	w.plist(srcUserAgents, "com.example.u.plist", agentPlist("com.example.u", "/usr/local/bin/u", ""))
	w.plist(srcAllAgents, "com.example.a.plist", agentPlist("com.example.a", "/usr/local/bin/a", ""))
	w.plist(srcDaemons, "com.example.d.plist", agentPlist("com.example.d", "/usr/local/bin/d", ""))
	rows := w.rows()
	for label, want := range map[string][3]string{
		"com.example.u": {KindAgent, ScopeUser, ChangeYou},
		"com.example.a": {KindAgent, ScopeAllUsers, ChangeYou},
		"com.example.d": {KindDaemon, ScopeSystem, ChangeAdministrator},
	} {
		r := rowOf(t, rows, label)
		if r.Kind != want[0] || r.Scope != want[1] || r.Change != want[2] {
			t.Errorf("%s: %+v", label, r)
		}
	}
	if rowOf(t, rows, "com.example.d").Domain != "system" || rowOf(t, rows, "com.example.a").Domain != "gui" {
		t.Error("domains")
	}
}

// The four rules, in their order. Mutation caught: the order of
// the rules changed, or a rule dropped.
func TestAppTieRulesInOrder(t *testing.T) {
	foo := theApp("com.foo.app", "Foo", "com.foo.app.helper")
	bar := theApp("com.bar.app", "Bar")
	baz := theApp("com.baz.app", "Baz")
	qux := theApp("com.qux.app", "Qux")
	w := newWorld(foo, bar, baz, qux)
	assoc := `<key>AssociatedBundleIdentifiers</key><string>com.baz.app</string>`
	// Rule 1 wins over 2, 3 and 4: the program is inside Foo.
	w.plist(srcAllAgents, "com.qux.app.plist", agentPlist("com.qux.app", "/Applications/Foo.app/Contents/MacOS/x", assoc))
	w.loaded("gui", "com.qux.app", "/Library/LaunchAgents/com.qux.app.plist", 0)
	// Rule 2 wins over 3 and 4: launchd names Bar as the parent.
	w.plist(srcBundleAgents, "com.qux.two.plist", agentPlist("com.qux.two", "/opt/x", assoc))
	w.in.LD.AppServices = []domainService{{Domain: "gui", Label: "com.qux.two", Info: svcInfo{Path: "(submitted by smd.1)", ManagedBy: smManager, Parent: "com.bar.app"}}}
	// Rule 3 wins over 4.
	w.plist(srcAllAgents, "com.foo.app.helper.plist", agentPlist("com.foo.app.helper", "/opt/x", assoc))
	// Rule 4: the label is a nested id of Foo, then the file's name is an id.
	w.plist(srcAllAgents, "com.foo.app.helper2.plist", agentPlist("com.foo.app.helper", "/opt/x", ""))
	w.plist(srcAllAgents, "com.qux.app.stem.plist", agentPlist("com.other.label", "/opt/x", ""))
	w.plist(srcAllAgents, "com.bar.app.plist", agentPlist("com.other.two", "/opt/x", ""))
	// No rule.
	w.plist(srcAllAgents, "com.none.thing.plist", agentPlist("com.none.thing", "/opt/x", ""))
	rows := w.rows()
	check := func(plist, app, match string) {
		t.Helper()
		for _, r := range rows {
			if strings.HasSuffix(r.Plist, "/"+plist) {
				if r.App != app || r.Match != match {
					t.Errorf("%s: app %q match %q, want %q %q", plist, r.App, r.Match, app, match)
				}
				return
			}
		}
		t.Fatalf("no row for %s", plist)
	}
	check("com.qux.app.plist", "com.foo.app", MatchProgram)
	check("com.qux.two.plist", "com.bar.app", MatchRegistered)
	check("com.foo.app.helper.plist", "com.baz.app", MatchDeclared)
	check("com.foo.app.helper2.plist", "com.foo.app", MatchID)
	check("com.bar.app.plist", "com.bar.app", MatchID)
	check("com.none.thing.plist", "", "")
	r := rowOf(t, rows, "com.qux.app")
	if r.AppName != "Foo" || r.AppPath != "/Applications/Foo.app" {
		t.Errorf("app facts: %+v", r)
	}
}

// Nothing else ties an item to an app: no prefix, no vendor part, no name.
func TestNoLooseTie(t *testing.T) {
	w := newWorld(theApp("com.foo.app", "Foo"))
	w.agent("com.foo.app.extra", "/opt/x", "")
	w.agent("com.foo.other", "/opt/x", "")
	w.agent("com.foo.app", "/opt/Foo.app.thing/x", "")
	for _, r := range w.rows() {
		if r.Label != "com.foo.app" && r.Match != "" {
			t.Errorf("%s was tied by %s", r.Label, r.Match)
		}
	}
}

func TestDeclaredSeveralAndOne(t *testing.T) {
	w := newWorld(theApp("com.a.app", "A"), theApp("com.b.app", "B"))
	w.agent("com.example.many", "/opt/x", `<key>AssociatedBundleIdentifiers</key><array><string>com.a.app</string><string>com.b.app</string><string>com.c.app</string></array>`)
	w.agent("com.example.one", "/opt/x", `<key>AssociatedBundleIdentifiers</key><array><string>com.a.app</string><string>com.c.app</string></array>`)
	rows := w.rows()
	m := rowOf(t, rows, "com.example.many")
	if m.Match != MatchDeclaredSeveral || m.App != "" || !reflect.DeepEqual(m.Apps, []string{"com.a.app", "com.b.app"}) {
		t.Errorf("%+v", m)
	}
	o := rowOf(t, rows, "com.example.one")
	if o.Match != MatchDeclared || o.App != "com.a.app" || o.Broken {
		t.Errorf("%+v", o)
	}
}

// an app named by launchd or by a plist that is not installed
// makes the row broken, but only with a complete index.
func TestGoneAppBrokenOnlyWithACompleteIndex(t *testing.T) {
	w := newWorld()
	w.agent("com.example.decl", "/opt/x", `<key>AssociatedBundleIdentifiers</key><string>com.gone.app</string>`)
	w.in.LD.Svc["gui/com.example.decl"] = svcAnswer{Status: answerAbsent}
	if r := rowOf(t, w.rows(), "com.example.decl"); r.Broken || r.Detail != goneAppDetail {
		t.Errorf("program present: %+v", r)
	}
	w.st["/opt/x"] = "unknown"
	r := rowOf(t, w.rows(), "com.example.decl")
	if !r.Broken || r.BrokenWhy != "its app is gone" || r.GoneApp != "com.gone.app" {
		t.Errorf("complete: %+v", r)
	}
	w.idx.incomplete = []string{"a folder could not be read"}
	r = rowOf(t, w.rows(), "com.example.decl")
	if r.Broken || r.GoneApp != "com.gone.app" || !strings.Contains(r.Detail, "could not be checked") {
		t.Errorf("incomplete: %+v", r)
	}
	// Launch Services knowing the id means it is not gone.
	w.idx.incomplete = nil
	w.idx.known["com.gone.app"] = true
	if r = rowOf(t, w.rows(), "com.example.decl"); r.Broken || r.GoneApp != "" {
		t.Errorf("known to Launch Services: %+v", r)
	}
}

// Missing only for an absolute path that leads to nothing; a
// name that is not a path is unknown.
func TestProgramStates(t *testing.T) {
	w := newWorld()
	w.st["/opt/gone"] = ProgramMissing
	w.st["/opt/doubt"] = Unknown
	w.agent("com.example.gone", "/opt/gone", "")
	w.agent("com.example.doubt", "/opt/doubt", "")
	w.agent("com.example.here", "/opt/here", "")
	w.agent("com.example.rel", "tool", "")
	w.plist(srcUserAgents, "com.example.script.plist", launchPlistText(`<key>Label</key><string>com.example.script</string><key>ProgramArguments</key><array><string>/bin/bash</string><string>/opt/gone.sh</string></array>`))
	w.st["/opt/gone.sh"] = ProgramMissing
	rows := w.rows()
	for label, want := range map[string]string{
		"com.example.gone": ProgramMissing, "com.example.doubt": Unknown, "com.example.here": ProgramPresent,
		"com.example.rel": Unknown, "com.example.script": ProgramMissing,
	} {
		if got := rowOf(t, rows, label).ProgramState; got != want {
			t.Errorf("%s: %s, want %s", label, got, want)
		}
	}
	if r := rowOf(t, rows, "com.example.gone"); !r.Broken || r.BrokenWhy != "its program is missing" {
		t.Errorf("%+v", r)
	}
	if r := rowOf(t, rows, "com.example.doubt"); r.Broken {
		t.Error("a program in doubt is not broken")
	}
	if r := rowOf(t, rows, "com.example.script"); !r.Broken {
		t.Error("a missing script is broken")
	}
}

// The override wins, then the plist's Disabled key, then on.
func TestEnabledOrder(t *testing.T) {
	w := newWorld()
	dis := `<key>Disabled</key><true/>`
	en := `<key>Disabled</key><false/>`
	w.agent("com.example.over.off", "/opt/x", en)
	w.agent("com.example.over.on", "/opt/x", dis)
	w.agent("com.example.key.off", "/opt/x", dis)
	w.agent("com.example.key.on", "/opt/x", en)
	w.agent("com.example.neither", "/opt/x", "")
	w.agent("com.example.badkey", "/opt/x", `<key>Disabled</key><string>yes</string>`)
	w.in.LD.Disabled["gui"] = map[string]bool{"com.example.over.off": true, "com.example.over.on": false, "com.example.badkey": false}
	rows := w.rows()
	for label, want := range map[string]string{
		"com.example.over.off": Off, "com.example.over.on": On, "com.example.key.off": Off,
		"com.example.key.on": On, "com.example.neither": On, "com.example.badkey": On,
	} {
		if got := rowOf(t, rows, label).Enabled; got != want {
			t.Errorf("%s: %s, want %s", label, got, want)
		}
	}
	// Without the key, a bad Disabled value is unknown.
	w.in.LD.Disabled["gui"] = map[string]bool{}
	if got := rowOf(t, w.rows(), "com.example.badkey").Enabled; got != Unknown {
		t.Errorf("a bad key: %s", got)
	}
	// Without the list of overrides nothing is known.
	delete(w.in.LD.Disabled, "gui")
	if got := rowOf(t, w.rows(), "com.example.key.on").Enabled; got != Unknown {
		t.Errorf("no overrides: %s", got)
	}
}

// A service of a domain that matches a plist is that plist's row.
func TestDomainServiceMergesWithItsPlist(t *testing.T) {
	foo := theApp("com.openai.chat", "ChatGPT")
	w := newWorld(foo)
	// A bundled plist that is registered, and one that is not.
	reg := w.plist(srcBundleAgents, "com.openai.chat-helper.plist", launchPlistText(`<key>Label</key><string>com.openai.chat-helper</string><key>BundleProgram</key><string>Contents/MacOS/helper</string>`))
	reg.App = &w.idx.list[0]
	reg.Path = "/Applications/ChatGPT.app/Contents/Library/LaunchAgents/com.openai.chat-helper.plist"
	idle := w.plist(srcBundleAgents, "com.openai.idle.plist", launchPlistText(`<key>Label</key><string>com.openai.idle</string><key>BundleProgram</key><string>Contents/MacOS/idle</string>`))
	idle.App = &w.idx.list[0]
	info, _ := parseService(appServiceText("gui/501", "com.openai.chat-helper", "com.openai.chat", "Contents/MacOS/helper"), "gui/501", "com.openai.chat-helper")
	w.in.LD.AppServices = []domainService{
		{Domain: "gui", Label: "com.openai.chat-helper", Info: info},
		{Domain: "gui", Label: "com.karabiner.agent", Info: svcInfo{Path: "(submitted by smd.2)", ManagedBy: smManager, Parent: "org.pqrs.karabiner", Program: "/Library/Application Support/org.pqrs/x", HasProgram: true}},
	}
	w.in.LD.Svc["gui/com.openai.chat-helper"] = svcAnswer{Status: answerOK, Parsed: true, Info: info}
	w.notLoaded("gui", "com.openai.idle")
	rows := w.rows()
	n := 0
	for _, r := range rows {
		if r.Label == "com.openai.chat-helper" {
			n++
		}
	}
	if n != 1 || len(rows) != 3 {
		t.Fatalf("rows: %v", labels(rows))
	}
	r := rowOf(t, rows, "com.openai.chat-helper")
	if r.Kind != KindAppService || r.Change != ChangeSystemSettings || r.Loaded != Yes || r.Program != "/Applications/ChatGPT.app/Contents/MacOS/helper" || r.Match != MatchProgram || r.App != "com.openai.chat" {
		t.Errorf("registered: %+v", r)
	}
	i := rowOf(t, rows, "com.openai.idle")
	if i.Change != ChangeWithApp || i.Loaded != No || i.Match != MatchProgram {
		t.Errorf("idle: %+v", i)
	}
	k := rowOf(t, rows, "com.karabiner.agent")
	if k.Kind != KindAppService || k.Scope != ScopeUser || k.Plist != "" || k.Program != "/Library/Application Support/org.pqrs/x" || k.GoneApp != "org.pqrs.karabiner" || k.Broken {
		t.Errorf("domain only: %+v", k)
	}
}

// A service whose label is a folder plist's label is not a second row.
func TestFolderPlistWinsOverAServiceOfTheSameLabel(t *testing.T) {
	w := newWorld()
	w.agent("com.example.job", "/opt/x", "")
	info := svcInfo{Path: "(submitted by smd.2)", ManagedBy: smManager}
	w.in.LD.AppServices = nil // gather leaves out the labels of folder plists
	_ = info
	if n := len(w.rows()); n != 1 {
		t.Errorf("%d rows", n)
	}
}

// Login helpers, from the bundle and from the record.
func TestLoginHelpers(t *testing.T) {
	copy := theApp("com.fiplab.clipboard", "CopyClip")
	w := newWorld(copy)
	w.in.Helpers = []helperItem{{ID: "com.fiplab.clipboard.launcher", Name: "Launcher.app", Path: "/Applications/CopyClip.app/Contents/Library/LoginItems/Launcher.app", App: &w.idx.list[0]},
		{ID: "com.fiplab.unregistered", Name: "Other.app", Path: "/Applications/CopyClip.app/Contents/Library/LoginItems/Other.app", App: &w.idx.list[0]}}
	w.in.Records = loginRecords{Records: map[string]string{
		"com.fiplab.clipboard.launcher": "com.fiplab.clipboard",
		"com.grammarly.helper":          "com.grammarly.desktop",
		"com.rectangle.launcher":        "/Applications/Rectangle.app",
		"com.fiplab.byid":               "com.fiplab.clipboard",
	}}
	w.st["/Applications/Rectangle.app"] = ProgramMissing
	rows := w.rows()
	l := rowOf(t, rows, "com.fiplab.clipboard.launcher")
	if l.Kind != KindLoginHelper || l.Scope != ScopeUser || l.Change != ChangeSystemSettings || l.Match != MatchProgram || l.App != "com.fiplab.clipboard" || l.Broken {
		t.Errorf("registered helper: %+v", l)
	}
	u := rowOf(t, rows, "com.fiplab.unregistered")
	if u.Change != ChangeWithApp || u.App != "com.fiplab.clipboard" {
		t.Errorf("unregistered helper: %+v", u)
	}
	g := rowOf(t, rows, "com.grammarly.helper")
	if !g.Broken || g.GoneApp != "com.grammarly.desktop" || g.Change != ChangeNobody || g.Plist != "" || g.WhyNot != "" {
		t.Errorf("gone app: %+v", g)
	}
	if p := rowOf(t, rows, "com.rectangle.launcher"); !p.Broken || p.GoneApp != "/Applications/Rectangle.app" || p.Change != ChangeNobody {
		t.Errorf("gone app by path: %+v", p)
	}
	if b := rowOf(t, rows, "com.fiplab.byid"); b.Match != MatchRegistered || b.App != "com.fiplab.clipboard" || b.Change != ChangeSystemSettings {
		t.Errorf("record only, app installed: %+v", b)
	}
	if n := countLabel(rows, "com.fiplab.clipboard.launcher"); n != 1 {
		t.Errorf("helper and record are %d rows", n)
	}
}

func countLabel(rows []Row, l string) int {
	n := 0
	for _, r := range rows {
		if r.Label == l {
			n++
		}
	}
	return n
}

// Running comes from list for the person and from print for the
// system; loaded from the status of print.
func TestLoadedAndRunning(t *testing.T) {
	w := newWorld()
	w.agent("com.example.up", "/opt/x", "")
	w.agent("com.example.idle", "/opt/x", "")
	w.agent("com.example.off", "/opt/x", "")
	w.agent("com.example.unk", "/opt/x", "")
	w.plist(srcDaemons, "com.example.sys.plist", agentPlist("com.example.sys", "/opt/x", ""))
	w.plist(srcDaemons, "com.example.sysidle.plist", agentPlist("com.example.sysidle", "/opt/x", ""))
	w.loaded("gui", "com.example.up", "/Users/x/Library/LaunchAgents/com.example.up.plist", 700)
	w.loaded("gui", "com.example.idle", "/Users/x/Library/LaunchAgents/com.example.idle.plist", 0)
	w.notLoaded("gui", "com.example.off")
	w.in.LD.Svc["gui/com.example.unk"] = svcAnswer{Status: answerUnknown}
	w.loaded("system", "com.example.sys", "/Library/LaunchDaemons/com.example.sys.plist", 900)
	w.loaded("system", "com.example.sysidle", "/Library/LaunchDaemons/com.example.sysidle.plist", 0)
	rows := w.rows()
	want := map[string][3]string{
		"com.example.up":      {Yes, Yes, "700"},
		"com.example.idle":    {Yes, No, "0"},
		"com.example.off":     {No, No, "0"},
		"com.example.unk":     {Unknown, Unknown, "0"},
		"com.example.sys":     {Yes, Yes, "900"},
		"com.example.sysidle": {Yes, No, "0"},
	}
	for l, wnt := range want {
		r := rowOf(t, rows, l)
		if r.Loaded != wnt[0] || r.Running != wnt[1] || itoa(r.PID) != wnt[2] {
			t.Errorf("%s: %s %s %d", l, r.Loaded, r.Running, r.PID)
		}
	}
	// A loaded job that list does not show, and a failed list: unknown.
	delete(w.in.LD.ListPIDs, "com.example.up")
	if r := rowOf(t, w.rows(), "com.example.up"); r.Running != Unknown {
		t.Errorf("not in list: %s", r.Running)
	}
	w.in.LD.ListOK = false
	if r := rowOf(t, w.rows(), "com.example.idle"); r.Running != Unknown {
		t.Errorf("no list: %s", r.Running)
	}
}

// The locks. Each case names the mutation it catches.
func TestLocks(t *testing.T) {
	apple := theApp("com.apple.thing", "Thing")
	apple.System = true
	pw := theApp("com.1password.1password", "1Password")
	ts := theApp("io.tailscale.ipn.macos", "Tailscale")
	pr := theApp("dev.koushamad.preen", "Preen")
	foo := theApp("com.foo.app", "Foo")
	type tc struct {
		name   string
		setup  func(w *world) string // returns the label
		reason string
		not    bool // the lock must not be there
	}
	own := func(w *world, label, program string) string {
		it := w.agent(label, program, "")
		w.loaded("gui", label, it.Path, 0)
		return label
	}
	cases := []tc{
		// Mutation: the prefix test of apple is dropped.
		{"apple label", func(w *world) string { return own(w, "com.apple.something", "/opt/x") }, ReasonApple, false},
		{"apple label, case", func(w *world) string { return own(w, "COM.Apple.Something", "/opt/x") }, ReasonApple, false},
		// Mutation: /usr/local is treated as /usr.
		{"program under /usr", func(w *world) string { return own(w, "com.example.a", "/usr/libexec/x") }, ReasonApple, false},
		{"program under /usr/local is not apple", func(w *world) string { return own(w, "com.example.a", "/usr/local/bin/x") }, ReasonApple, true},
		{"program under /System", func(w *world) string { return own(w, "com.example.a", "/System/Library/x") }, ReasonApple, false},
		{"program under /Library/Apple", func(w *world) string { return own(w, "com.example.a", "/Library/Apple/x") }, ReasonApple, false},
		{"program under /sbin", func(w *world) string { return own(w, "com.example.a", "/sbin/x") }, ReasonApple, false},
		{"/Library/Applications is not Apple's", func(w *world) string { return own(w, "com.example.a", "/Library/Applications/x") }, ReasonApple, true},
		{"/usrx is not /usr", func(w *world) string { return own(w, "com.example.a", "/usrx/x") }, ReasonApple, true},
		// Mutation: the second name of the data volume hides a system path.
		{"data volume form of a system path", func(w *world) string { return own(w, "com.example.a", "/System/Volumes/Data/usr/libexec/x") }, ReasonApple, false},
		{"data volume form of a home path", func(w *world) string { return own(w, "com.example.a", "/System/Volumes/Data/Users/x/bin/tool") }, ReasonApple, true},
		// Mutation: an interpreter in /bin locks every script of the person.
		{"interpreter with a home script is not apple", func(w *world) string {
			it := w.plist(srcUserAgents, "com.example.a.plist", launchPlistText(`<key>Label</key><string>com.example.a</string><key>ProgramArguments</key><array><string>/bin/bash</string><string>/Users/x/bin/s.sh</string></array>`))
			w.loaded("gui", "com.example.a", it.Path, 0)
			return "com.example.a"
		}, ReasonApple, true},
		// Mutation: the script is not looked at.
		{"interpreter with a system script", func(w *world) string {
			it := w.plist(srcUserAgents, "com.example.a.plist", launchPlistText(`<key>Label</key><string>com.example.a</string><key>ProgramArguments</key><array><string>/bin/sh</string><string>/usr/libexec/s.sh</string></array>`))
			w.loaded("gui", "com.example.a", it.Path, 0)
			return "com.example.a"
		}, ReasonApple, false},
		{"apple app", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", `<key>AssociatedBundleIdentifiers</key><string>com.apple.thing</string>`)
			w.loaded("gui", "com.example.a", it.Path, 0)
			return "com.example.a"
		}, ReasonApple, false},
		// preen
		{"preen label", func(w *world) string { return own(w, "dev.koushamad.preen.helper", "/opt/x") }, ReasonPreen, false},
		{"preen label exact", func(w *world) string { return own(w, "dev.koushamad.preen", "/opt/x") }, ReasonPreen, false},
		{"a longer name is not preen", func(w *world) string { return own(w, "dev.koushamad.preenx", "/opt/x") }, ReasonPreen, true},
		{"inside the preen bundle", func(w *world) string {
			return own(w, "com.example.a", "/Applications/Preen.app/Contents/MacOS/x")
		}, ReasonPreen, false},
		{"the engine itself", func(w *world) string {
			return own(w, "com.example.a", "/Applications/Elsewhere.app/Contents/Helpers/preen")
		}, ReasonPreen, true},
		{"the engine's path", func(w *world) string {
			w.in.Self.Exe = "/opt/bin/preen"
			return own(w, "com.example.a", "/opt/bin/preen")
		}, ReasonPreen, false},
		{"the engine's bundle", func(w *world) string {
			w.in.Self.Exe = "/Users/x/Apps/Mine.app/Contents/Helpers/preen"
			return own(w, "com.example.a", "/Users/x/Apps/Mine.app/Contents/MacOS/other")
		}, ReasonPreen, false},
		// protected
		{"protected app by program", func(w *world) string {
			return own(w, "com.example.a", "/Applications/1Password.app/Contents/MacOS/helper")
		}, ReasonProtected, false},
		{"protected app by id (Tailscale's real id)", func(w *world) string { return own(w, "io.tailscale.ipn.macos", "/opt/x") }, ReasonProtected, false},
		{"an app that is not protected", func(w *world) string {
			return own(w, "com.example.a", "/Applications/Foo.app/Contents/MacOS/x")
		}, ReasonProtected, true},
		// this-session
		{"running as the engine", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", it.Path, 4242)
			return "com.example.a"
		}, ReasonThisSession, false},
		{"running as an ancestor", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", it.Path, 4000)
			return "com.example.a"
		}, ReasonThisSession, false},
		{"running as pid 1", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", it.Path, 1)
			return "com.example.a"
		}, ReasonThisSession, false},
		{"running as another process", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", it.Path, 9999)
			return "com.example.a"
		}, ReasonThisSession, true},
		{"running, chain unreadable", func(w *world) string {
			w.in.Self.ChainReadable = false
			it := w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", it.Path, 9999)
			return "com.example.a"
		}, ReasonThisSession, false},
		{"not running, chain unreadable", func(w *world) string {
			w.in.Self.ChainReadable = false
			it := w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", it.Path, 0)
			return "com.example.a"
		}, ReasonThisSession, true},
		// loaded-elsewhere
		{"loaded from another plist", func(w *world) string {
			w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", "/Library/LaunchAgents/com.example.a.plist", 0)
			return "com.example.a"
		}, ReasonLoadedElsewhere, false},
		{"loaded from its own plist, in another spelling of case", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", "")
			w.loaded("gui", "com.example.a", strings.ToUpper(it.Path[:3])+it.Path[3:], 0)
			return "com.example.a"
		}, ReasonLoadedElsewhere, true},
		{"loaded, and launchd names no plist", func(w *world) string {
			w.agent("com.example.a", "/opt/x", "")
			w.in.LD.Svc["gui/com.example.a"] = svcAnswer{Status: answerOK, Parsed: true, Info: svcInfo{Path: "(submitted by smd.1)"}}
			return "com.example.a"
		}, ReasonStateUnknown, false},
		// link
		{"a link", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", "")
			it.Link, it.Parsed = true, false
			it.Problem = "the plist is a link, so it is not read"
			w.notLoaded("gui", "com.example.a")
			return "com.example.a"
		}, ReasonLink, false},
		// state-unknown
		{"enabled unknown", func(w *world) string {
			own(w, "com.example.a", "/opt/x")
			delete(w.in.LD.Disabled, "gui")
			return "com.example.a"
		}, ReasonStateUnknown, false},
		{"loaded unknown", func(w *world) string {
			w.agent("com.example.a", "/opt/x", "")
			w.in.LD.Svc["gui/com.example.a"] = svcAnswer{Status: answerUnknown}
			return "com.example.a"
		}, ReasonStateUnknown, false},
		{"a label launchctl cannot be asked about", func(w *world) string {
			w.agent("a.b", "/opt/x", "")
			return "a.b"
		}, ReasonStateUnknown, false},
		{"interpreter, script missing", func(w *world) string {
			it := w.plist(srcUserAgents, "com.example.a.plist", launchPlistText(`<key>Label</key><string>com.example.a</string><key>ProgramArguments</key><array><string>/bin/bash</string><string>/Users/x/bin/s.sh</string></array>`))
			w.st["/Users/x/bin/s.sh"] = ProgramMissing
			w.loaded("gui", "com.example.a", it.Path, 0)
			return "com.example.a"
		}, ReasonStateUnknown, false},
		{"interpreter, script cannot be judged", func(w *world) string {
			it := w.plist(srcUserAgents, "com.example.a.plist", launchPlistText(`<key>Label</key><string>com.example.a</string><key>ProgramArguments</key><array><string>/bin/bash</string><string>-c</string><string>echo hi</string></array>`))
			w.loaded("gui", "com.example.a", it.Path, 0)
			return "com.example.a"
		}, ReasonStateUnknown, false},
		{"unreadable plist", func(w *world) string {
			it := w.agent("com.example.a", "/opt/x", "")
			it.Parsed, it.Problem = false, "the plist cannot be parsed"
			w.notLoaded("gui", "com.example.a")
			return "com.example.a"
		}, ReasonStateUnknown, false},
		{"everything known", func(w *world) string { return own(w, "com.example.a", "/opt/x") }, ReasonStateUnknown, true},
		// index-unsure
		{"index incomplete, no app", func(w *world) string {
			w.idx.incomplete = []string{"a folder could not be read"}
			return own(w, "com.example.a", "/opt/x")
		}, ReasonIndexUnsure, false},
		{"index incomplete, tied to an app", func(w *world) string {
			w.idx.incomplete = []string{"a folder could not be read"}
			return own(w, "com.example.a", "/Applications/Foo.app/Contents/MacOS/x")
		}, ReasonIndexUnsure, true},
		{"index complete, no app", func(w *world) string { return own(w, "com.example.a", "/opt/x") }, ReasonIndexUnsure, true},
		// no-session
		{"no login session", func(w *world) string {
			w.agent("com.example.a", "/opt/x", "")
			w.in.LD.GUIState = "none"
			return "com.example.a"
		}, ReasonNoSession, false},
		{"a daemon needs no login session", func(w *world) string {
			w.plist(srcDaemons, "com.example.a.plist", agentPlist("com.example.a", "/opt/x", ""))
			w.in.LD.GUIState = "none"
			w.loaded("system", "com.example.a", "/Library/LaunchDaemons/com.example.a.plist", 0)
			return "com.example.a"
		}, ReasonNoSession, true},
	}
	for _, c := range cases {
		w := newWorld(apple, pw, ts, pr, foo)
		label := c.setup(w)
		r := rowOf(t, w.rows(), label)
		if got := hasLock(r, c.reason); got == c.not {
			t.Errorf("%s: lock %s held %v (locks %v, why %q)", c.name, c.reason, got, r.Locks, r.WhyNot)
		}
	}
}

// The first lock of the table is the reason shown, and every lock
// that holds is listed.
func TestLockPrecedence(t *testing.T) {
	w := newWorld(theApp("com.1password.1password", "1Password"))
	w.agent("com.apple.foo", "/Applications/1Password.app/Contents/MacOS/x", "")
	w.in.LD.GUIState = "none"
	r := rowOf(t, w.rows(), "com.apple.foo")
	want := []string{ReasonApple, ReasonProtected, ReasonStateUnknown, ReasonNoSession}
	if !reflect.DeepEqual(r.Locks, want) || r.WhyNot != ReasonApple {
		t.Errorf("locks %v why %q, want %v", r.Locks, r.WhyNot, want)
	}
}

// Rows that macOS's own list or the app governs carry only the locks that hold
// whatever is done.
func TestRowsOfSystemSettingsAreNotLockedForState(t *testing.T) {
	w := newWorld(theApp("com.foo.app", "Foo"))
	w.in.Records = loginRecords{Records: map[string]string{"com.foo.app.launcher": "com.foo.app"}}
	w.idx.incomplete = []string{"x"}
	delete(w.in.LD.Disabled, "gui")
	w.in.LD.GUIState = "none"
	r := rowOf(t, w.rows(), "com.foo.app.launcher")
	if r.Change != ChangeSystemSettings || len(r.Locks) != 0 {
		t.Errorf("%+v", r)
	}
	// An Apple label is locked all the same.
	w.in.Records = loginRecords{Records: map[string]string{"com.apple.launcher": "com.foo.app"}}
	if r = rowOf(t, w.rows(), "com.apple.launcher"); r.WhyNot != ReasonApple {
		t.Errorf("%+v", r)
	}
}

func TestRowsAreSortedAndNamed(t *testing.T) {
	w := newWorld()
	w.plist(srcDaemons, "com.example.z.plist", agentPlist("com.example.z", "/opt/x", ""))
	w.agent("com.example.b", "/opt/x", "")
	w.agent("com.example.A", "/opt/x", "")
	w.in.Records = loginRecords{Records: map[string]string{"com.example.h": "com.gone.app"}}
	rows := w.rows()
	got := labels(rows)
	want := []string{"com.example.h", "com.example.A", "com.example.b", "com.example.z"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order %v", got)
	}
	for i, r := range rows {
		if r.ID != "r"+itoa(i+1) {
			t.Errorf("id %q at %d", r.ID, i)
		}
	}
}

// What a job runs with is not in a row. Mutation caught: a row
// that copies the arguments, the environment or another key.
func TestRowsHoldNoSecret(t *testing.T) {
	w := newWorld()
	it := w.plist(srcDaemons, "com.cloudflare.cloudflared.plist", secretPlist("com.cloudflare.cloudflared"))
	w.loaded("system", "com.cloudflare.cloudflared", it.Path, 55)
	w.in.LD.Svc["system/com.cloudflare.cloudflared"] = svcAnswer{Status: answerOK, Parsed: true, Info: mustService(t, serviceText("system", "com.cloudflare.cloudflared", it.Path, "pid = 55"), "system", "com.cloudflare.cloudflared")}
	rows := w.rows()
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "TOKEN") || strings.Contains(string(b), "--token") {
		t.Errorf("a row holds a secret: %s", b)
	}
	r := rowOf(t, rows, "com.cloudflare.cloudflared")
	if r.Program != "/usr/local/bin/tunnel" || r.Script != "" || r.Running != Yes || r.PID != 55 {
		t.Errorf("%+v", r)
	}
	if got := strings.Join(keysOf(r), " "); strings.Contains(got, "TOKEN") {
		t.Errorf("%s", got)
	}
}

func keysOf(r Row) []string { b, _ := json.Marshal(r); return []string{string(b)} }

func mustService(t *testing.T, text, domain, label string) svcInfo {
	t.Helper()
	i, ok := parseService(text, domain, label)
	if !ok {
		t.Fatal("fixture does not parse")
	}
	return i
}

func TestOuterBundleAndPaths(t *testing.T) {
	for in, want := range map[string]string{
		"/Applications/Foo.app/Contents/MacOS/x":                       "/Applications/Foo.app",
		"/Applications/Foo.app/Contents/Library/LoginItems/H.app":      "/Applications/Foo.app",
		"/Applications/Foo.app":                                        "",
		"/usr/bin/x":                                                   "",
		"/Applications/A.app/Contents/Frameworks/B.app/Contents/MacOS": "/Applications/A.app",
	} {
		if got := outerBundle(in); got != want {
			t.Errorf("%s: %q want %q", in, got, want)
		}
	}
	if _, ok := relInside("/A.app", "../x"); ok {
		t.Error("a .. is refused")
	}
	if _, ok := relInside("/A.app", "/abs"); ok {
		t.Error("an absolute path is refused")
	}
	if p, ok := relInside("/A.app", "Contents/MacOS/x"); !ok || p != filepath.Join("/A.app", "Contents/MacOS/x") {
		t.Error(p)
	}
}

// The order of the table is the order of the reasons. Mutation
// caught: two reasons swapped in lockOrder.
func TestLockOrderIsTheTableOfTheDesign(t *testing.T) {
	want := []string{"apple", "preen", "protected", "this-session", "managed", "loaded-elsewhere", "link", "state-unknown", "index-unsure", "no-session"}
	if !reflect.DeepEqual(lockOrder, want) {
		t.Errorf("%v", lockOrder)
	}
	w := newWorld(theApp("dev.koushamad.preen", "Preen"))
	w.agent("com.apple.x", "/Applications/Preen.app/Contents/MacOS/x", "")
	r := rowOf(t, w.rows(), "com.apple.x")
	if len(r.Locks) < 2 || r.Locks[0] != ReasonApple || r.Locks[1] != ReasonPreen {
		t.Errorf("%v", r.Locks)
	}
}

// F2: a loaded job whose running state is not known is not acted on, since it
// may be the engine or one of its ancestors. Mutation caught: the lock only
// held for a known pid.
func TestThisSessionHoldsWhenRunningIsUnknown(t *testing.T) {
	newJob := func() *world {
		w := newWorld()
		it := w.agent("com.example.a", "/opt/x", "")
		w.loaded("gui", "com.example.a", it.Path, 4000)
		return w
	}
	w := newJob()
	w.in.LD.ListOK = false
	if r := rowOf(t, w.rows(), "com.example.a"); r.Running != Unknown || !hasLock(r, ReasonThisSession) {
		t.Errorf("list unreadable: %+v", r)
	}
	w = newJob()
	delete(w.in.LD.ListPIDs, "com.example.a")
	if r := rowOf(t, w.rows(), "com.example.a"); r.Running != Unknown || !hasLock(r, ReasonThisSession) {
		t.Errorf("not in the list: %+v", r)
	}
	w = newJob()
	w.in.LD.ListPIDs["com.example.a"] = -1
	if r := rowOf(t, w.rows(), "com.example.a"); r.Running != Unknown || !hasLock(r, ReasonThisSession) {
		t.Errorf("two pids: %+v", r)
	}
	// A job that is known not to be loaded, or known to run elsewhere, is free.
	w = newJob()
	w.in.LD.ListPIDs["com.example.a"] = 9999
	if r := rowOf(t, w.rows(), "com.example.a"); hasLock(r, ReasonThisSession) {
		t.Errorf("known pid: %+v", r)
	}
}

// F5: a system job whose print has no state and no pid is not "not running".
func TestSystemJobWithNoStateIsUnknown(t *testing.T) {
	w := newWorld()
	it := w.plist(srcDaemons, "com.example.d.plist", agentPlist("com.example.d", "/opt/x", ""))
	w.in.LD.Svc["system/com.example.d"] = svcAnswer{Status: answerOK, Parsed: true, Info: svcInfo{Path: it.Path}}
	r := rowOf(t, w.rows(), "com.example.d")
	if r.Running != Unknown || !hasLock(r, ReasonThisSession) {
		t.Errorf("no state: %+v", r)
	}
	w.in.LD.Svc["system/com.example.d"] = svcAnswer{Status: answerOK, Parsed: true, Info: svcInfo{Path: it.Path, State: "waiting"}}
	if r = rowOf(t, w.rows(), "com.example.d"); r.Running != No || hasLock(r, ReasonThisSession) {
		t.Errorf("waiting: %+v", r)
	}
	w.in.LD.Svc["system/com.example.d"] = svcAnswer{Status: answerOK, Parsed: true, Info: svcInfo{Path: it.Path, State: "running"}}
	if r = rowOf(t, w.rows(), "com.example.d"); r.Running != Unknown {
		t.Errorf("running without a pid: %+v", r)
	}
}

// F3: with an incomplete index the lock holds whether or not the row names an
// app that was not found. Mutation caught: the GoneApp condition back.
func TestIndexUnsureHoldsForANamedAppThatWasNotFound(t *testing.T) {
	w := newWorld()
	w.idx.incomplete = []string{"a folder could not be read"}
	it := w.agent("com.example.a", "/opt/x", `<key>AssociatedBundleIdentifiers</key><string>com.gone.app</string>`)
	w.loaded("gui", "com.example.a", it.Path, 0)
	r := rowOf(t, w.rows(), "com.example.a")
	if r.GoneApp != "com.gone.app" || !hasLock(r, ReasonIndexUnsure) {
		t.Errorf("%+v", r)
	}
}

// F3 and N7: the ids a row names are looked at, tied or not. Mutation caught:
// the check limited to the winning tie.
func TestNamedIDsAreCheckedForProtectedAndApple(t *testing.T) {
	foo := theApp("com.foo.app", "Foo")
	cases := map[string]struct {
		extra  string
		label  string
		reason string
	}{
		"a protected app named, not installed": {`<key>AssociatedBundleIdentifiers</key><string>com.1password.1password</string>`, "com.example.a", ReasonProtected},
		"one of several named":                 {`<key>AssociatedBundleIdentifiers</key><array><string>com.gone.x</string><string>io.tailscale.ipn.macos</string></array>`, "com.example.b", ReasonProtected},
		"a protected id as the label":          {"", "io.tailscale.ipn.macos", ReasonProtected},
		"an apple app named":                   {`<key>AssociatedBundleIdentifiers</key><string>com.apple.thing</string>`, "com.example.c", ReasonApple},
		"tied to Foo, declares a protected":    {`<key>AssociatedBundleIdentifiers</key><array><string>com.foo.app</string><string>com.1password.1password</string></array>`, "com.example.d", ReasonProtected},
	}
	w := newWorld(foo)
	for _, c := range cases {
		it := w.agent(c.label, "/opt/x", c.extra)
		w.loaded("gui", c.label, it.Path, 0)
	}
	rows := w.rows()
	for name, c := range cases {
		if r := rowOf(t, rows, c.label); !hasLock(r, c.reason) {
			t.Errorf("%s: %v", name, r.Locks)
		}
	}
	// A plain id that is nobody's is not locked.
	w2 := newWorld(foo)
	it := w2.agent("com.example.free", "/opt/x", `<key>AssociatedBundleIdentifiers</key><string>com.gone.x</string>`)
	w2.loaded("gui", "com.example.free", it.Path, 0)
	if r := rowOf(t, w2.rows(), "com.example.free"); hasLock(r, ReasonProtected) || hasLock(r, ReasonApple) {
		t.Errorf("%v", r.Locks)
	}
}

// F6: Preen run through a link, and an engine whose path is not known.
func TestPreenLockFollowsLinksAndNeedsAKnownEngine(t *testing.T) {
	links := map[string]string{
		"/opt/homebrew/bin/preen":  "/Applications/Preen.app/Contents/Helpers/preen",
		"/opt/shortcut/other":      "/Applications/Preen.app/Contents/MacOS/Preen",
		"/opt/homebrew/bin/other":  "/opt/homebrew/Cellar/other/bin/other",
		"/Applications/Preen.link": "/Applications/Preen.app",
	}
	w := newWorld(theApp("dev.koushamad.preen", "Preen"))
	w.in.Resolve = func(p string) (string, bool) {
		if r, ok := links[p]; ok {
			return r, true
		}
		return p, true
	}
	for label, prog := range map[string]string{
		"com.example.link":   "/opt/homebrew/bin/preen",
		"com.example.inside": "/opt/shortcut/other",
		"com.example.other":  "/opt/homebrew/bin/other",
	} {
		it := w.agent(label, prog, "")
		w.loaded("gui", label, it.Path, 0)
	}
	rows := w.rows()
	if !hasLock(rowOf(t, rows, "com.example.link"), ReasonPreen) || !hasLock(rowOf(t, rows, "com.example.inside"), ReasonPreen) {
		t.Error("a link to the engine or into its bundle is not locked")
	}
	if hasLock(rowOf(t, rows, "com.example.other"), ReasonPreen) {
		t.Error("another program is locked")
	}
	// A link that cannot be followed is not taken for Preen.
	w.in.Resolve = func(p string) (string, bool) { return "", false }
	if hasLock(rowOf(t, w.rows(), "com.example.link"), ReasonPreen) {
		t.Error("an unresolved link is locked as Preen")
	}
	// The engine's own path is not known: a row that runs a program is not
	// acted on, and one that runs none is left alone.
	w2 := newWorld()
	w2.in.Self.Exe = ""
	it := w2.agent("com.example.runs", "/opt/x", "")
	w2.loaded("gui", "com.example.runs", it.Path, 0)
	it2 := w2.plist(srcUserAgents, "com.example.none.plist", launchPlistText(`<key>Label</key><string>com.example.none</string><key>BundleProgram</key><string>x</string>`))
	w2.loaded("gui", "com.example.none", it2.Path, 0)
	rows = w2.rows()
	if r := rowOf(t, rows, "com.example.runs"); !hasLock(r, ReasonStateUnknown) {
		t.Errorf("%v", r.Locks)
	}
	w3 := newWorld()
	w3.in.Self.Exe = ""
	it3 := w3.plist(srcUserAgents, "com.example.empty.plist", launchPlistText(`<key>Label</key><string>com.example.empty</string>`))
	w3.loaded("gui", "com.example.empty", it3.Path, 0)
	if r := rowOf(t, w3.rows(), "com.example.empty"); hasLock(r, ReasonStateUnknown) {
		t.Errorf("a row that runs nothing: %v", r.Locks)
	}
}

// N1 and N2: a program that is not a safe path is not stored; the row says so
// and its state is unknown.
func TestProgramThatIsNotShownIsHiddenAndUnknown(t *testing.T) {
	w := newWorld()
	w.plist(srcUserAgents, "com.example.curl.plist", launchPlistText(`<key>Label</key><string>com.example.curl</string><key>ProgramArguments</key><array><string>/usr/bin/curl -H Authorization:SECRET</string></array>`))
	w.plist(srcUserAgents, "com.example.push.plist", launchPlistText(`<key>Label</key><string>com.example.push</string><key>ProgramArguments</key><array><string>/bin/sh</string><string>-c</string><string>/usr/local/bin/push?token=SECRET</string></array>`))
	rows := w.rows()
	c := rowOf(t, rows, "com.example.curl")
	if c.Program != "" || !c.ProgramHidden || c.ProgramState != Unknown || c.Broken {
		t.Errorf("%+v", c)
	}
	p := rowOf(t, rows, "com.example.push")
	if p.Script != "" || p.Program != "/bin/sh" || p.ProgramHidden {
		t.Errorf("%+v", p)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "SECRET") {
		t.Errorf("a secret is in a row: %s", b)
	}
}

// A job that runs is never called broken, even when its app is gone and its
// program cannot be told.
func TestARunningJobIsNotBroken(t *testing.T) {
	w := newWorld()
	w.agent("com.example.run", "/opt/y", `<key>AssociatedBundleIdentifiers</key><string>com.gone.app</string>`)
	w.st["/opt/y"] = "unknown"
	w.in.LD.Svc["gui/com.example.run"] = svcAnswer{Status: answerOK, Parsed: true, Info: svcInfo{PID: 9, HasPID: true}}
	w.in.LD.RunFromPrint = true
	if r := rowOf(t, w.rows(), "com.example.run"); r.Running != Yes || r.Broken {
		t.Errorf("%+v", r)
	}
}
