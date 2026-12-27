//go:build preentest

package startup

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/apps"
)

func protectedIs(ids ...string) func(string) bool {
	return func(id string) bool {
		for _, p := range ids {
			if strings.EqualFold(p, id) {
				return true
			}
		}
		return false
	}
}

// Mutation caught: JudgeDaemon ties by another rule than the tie rules, or leaves
// out a lock, or lets a lock that depends on launchd's state through.
func TestJudgeDaemonTiesAndLocks(t *testing.T) {
	vpn := theApp("com.example.vpn", "Vpn")
	cases := map[string]struct {
		keys  apps.LaunchKeys
		idx   *fakeIndex
		self  string
		match string
		app   string
		locks []string
	}{
		"program inside an app": {
			apps.LaunchKeys{Label: "com.example.vpn.helper", Program: "/Applications/Vpn.app/Contents/MacOS/helper"},
			&fakeIndex{list: []apps.App{vpn}}, "/opt/preen", MatchProgram, "com.example.vpn", []string{ReasonProtected}},
		"declared app": {
			apps.LaunchKeys{Label: "com.example.x.helper", Associated: []string{"com.example.vpn"}},
			&fakeIndex{list: []apps.App{vpn}}, "/opt/preen", MatchDeclared, "com.example.vpn", []string{ReasonProtected}},
		"label is an app id": {
			apps.LaunchKeys{Label: "com.example.vpn"},
			&fakeIndex{list: []apps.App{vpn}}, "/opt/preen", MatchID, "com.example.vpn", []string{ReasonProtected}},
		"no app, nothing locked": {
			apps.LaunchKeys{Label: "com.example.free.daemon", Program: "/usr/local/bin/x"},
			&fakeIndex{}, "/opt/preen", "", "", nil},
		"apple id named": {
			apps.LaunchKeys{Label: "com.example.free.daemon", Associated: []string{"com.apple.Safari"}},
			&fakeIndex{}, "/opt/preen", "", "", []string{ReasonApple}},
		"program in a system folder": {
			apps.LaunchKeys{Label: "com.example.free.daemon", Program: "/usr/libexec/x"},
			&fakeIndex{}, "/opt/preen", "", "", []string{ReasonApple}},
		"program is the engine": {
			apps.LaunchKeys{Label: "com.example.free.daemon", Program: "/opt/preen"},
			&fakeIndex{}, "/opt/preen", "", "", []string{ReasonPreen}},
		"index incomplete, no app": {
			apps.LaunchKeys{Label: "com.example.free.daemon"},
			&fakeIndex{incomplete: []string{"a folder"}}, "/opt/preen", "", "", []string{ReasonIndexUnsure}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			j := JudgeDaemon(DaemonFacts{Label: c.keys.Label, Keys: c.keys, Index: c.idx, Protected: protectedIs("com.example.vpn"), SelfExe: c.self})
			if j.Match != c.match || j.App != c.app || !reflect.DeepEqual(j.Locks, c.locks) {
				t.Errorf("match %q app %q locks %v, want %q %q %v", j.Match, j.App, j.Locks, c.match, c.app, c.locks)
			}
			if j.Complete != c.idx.Complete() {
				t.Errorf("complete %v", j.Complete)
			}
		})
	}
}

// Mutation caught: the parser or the system-folder rule is not the one the list
// uses.
func TestDaemonExportsAreTheListsRules(t *testing.T) {
	k, err := ParseDaemonKeys([]byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>com.x.y.z</string><key>ProgramArguments</key><array><string>/bin/sh</string><string>/opt/s.sh</string><string>--secret</string></array></dict></plist>`), "x.plist")
	if err != nil || k.Label != "com.x.y.z" || k.Program != "/bin/sh" || k.Script != "/opt/s.sh" {
		t.Errorf("%+v %v", k, err)
	}
	for p, want := range map[string]bool{"/usr/bin/x": true, "/usr/local/bin/x": false, "/System/x": true, "/bin/x": true, "/sbin/x": true, "/Library/Apple/x": true, "/opt/x": false, "x": false} {
		if SystemProgram(p) != want {
			t.Errorf("SystemProgram(%q) = %v", p, !want)
		}
	}
	m, ok := ParseDisabledOverrides(disabledText(map[string]bool{"a.b.c": true}, "a.b.c", "d.e.f"))
	if !ok || !m["a.b.c"] || m["d.e.f"] {
		t.Errorf("%v %v", m, ok)
	}
	if _, ok := ParseDisabledOverrides("nonsense"); ok {
		t.Error("nonsense was read")
	}
}

// Mutation caught: a judgement made from no row, or from several, is believed
// (no locks and a complete list), so every daemon would be switched.
func TestJudgementFromOtherThanOneRowFailsClosed(t *testing.T) {
	one := Row{Label: "com.x.y.z", Program: "/usr/local/bin/x"}
	for name, rows := range map[string][]Row{"none": nil, "two": {one, one}} {
		if j := judgementOf(rows, true); j.Complete {
			t.Errorf("%s: %+v", name, j)
		}
	}
	if j := judgementOf([]Row{one}, true); !j.Complete {
		t.Errorf("one row: %+v", j)
	}
	if j := judgementOf([]Row{one}, false); j.Complete {
		t.Errorf("an incomplete list was made complete: %+v", j)
	}
}

// Mutation caught: a daemon whose program cannot be judged is passed: an
// interpreter with no script, a script that is not there, a hidden program, no
// program, a program that is not an absolute path.
func TestWhatCannotBeJudgedIsSaid(t *testing.T) {
	cases := map[string]struct {
		row   Row
		judge string
		bad   bool
	}{
		"no program":               {Row{}, "", true},
		"hidden program":           {Row{ProgramHidden: true}, "", true},
		"relative program":         {Row{Program: "x"}, "", true},
		"interpreter, no script":   {Row{Program: "/bin/sh"}, "", true},
		"interpreter, lost script": {Row{Program: "/usr/bin/python3", Script: "/nonexistent/dir/x.py"}, "/nonexistent/dir/x.py", true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			judged, why := judgedProgram(c.row)
			if judged != c.judge || (why != "") != c.bad {
				t.Errorf("judged %q why %q", judged, why)
			}
		})
	}
}

// Mutation caught: the chain walk or the reading of a service's run state is
// not the list's.
func TestSessionExports(t *testing.T) {
	parents := map[int]int{10: 5, 5: 1}
	chain, ok := WalkAncestors(10, func(p int) (int, error) { return parents[p], nil })
	if !ok || !reflect.DeepEqual(chain, []int{10, 5, 1}) {
		t.Errorf("%v %v", chain, ok)
	}
	if _, ok := WalkAncestors(10, func(p int) (int, error) { return 0, os.ErrNotExist }); ok {
		t.Error("a chain that cannot be read was believed")
	}
	for text, want := range map[string]struct {
		pid     int
		running string
	}{
		"system/com.x.y.z = {\n\tpath = /a.plist\n\tstate = running\n\tpid = 77\n}\n": {77, Yes},
		"system/com.x.y.z = {\n\tpath = /a.plist\n\tstate = waiting\n}\n":             {0, No},
		"system/com.x.y.z = {\n\tpath = /a.plist\n}\n":                                {0, Unknown},
		"system/com.x.y.z = {\n\tpath = /a.plist\n\tstate = running\n}\n":             {0, Unknown},
	} {
		pid, running, ok := ParseDaemonRun(text, "com.x.y.z")
		if !ok || pid != want.pid || running != want.running {
			t.Errorf("%q: %d %s %v", text, pid, running, ok)
		}
	}
	if _, _, ok := ParseDaemonRun("junk", "com.x.y.z"); ok {
		t.Error("junk was read")
	}
}
