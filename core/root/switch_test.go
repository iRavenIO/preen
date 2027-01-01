//go:build preentest

package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/records"
)

const dlabel = "com.example.sw.daemon"

// fakeLaunchd stands in for launchd: it keeps which labels are loaded and which
// carry an override, answers every form of launchctl the switch actions run, and
// records every call in order. Nothing here starts a program.
type fakeLaunchd struct {
	mu        sync.Mutex
	w         *world
	calls     []string
	overrides map[string]bool // label -> disabled
	// What each verb does. A form listed in fail ends with that status; one in
	// failErr ends with an error (as a timeout does). Either still takes effect
	// when the verb is in applies.
	fail    map[string]int
	failErr map[string]error
	applies map[string]bool
	// listBad makes the read of the overrides fail.
	listBad bool
	listTxt func() string
	// loadedErr makes the loaded check fail, loadedFrom names another plist.
	loadedErr  error
	loadedFrom string
	onForm     func(verb string)
	// pid is the process id the loaded daemon runs as; noPID leaves it out of
	// the print, and printBad makes the print fail.
	pid      int
	noPID    bool
	printBad bool
	// linger is how many reads of the state after a stop that launchd took
	// still list the daemon: 0 drops it at once, -1 never drops it.
	linger     int
	lingerSeen map[string]int
}

func newFake(t *testing.T, w *world) *fakeLaunchd {
	t.Helper()
	f := &fakeLaunchd{pid: 5555, w: w, overrides: map[string]bool{}, fail: map[string]int{}, failErr: map[string]error{}, applies: map[string]bool{}, lingerSeen: map[string]int{}}
	t.Cleanup(SetFormForTest(f.form))
	t.Cleanup(SetLaunchctlForTest(f.isLoaded, f.bootout))
	return f
}

func (f *fakeLaunchd) record(s string) {
	f.calls = append(f.calls, s)
}

func (f *fakeLaunchd) isLoaded(ctx context.Context, label string) (bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	args, _ := printArgs(label)
	f.record(strings.Join(args, " "))
	if f.loadedErr != nil {
		return false, "", f.loadedErr
	}
	path := f.w.lib("LaunchDaemons", label+".plist")
	if f.loadedFrom != "" {
		path = f.loadedFrom
	}
	if n, ok := f.lingerSeen[label]; ok {
		n++
		f.lingerSeen[label] = n
		if f.linger > 0 && n >= f.linger {
			f.w.loaded[label] = false
			delete(f.lingerSeen, label)
		}
	}
	return f.w.loaded[label], path, nil
}

func (f *fakeLaunchd) bootout(ctx context.Context, label string) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	args, _ := bootoutArgs(label)
	f.record(strings.Join(args, " "))
	if e := f.failErr["bootout"]; e != nil {
		if f.applies["bootout"] {
			f.w.loaded[label] = false
		}
		return -1, "", e
	}
	if x := f.fail["bootout"]; x != 0 {
		if f.applies["bootout"] {
			f.w.loaded[label] = false
		}
		return x, "stderr text", nil
	}
	if f.linger != 0 {
		f.lingerSeen[label] = 0
		return 0, "", nil
	}
	f.w.loaded[label] = false
	return 0, "", nil
}

func (f *fakeLaunchd) form(args []string) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(strings.Join(args, " "))
	verb := args[0]
	if f.onForm != nil {
		f.onForm(verb)
	}
	label := strings.TrimPrefix(args[len(args)-1], "system/")
	if verb == verbBootstrap {
		label = strings.TrimSuffix(filepath.Base(args[2]), ".plist")
	}
	apply := func() {
		switch verb {
		case verbDisable:
			f.overrides[label] = true
		case verbEnable:
			f.overrides[label] = false
		case verbBootstrap:
			f.w.loaded[label] = true
		}
	}
	if verb == verbPrint {
		if f.printBad {
			return 1, "", nil
		}
		if !f.w.loaded[label] {
			return 113, "", nil
		}
		txt := "system/" + label + " = {\n\tactive count = 1\n\tpath = " + f.w.lib("LaunchDaemons", label+".plist") + "\n\ttype = LaunchDaemon\n\tstate = running\n"
		if !f.noPID {
			txt += fmt.Sprintf("\tpid = %d\n", f.pid)
		}
		return 0, txt + "}\n", nil
	}
	if verb == verbPrintDisabled {
		if f.listBad {
			return 1, "", nil
		}
		if f.listTxt != nil {
			return 0, f.listTxt(), nil
		}
		var b strings.Builder
		b.WriteString("disabled services = {\n")
		for l, off := range f.overrides {
			state := "enabled"
			if off {
				state = "disabled"
			}
			fmt.Fprintf(&b, "\t\"%s\" => %s\n", l, state)
		}
		b.WriteString("}\n")
		return 0, b.String(), nil
	}
	if e := f.failErr[verb]; e != nil {
		if f.applies[verb] {
			apply()
		}
		return -1, "", e
	}
	if x := f.fail[verb]; x != 0 {
		if f.applies[verb] {
			apply()
		}
		return x, "", nil
	}
	apply()
	return 0, "", nil
}

// changes lists the calls that changed something: every form but the reads.
func (f *fakeLaunchd) changes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if !strings.HasPrefix(c, verbPrint+" ") && !strings.HasPrefix(c, verbPrintDisabled+" ") {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeLaunchd) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, " | ")
}

func (f *fakeLaunchd) none() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls) == 0
}

// swWorld is a world with a fake launchd and one launch daemon of an app that is
// gone.
type swWorld struct {
	*world
	f *fakeLaunchd
}

func newSW(t *testing.T) *swWorld {
	w := newWorld(t)
	f := newFake(t, w)
	s := &swWorld{w, f}
	s.plist(dlabel, "")
	return s
}

// daemonXML is the text of a launch daemon's plist: a Label and more keys.
func daemonXML(label, more string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>Label</key><string>` +
		label + `</string>` + more + `</dict></plist>`
}

// program makes the program that daemons run by default, in a folder of the fake
// /usr/local, and returns its path as the plist names it.
func (s *swWorld) program() string {
	p := filepath.Join(s.sys, "usr/local/bin/exampled")
	if !exists(p) {
		s.write(p, "#!/bin/sh\n")
		os.Chmod(p, 0o755)
	}
	return "/usr/local/bin/exampled"
}

func programKeys(prog string) string {
	return `<key>ProgramArguments</key><array><string>` + prog + `</string></array>`
}

func associatedKeys(ids ...string) string {
	var b strings.Builder
	b.WriteString(`<key>AssociatedBundleIdentifiers</key><array>`)
	for _, id := range ids {
		b.WriteString(`<string>` + id + `</string>`)
	}
	b.WriteString(`</array>`)
	return b.String()
}

// plist writes the daemon's plist with the label as its name.
func (s *swWorld) plist(label, more string) string {
	if !strings.Contains(more, "<key>Program") {
		more += programKeys(s.program())
	}
	p := s.lib("LaunchDaemons", label+".plist")
	s.write(p, daemonXML(label, more))
	return p
}

func (s *swWorld) disable(label string) Result {
	s.t.Helper()
	res, err := DisableDaemon(context.Background(), s.log, label, Options{})
	if err != nil {
		s.t.Fatalf("unexpected error: %v", err)
	}
	return res
}

func (s *swWorld) enable(label string) Result {
	s.t.Helper()
	res, err := EnableDaemon(context.Background(), s.log, label, Options{})
	if err != nil {
		s.t.Fatalf("unexpected error: %v", err)
	}
	return res
}

// Disable of a loaded daemon runs disable, then bootout, then reads the state, and logs each.
func TestDisableLoadedDaemonRunsTheFormsInOrder(t *testing.T) {
	s := newSW(t)
	s.loaded[dlabel] = true
	res := s.disable(dlabel)
	if res.State != StateDone || !res.Stopped || res.Enabled != "off" || res.Loaded != "no" {
		t.Fatalf("%+v", res)
	}
	want := "print system/" + dlabel + " | print system/" + dlabel + " | disable system/" + dlabel + " | bootout system/" + dlabel +
		" | print system/" + dlabel + " | print-disabled system | print system/" + dlabel
	if got := s.f.all(); got != want {
		t.Errorf("calls\n got %s\nwant %s", got, want)
	}
	if got := s.log.states(); got != "disable-daemon:asked,disable-daemon:done" {
		t.Errorf("lines %s", got)
	}
	last := s.log.lines[len(s.log.lines)-1]
	wantRuns := []records.StartupRun{{Form: "disable system/" + dlabel, Exit: 0}, {Form: "bootout system/" + dlabel, Exit: 0}}
	if len(last.Runs) != 2 || last.Runs[0] != wantRuns[0] || last.Runs[1] != wantRuns[1] {
		t.Errorf("runs %+v", last.Runs)
	}
	if last.Label != dlabel || last.Path != "/Library/LaunchDaemons/"+dlabel+".plist" || last.Person != s.uid || last.BundleID != "" {
		t.Errorf("record %+v", last)
	}
	if first := s.log.lines[0]; len(first.Runs) != 0 {
		t.Errorf("the asked line has runs: %+v", first)
	}
	if !exists(s.lib("LaunchDaemons", dlabel+".plist")) {
		t.Error("the plist was touched")
	}
}

// A daemon that is not loaded is only disabled.
func TestDisableOfAnUnloadedDaemonOnlyDisables(t *testing.T) {
	s := newSW(t)
	res := s.disable(dlabel)
	if res.State != StateDone || res.Stopped {
		t.Fatalf("%+v", res)
	}
	if got := strings.Join(s.f.changes(), " | "); got != "disable system/"+dlabel {
		t.Errorf("changes %s", got)
	}
	if !strings.Contains(res.Detail, "stays off after a restart until Enable") {
		t.Errorf("detail %q", res.Detail)
	}
}

// Enable bootstraps only a daemon that is not loaded, from the plist named after the label.
func TestEnableRunsTheFormsInOrder(t *testing.T) {
	s := newSW(t)
	s.f.overrides[dlabel] = true
	res := s.enable(dlabel)
	if res.State != StateDone || res.Enabled != "on" || res.Loaded != "yes" {
		t.Fatalf("%+v", res)
	}
	want := "print system/" + dlabel + " | enable system/" + dlabel + " | bootstrap system /Library/LaunchDaemons/" + dlabel + ".plist" +
		" | print-disabled system | print system/" + dlabel
	if got := s.f.all(); got != want {
		t.Errorf("calls\n got %s\nwant %s", got, want)
	}
	if got := s.log.states(); got != "enable-daemon:asked,enable-daemon:done" {
		t.Errorf("lines %s", got)
	}
	last := s.log.lines[len(s.log.lines)-1]
	if len(last.Runs) != 2 || last.Runs[1].Form != "bootstrap system /Library/LaunchDaemons/"+dlabel+".plist" || last.Runs[1].Exit != 0 {
		t.Errorf("runs %+v", last.Runs)
	}
	// Loaded already: no bootstrap.
	s2 := newSW(t)
	s2.loaded[dlabel] = true
	s2.f.overrides[dlabel] = true
	res = s2.enable(dlabel)
	if res.State != StateDone || !strings.Contains(res.Detail, "already loaded") {
		t.Fatalf("%+v", res)
	}
	if got := strings.Join(s2.f.changes(), " | "); got != "enable system/"+dlabel {
		t.Errorf("changes %s", got)
	}
}

// One check, one reason, and nothing runs.
func TestSwitchRefusals(t *testing.T) {
	big := strings.Repeat("x", maxPlist+10)
	type c struct {
		label  string
		prep   func(s *swWorld)
		reason string
		// reads says that the loaded check may have run (nothing else may).
		reads bool
	}
	cases := map[string]c{
		"bad label, one part":     {"x", func(s *swWorld) {}, ReasonBadLabel, false},
		"bad label, path in it":   {"com.x/../y.z", func(s *swWorld) {}, ReasonBadLabel, false},
		"bad label, two parts":    {"com.example", func(s *swWorld) {}, ReasonBadLabel, false},
		"bad label, empty":        {"", func(s *swWorld) {}, ReasonBadLabel, false},
		"apple label":             {"com.apple.thing.daemon", func(s *swWorld) { s.plist("com.apple.thing.daemon", "") }, ReasonApple, false},
		"apple label, other case": {"COM.Apple.thing", func(s *swWorld) { s.plist("COM.Apple.thing", "") }, ReasonApple, false},
		"preen label":             {apps.PreenID, func(s *swWorld) { s.plist(apps.PreenID, "") }, ReasonPreen, false},
		"preen label with a part": {apps.PreenID + ".helper", func(s *swWorld) { s.plist(apps.PreenID+".helper", "") }, ReasonPreen, false},
		"no plist":                {"com.example.none.daemon", func(s *swWorld) {}, ReasonGone, false},
		"another spelling":        {"com.example.case.daemon", func(s *swWorld) { s.plist("Com.Example.Case.Daemon", "") }, ReasonWrongName, false},
		"plist is a link": {"com.example.link.daemon", func(s *swWorld) {
			s.write(s.lib("Elsewhere.plist"), daemonXML("com.example.link.daemon", ""))
			os.Symlink(s.lib("Elsewhere.plist"), s.lib("LaunchDaemons", "com.example.link.daemon.plist"))
		}, ReasonLink, false},
		"plist is a folder": {"com.example.dir.daemon", func(s *swWorld) {
			s.mkdir(s.lib("LaunchDaemons", "com.example.dir.daemon.plist"))
		}, ReasonKind, false},
		"plist not owned by root": {dlabel, func(s *swWorld) { s.t.Cleanup(SetPlistOwnerForTest(s.uid + 1)) }, ReasonNotRoot, false},
		"plist writable by group": {dlabel, func(s *swWorld) { os.Chmod(s.lib("LaunchDaemons", dlabel+".plist"), 0o664) }, ReasonWritable, false},
		"plist writable by all":   {dlabel, func(s *swWorld) { os.Chmod(s.lib("LaunchDaemons", dlabel+".plist"), 0o646) }, ReasonWritable, false},
		"plist has two links": {dlabel, func(s *swWorld) {
			os.Link(s.lib("LaunchDaemons", dlabel+".plist"), s.lib("second.plist"))
		}, ReasonHardLinks, false},
		"plist over the size cap": {dlabel, func(s *swWorld) {
			s.plist(dlabel, `<key>X</key><string>`+big+`</string>`)
		}, ReasonTooBig, false},
		"plist cannot be parsed": {dlabel, func(s *swWorld) { s.write(s.lib("LaunchDaemons", dlabel+".plist"), "junk") }, ReasonPlist, false},
		"plist has no Label": {dlabel, func(s *swWorld) {
			s.write(s.lib("LaunchDaemons", dlabel+".plist"), `<?xml version="1.0"?><plist version="1.0"><dict><key>X</key><string>y</string></dict></plist>`)
		}, ReasonLabel, false},
		"Label is not the file name": {dlabel, func(s *swWorld) {
			s.write(s.lib("LaunchDaemons", dlabel+".plist"), daemonXML("com.example.other.daemon", ""))
		}, ReasonLabel, false},
		"index incomplete": {dlabel, func(s *swWorld) {
			apps.SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return nil, false, nil })
		}, ReasonIndexUnsure, false},
		"index fails": {dlabel, func(s *swWorld) {
			apps.SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return nil, true, errors.New("denied") })
		}, ReasonIndexUnsure, false},
		"protected app by its id": {"com.nordvpn.macos", func(s *swWorld) {
			s.install("NordVPN", "com.nordvpn.macos")
			s.plist("com.nordvpn.macos", "")
		}, ReasonProtected, false},
		"protected app by its program": {"com.example.vpnhelper.daemon", func(s *swWorld) {
			s.install("ProtonVPN", "ch.protonvpn.mac")
			s.plist("com.example.vpnhelper.daemon", programKeys(filepath.Join(s.sys, "Applications/ProtonVPN.app/Contents/MacOS/helper")))
		}, ReasonProtected, false},
		"protected app named but not installed": {"com.example.pw.daemon", func(s *swWorld) {
			s.plist("com.example.pw.daemon", associatedKeys("com.1password.1password"))
		}, ReasonProtected, false},
		"apple id named by the plist": {"com.example.named.daemon", func(s *swWorld) {
			s.plist("com.example.named.daemon", associatedKeys("com.apple.Safari"))
		}, ReasonApple, false},
		"program in a system folder": {"com.example.sys.daemon", func(s *swWorld) {
			s.plist("com.example.sys.daemon", programKeys("/usr/sbin/someprogram"))
		}, ReasonApple, false},
		"program in /System": {"com.example.sys.daemon", func(s *swWorld) {
			s.plist("com.example.sys.daemon", programKeys("/System/Library/Foo/bar"))
		}, ReasonApple, false},
		"program in /Library/Apple": {"com.example.sys.daemon", func(s *swWorld) {
			s.plist("com.example.sys.daemon", programKeys("/Library/Apple/usr/libexec/x"))
		}, ReasonApple, false},
		"program in /bin": {"com.example.sys.daemon", func(s *swWorld) {
			s.plist("com.example.sys.daemon", programKeys("/bin/helper"))
		}, ReasonApple, false},
		"program with spaces in a system folder": {"com.example.sys.daemon", func(s *swWorld) {
			s.plist("com.example.sys.daemon", programKeys("/usr/sbin/some program that is not there"))
		}, ReasonApple, false},
		"program is the engine": {"com.example.self.daemon", func(s *swWorld) {
			s.t.Cleanup(SetSelfExeForTest("/opt/self/preen"))
			s.plist("com.example.self.daemon", programKeys("/opt/self/preen"))
		}, ReasonPreen, false},
		"program in the engine's bundle": {"com.example.self.daemon", func(s *swWorld) {
			s.t.Cleanup(SetSelfExeForTest("/opt/Preen.app/Contents/MacOS/preen"))
			s.plist("com.example.self.daemon", programKeys("/opt/Preen.app/Contents/Resources/helper"))
		}, ReasonPreen, false},
		"preen's id named by the plist": {"com.example.named.daemon", func(s *swWorld) {
			s.plist("com.example.named.daemon", associatedKeys(apps.PreenID))
		}, ReasonPreen, false},
		"the engine cannot tell its own program": {dlabel, func(s *swWorld) { s.t.Cleanup(SetSelfExeForTest("")) }, ReasonPreen, false},
		"interpreter runs a command line": {"com.example.sh.daemon", func(s *swWorld) {
			s.plist("com.example.sh.daemon", `<key>ProgramArguments</key><array><string>/bin/sh</string><string>-c</string><string>echo hi</string></array>`)
		}, ReasonProgramUnknown, false},
		"interpreter with a script that is not there": {"com.example.py.daemon", func(s *swWorld) {
			s.plist("com.example.py.daemon", `<key>ProgramArguments</key><array><string>/usr/bin/python3</string><string>/opt/vendor/missing.py</string></array>`)
		}, ReasonProgramUnknown, false},
		"interpreter with a script that is not a path": {"com.example.py.daemon", func(s *swWorld) {
			s.plist("com.example.py.daemon", `<key>ProgramArguments</key><array><string>/usr/bin/python3</string><string>script.py</string></array>`)
		}, ReasonProgramUnknown, false},
		"interpreter with no script": {"com.example.py.daemon", func(s *swWorld) {
			s.plist("com.example.py.daemon", `<key>ProgramArguments</key><array><string>/usr/bin/env</string></array>`)
		}, ReasonProgramUnknown, false},
		"program that is hidden": {"com.example.hid.daemon", func(s *swWorld) {
			s.plist("com.example.hid.daemon", programKeys("/opt/some tool that is not there/x y"))
		}, ReasonProgramUnknown, false},
		"no program at all": {"com.example.none.daemon", func(s *swWorld) {
			s.write(s.lib("LaunchDaemons", "com.example.none.daemon.plist"), daemonXML("com.example.none.daemon", ""))
		}, ReasonProgramUnknown, false},
		"program that is not an absolute path": {"com.example.rel.daemon", func(s *swWorld) {
			s.plist("com.example.rel.daemon", programKeys("exampled"))
		}, ReasonProgramUnknown, false},
		"folder of the plists not owned by root": {dlabel, func(s *swWorld) {
			s.t.Cleanup(SetFolderOwnerForTest(func(f string) uint32 {
				if f == "/Library/LaunchDaemons" {
					return s.uid + 1
				}
				return s.uid
			}))
		}, ReasonFolderNotSafe, false},
		"folder of the plists writable by the group": {dlabel, func(s *swWorld) { os.Chmod(s.lib("LaunchDaemons"), 0o775) }, ReasonFolderNotSafe, false},
		"folder of the plists writable by others":    {dlabel, func(s *swWorld) { os.Chmod(s.lib("LaunchDaemons"), 0o757) }, ReasonFolderNotSafe, false},
		"/Library not owned by root": {dlabel, func(s *swWorld) {
			s.t.Cleanup(SetFolderOwnerForTest(func(f string) uint32 {
				if f == "/Library" {
					return s.uid + 1
				}
				return s.uid
			}))
		}, ReasonFolderNotSafe, false},
		"/Library writable by the group": {dlabel, func(s *swWorld) { os.Chmod(s.lib(), 0o775) }, ReasonFolderNotSafe, false},
		"/Library writable by others":    {dlabel, func(s *swWorld) { os.Chmod(s.lib(), 0o757) }, ReasonFolderNotSafe, false},
		"loaded from another plist": {dlabel, func(s *swWorld) {
			s.loaded[dlabel] = true
			s.f.loadedFrom = "/Applications/Other.app/Contents/Library/LaunchDaemons/" + dlabel + ".plist"
		}, ReasonDaemonLoadedElsewhere, true},
		"whether it is loaded cannot be told": {dlabel, func(s *swWorld) { s.f.loadedErr = errors.New("denied") }, ReasonLoadedUnknown, true},
	}
	for name, c := range cases {
		for _, action := range []string{ActionDisableDaemon, ActionEnableDaemon} {
			t.Run(name+"/"+action, func(t *testing.T) {
				s := newSW(t)
				c.prep(s)
				var res Result
				if action == ActionDisableDaemon {
					res = s.disable(c.label)
				} else {
					res = s.enable(c.label)
				}
				s.wantRefused(res, c.reason)
				if ch := s.f.changes(); len(ch) != 0 || s.bootCount() != 0 {
					t.Errorf("a form that changes state ran: %v %v", ch, s.boots)
				}
				if !c.reads && !s.f.none() {
					t.Errorf("launchctl was called: %s", s.f.all())
				}
				if got := s.log.states(); got != action+":asked,"+action+":refused" {
					t.Errorf("lines %s", got)
				}
				if len(s.log.lines[len(s.log.lines)-1].Runs) != 0 {
					t.Error("a refusal has runs")
				}
			})
		}
	}
}

// A daemon of an app that is installed, with nothing protected about it, is switched; so is a program
// of /usr/local.
func TestSwitchAllowsWhatIsNotLocked(t *testing.T) {
	s := newSW(t)
	s.install("Example", "com.example.sw")
	s.plist(dlabel, programKeys("/usr/local/bin/exampled")+associatedKeys("com.example.sw"))
	res := s.disable(dlabel)
	if res.State != StateDone || res.App != "com.example.sw" {
		t.Fatalf("%+v", res)
	}
}

// Without root a switch does nothing.
func TestSwitchNeedsRoot(t *testing.T) {
	s := newSW(t)
	SetEffectiveUIDForTest(501)
	before := s.snapshot()
	s.wantRefused(s.disable(dlabel), ReasonNeedsRoot)
	s.wantRefused(s.enable(dlabel), ReasonNeedsRoot)
	if !s.f.none() || strings.Join(before, "\n") != strings.Join(s.snapshot(), "\n") {
		t.Error("something ran or changed")
	}
}

// A switch needs a person.
func TestSwitchNeedsAPerson(t *testing.T) {
	s := newSW(t)
	SetSudoUIDForTest("", false)
	s.wantRefused(s.disable(dlabel), ReasonNoPerson)
	s.wantRefused(s.enable(dlabel), ReasonNoPerson)
	if !s.f.none() {
		t.Error("launchctl was called")
	}
}

// Without its asked line a switch does not run.
func TestSwitchRunsNothingWhenTheAskedLineFails(t *testing.T) {
	for _, action := range []string{ActionDisableDaemon, ActionEnableDaemon} {
		s := newSW(t)
		s.log.failOn = records.RootAsked
		var res Result
		var err error
		if action == ActionDisableDaemon {
			res, err = DisableDaemon(context.Background(), s.log, dlabel, Options{})
		} else {
			res, err = EnableDaemon(context.Background(), s.log, dlabel, Options{})
		}
		if !errors.Is(err, ErrLog) || res.State != StateFailed || res.Reason != ReasonLogFailed {
			t.Errorf("%s: %+v %v", action, res, err)
		}
		if !s.f.none() || s.bootCount() != 0 || len(s.log.lines) != 0 {
			t.Errorf("%s: something ran: %s", action, s.f.all())
		}
	}
}

// A dry run runs no form that changes state, writes no line and needs no root.
func TestSwitchDryRunChangesNothing(t *testing.T) {
	for _, action := range []string{ActionDisableDaemon, ActionEnableDaemon} {
		s := newSW(t)
		s.loaded[dlabel] = action == ActionDisableDaemon
		SetEffectiveUIDForTest(501)
		before := s.snapshot()
		var res Result
		var err error
		if action == ActionDisableDaemon {
			res, err = DisableDaemon(context.Background(), nil, dlabel, Options{DryRun: true})
		} else {
			res, err = EnableDaemon(context.Background(), nil, dlabel, Options{DryRun: true})
		}
		if err != nil || res.State != StateWould {
			t.Fatalf("%s: %+v %v", action, res, err)
		}
		if ch := s.f.changes(); len(ch) != 0 || s.bootCount() != 0 {
			t.Errorf("%s: a form that changes state ran: %v", action, ch)
		}
		if strings.Join(before, "\n") != strings.Join(s.snapshot(), "\n") || len(s.log.lines) != 0 {
			t.Errorf("%s: the tree changed or a line was written", action)
		}
		joined := strings.Join(res.Steps, "\n")
		if action == ActionDisableDaemon && (!strings.Contains(joined, "launchctl disable system/"+dlabel) || !strings.Contains(joined, "launchctl bootout system/"+dlabel)) {
			t.Errorf("steps %q", joined)
		}
		if action == ActionEnableDaemon && (!strings.Contains(joined, "launchctl enable system/"+dlabel) ||
			!strings.Contains(joined, "launchctl bootstrap system /Library/LaunchDaemons/"+dlabel+".plist")) {
			t.Errorf("steps %q", joined)
		}
	}
	// A dry run refuses for the same reasons.
	s := newSW(t)
	res, _ := DisableDaemon(context.Background(), nil, "com.apple.x.y", Options{DryRun: true})
	s.wantRefused(res, ReasonApple)
	s.loaded[dlabel] = true
	s.f.loadedFrom = "/elsewhere.plist"
	res, _ = DisableDaemon(context.Background(), nil, dlabel, Options{DryRun: true})
	s.wantRefused(res, ReasonDaemonLoadedElsewhere)
	s.f.loadedFrom = ""
	s.t.Cleanup(SetRealUIDForTest(100))
	SetEffectiveUIDForTest(501)
	res, _ = EnableDaemon(context.Background(), nil, dlabel, Options{DryRun: true})
	s.wantRefused(res, ReasonNoPerson)
}

// A failed form is never taken for success, and the state is read after it.
func TestDisableFailures(t *testing.T) {
	t.Run("disable fails and the override is not there", func(t *testing.T) {
		s := newSW(t)
		s.loaded[dlabel] = true
		s.f.fail[verbDisable] = 5
		res := s.disable(dlabel)
		s.wantFailed(res, ReasonDisableFailed)
		if got := strings.Join(s.f.changes(), " | "); got != "disable system/"+dlabel {
			t.Errorf("changes %s (bootout must not run)", got)
		}
		last := s.log.lines[len(s.log.lines)-1]
		if last.State != records.RootFailed || len(last.Runs) != 1 || last.Runs[0].Exit != 5 {
			t.Errorf("%+v", last)
		}
	})
	t.Run("disable times out, the read shows it took", func(t *testing.T) {
		s := newSW(t)
		s.loaded[dlabel] = true
		s.f.failErr[verbDisable] = errors.New("ran out of time")
		s.f.applies[verbDisable] = true
		res := s.disable(dlabel)
		if res.State != StateDone || res.Enabled != "off" || res.Loaded != "no" {
			t.Fatalf("%+v", res)
		}
		calls := s.f.all()
		if !strings.Contains(calls, "disable system/"+dlabel+" | print-disabled system | print system/"+dlabel+" | bootout") {
			t.Errorf("no read followed the timed out form: %s", calls)
		}
		if last := s.log.lines[len(s.log.lines)-1]; last.Runs[0].Exit != -1 || last.Runs[1].Form != "bootout system/"+dlabel {
			t.Errorf("runs %+v", last.Runs)
		}
	})
	t.Run("disable times out and the state cannot be read", func(t *testing.T) {
		s := newSW(t)
		s.loaded[dlabel] = true
		s.f.failErr[verbDisable] = errors.New("ran out of time")
		s.f.listBad = true
		res := s.disable(dlabel)
		s.wantFailed(res, ReasonUnverified)
		if res.Enabled != "unknown" || strings.Contains(res.Detail, "switched off") && !strings.Contains(res.Detail, "not known") {
			t.Errorf("a state was claimed: %+v", res)
		}
		if got := strings.Join(s.f.changes(), " | "); got != "disable system/"+dlabel {
			t.Errorf("changes %s", got)
		}
	})
	t.Run("bootout fails and the daemon is still loaded", func(t *testing.T) {
		s := newSW(t)
		s.loaded[dlabel] = true
		s.f.fail["bootout"] = 5
		res := s.disable(dlabel)
		s.wantFailed(res, ReasonStopFailed)
		if !strings.Contains(res.Detail, "switched off and loaded yes") || strings.Contains(res.Detail, "restart") {
			t.Errorf("detail %q", res.Detail)
		}
		if last := s.log.lines[len(s.log.lines)-1]; len(last.Runs) != 2 || last.Runs[1].Exit != 5 {
			t.Errorf("runs %+v", last.Runs)
		}
	})
	t.Run("bootout fails but the read shows it stopped", func(t *testing.T) {
		s := newSW(t)
		s.loaded[dlabel] = true
		s.f.failErr["bootout"] = errors.New("ran out of time")
		s.f.applies["bootout"] = true
		res := s.disable(dlabel)
		if res.State != StateDone {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("bootout fails and whether it is loaded cannot be read", func(t *testing.T) {
		s := newSW(t)
		s.loaded[dlabel] = true
		s.f.fail["bootout"] = 5
		calls := 0
		restore := SetLaunchctlForTest(func(ctx context.Context, label string) (bool, string, error) {
			calls++
			if calls > 1 {
				return false, "", errors.New("denied")
			}
			return true, s.lib("LaunchDaemons", label+".plist"), nil
		}, s.f.bootout)
		defer restore()
		res := s.disable(dlabel)
		s.wantFailed(res, ReasonUnverified)
		if res.Loaded != "unknown" {
			t.Errorf("a loaded state was claimed: %+v", res)
		}
	})
	t.Run("the forms end well and the read disagrees about the override", func(t *testing.T) {
		s := newSW(t)
		s.f.listTxt = func() string { return "disabled services = {\n\t\"" + dlabel + "\" => enabled\n}\n" }
		s.wantFailed(s.disable(dlabel), ReasonDisableFailed)
	})
	t.Run("the forms end well and the daemon is still loaded", func(t *testing.T) {
		s := newSW(t)
		s.loaded[dlabel] = true
		restore := SetLaunchctlForTest(func(ctx context.Context, label string) (bool, string, error) {
			return true, s.lib("LaunchDaemons", label+".plist"), nil
		}, s.f.bootout)
		defer restore()
		s.wantFailed(s.disable(dlabel), ReasonStopFailed)
	})
	t.Run("the forms end well and the state cannot be read", func(t *testing.T) {
		s := newSW(t)
		s.f.listBad = true
		res := s.disable(dlabel)
		s.wantFailed(res, ReasonUnverified)
		if res.Enabled != "unknown" {
			t.Errorf("%+v", res)
		}
	})
	t.Run("the read is in a shape that is not understood", func(t *testing.T) {
		s := newSW(t)
		s.f.listTxt = func() string { return "something else entirely\n" }
		s.wantFailed(s.disable(dlabel), ReasonUnverified)
	})
	t.Run("the caller stops waiting", func(t *testing.T) {
		s := newSW(t)
		ctx, cancel := context.WithCancel(context.Background())
		s.f.onForm = func(verb string) { cancel() }
		res, _ := DisableDaemon(ctx, s.log, dlabel, Options{})
		s.wantFailed(res, ReasonCancelled)
	})
}

// A failed form is never taken for success, as for disable.
func TestEnableFailures(t *testing.T) {
	t.Run("enable fails and the override is still there", func(t *testing.T) {
		s := newSW(t)
		s.f.overrides[dlabel] = true
		s.f.fail[verbEnable] = 5
		s.wantFailed(s.enable(dlabel), ReasonEnableFailed)
		if got := strings.Join(s.f.changes(), " | "); got != "enable system/"+dlabel {
			t.Errorf("changes %s (bootstrap must not run)", got)
		}
	})
	t.Run("enable times out, the read shows it took", func(t *testing.T) {
		s := newSW(t)
		s.f.overrides[dlabel] = true
		s.f.failErr[verbEnable] = errors.New("ran out of time")
		s.f.applies[verbEnable] = true
		res := s.enable(dlabel)
		if res.State != StateDone {
			t.Fatalf("%+v", res)
		}
		if !strings.Contains(s.f.all(), "enable system/"+dlabel+" | print-disabled system | print system/"+dlabel+" | bootstrap") {
			t.Errorf("no read followed the timed out form: %s", s.f.all())
		}
	})
	t.Run("enable times out and the state cannot be read", func(t *testing.T) {
		s := newSW(t)
		s.f.failErr[verbEnable] = errors.New("ran out of time")
		s.f.listBad = true
		s.wantFailed(s.enable(dlabel), ReasonUnverified)
	})
	t.Run("bootstrap fails and the daemon is not loaded", func(t *testing.T) {
		s := newSW(t)
		s.f.fail[verbBootstrap] = 5
		res := s.enable(dlabel)
		s.wantFailed(res, ReasonLoadFailed)
		if last := s.log.lines[len(s.log.lines)-1]; len(last.Runs) != 2 || last.Runs[1].Exit != 5 {
			t.Errorf("runs %+v", last.Runs)
		}
	})
	t.Run("bootstrap times out but the read shows it loaded", func(t *testing.T) {
		s := newSW(t)
		s.f.failErr[verbBootstrap] = errors.New("ran out of time")
		s.f.applies[verbBootstrap] = true
		if res := s.enable(dlabel); res.State != StateDone {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("bootstrap fails and whether it is loaded cannot be read", func(t *testing.T) {
		s := newSW(t)
		s.f.fail[verbBootstrap] = 5
		calls := 0
		defer SetLaunchctlForTest(func(ctx context.Context, label string) (bool, string, error) {
			calls++
			if calls > 1 {
				return false, "", errors.New("denied")
			}
			return false, "", nil
		}, s.f.bootout)()
		res := s.enable(dlabel)
		s.wantFailed(res, ReasonUnverified)
		if res.Loaded != "unknown" {
			t.Errorf("%+v", res)
		}
	})
	t.Run("the forms end well and it shows as off", func(t *testing.T) {
		s := newSW(t)
		s.f.listTxt = func() string { return "disabled services = {\n\t\"" + dlabel + "\" => disabled\n}\n" }
		s.wantFailed(s.enable(dlabel), ReasonEnableFailed)
	})
	t.Run("no override is shown and the plist says Disabled", func(t *testing.T) {
		s := newSW(t)
		s.plist(dlabel, `<key>Disabled</key><true/>`)
		s.f.listTxt = func() string { return "disabled services = {\n}\n" }
		s.wantFailed(s.enable(dlabel), ReasonEnableFailed)
	})
	t.Run("it ends up loaded from another plist", func(t *testing.T) {
		s := newSW(t)
		defer SetLaunchctlForTest(func(ctx context.Context, label string) (bool, string, error) {
			if len(s.f.changes()) == 0 {
				return false, "", nil
			}
			return true, "/elsewhere.plist", nil
		}, s.f.bootout)()
		s.wantFailed(s.enable(dlabel), ReasonLoadFailed)
	})
	t.Run("the forms end well and the state cannot be read", func(t *testing.T) {
		s := newSW(t)
		s.f.listBad = true
		s.wantFailed(s.enable(dlabel), ReasonUnverified)
	})
}

// The plist is looked at again, by handle, right before it is loaded.
func TestEnableLooksAtThePlistAgainBeforeLoadingIt(t *testing.T) {
	p := func(s *swWorld) string { return s.lib("LaunchDaemons", dlabel+".plist") }
	cases := map[string]func(s *swWorld){
		"another file under the name": func(s *swWorld) {
			tmp := s.lib("new.plist")
			s.write(tmp, daemonXML(dlabel, ""))
			os.Rename(tmp, p(s))
		},
		"the same file with another Label": func(s *swWorld) {
			os.WriteFile(p(s), []byte(daemonXML("com.example.other.daemon", "")), 0o644)
		},
		"the same file with other content": func(s *swWorld) {
			os.WriteFile(p(s), []byte(daemonXML(dlabel, programKeys("/opt/x/y"))), 0o644)
		},
		"the same file opened for others": func(s *swWorld) { os.Chmod(p(s), 0o666) },
		"a link in its place": func(s *swWorld) {
			os.Rename(p(s), s.lib("kept.plist"))
			os.Symlink(s.lib("kept.plist"), p(s))
		},
		"the file is gone": func(s *swWorld) { os.Rename(p(s), s.lib("kept.plist")) },
		"a second hard link": func(s *swWorld) {
			os.Link(p(s), s.lib("second.plist"))
		},
		"another owner": func(s *swWorld) { s.t.Cleanup(SetPlistOwnerForTest(s.uid + 1)) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSW(t)
			s.f.overrides[dlabel] = true
			defer SetBeforeLoadForTest(func() { change(s) })()
			res := s.enable(dlabel)
			s.wantFailed(res, ReasonChanged)
			if got := strings.Join(s.f.changes(), " | "); got != "enable system/"+dlabel {
				t.Errorf("changes %s (bootstrap must not run)", got)
			}
			if !strings.Contains(res.Detail, ". The plist was not loaded") {
				t.Errorf("detail %q", res.Detail)
			}
		})
	}
	// Left alone, the same hook gives a load.
	s := newSW(t)
	called := false
	defer SetBeforeLoadForTest(func() { called = true })()
	if res := s.enable(dlabel); res.State != StateDone || !called {
		t.Errorf("%+v called %v", res, called)
	}
}

// The plist is only ever the file named after the label, in its own folder.
func TestThePlistIsOnlyEverTheOneNamedByTheLabel(t *testing.T) {
	s := newSW(t)
	// A plist of the same name in another folder is never used.
	s.mkdir(s.lib("LaunchAgents"))
	os.Remove(s.lib("LaunchDaemons", dlabel+".plist"))
	s.write(s.lib("LaunchAgents", dlabel+".plist"), daemonXML(dlabel, ""))
	s.wantRefused(s.disable(dlabel), ReasonGone)
	// The folder of the launch daemons as a link is refused.
	s2 := newSW(t)
	real := s2.lib("RealDaemons")
	os.Rename(s2.lib("LaunchDaemons"), real)
	os.Symlink(real, s2.lib("LaunchDaemons"))
	s2.wantRefused(s2.disable(dlabel), ReasonLink)
	if !s2.f.none() {
		t.Error("launchctl was called")
	}
}

// The result of a refusal or a failure is also the last line of the log.
func TestSwitchLastLineAgreesWithTheResult(t *testing.T) {
	s := newSW(t)
	s.f.fail[verbDisable] = 5
	res := s.disable(dlabel)
	last := s.log.lines[len(s.log.lines)-1]
	if string(last.State) != res.State || last.Reason != res.Reason || last.Detail != res.Detail || last.Action != ActionDisableDaemon {
		t.Errorf("result %+v line %+v", res, last)
	}
	if got := len(res.Runs); got != 1 || res.Runs[0].Form != "disable system/"+dlabel {
		t.Errorf("runs %+v", res.Runs)
	}
}

// The read of the overrides is understood in both shapes launchd prints it in.
func TestReadBackUnderstandsBothShapesOfTheOverrides(t *testing.T) {
	for name, shape := range map[string]func(label string, off bool) string{
		"left edge": func(l string, off bool) string {
			return "disabled services = {\n\t\"" + l + "\" => " + map[bool]string{true: "disabled", false: "enabled"}[off] + "\n}\n"
		},
		"one tab in": func(l string, off bool) string {
			return "\n\tdisabled services = {\n\t\t\"" + l + "\" => " + map[bool]string{true: "disabled", false: "enabled"}[off] + "\n\t}\n\n"
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSW(t)
			s.f.listTxt = func() string { return shape(dlabel, s.f.overrides[dlabel]) }
			if res := s.disable(dlabel); res.State != StateDone || res.Enabled != "off" {
				t.Errorf("disable %+v", res)
			}
			if res := s.enable(dlabel); res.State != StateDone || res.Enabled != "on" {
				t.Errorf("enable %+v", res)
			}
		})
	}
}

// An interpreter whose script exists is judged by its script; a program that is missing is judged too
// (it is broken, not unknown).
func TestProgramRuleAllowsWhatCanBeJudged(t *testing.T) {
	s := newSW(t)
	s.write(filepath.Join(s.sys, "opt/vendor/run.sh"), "#!/bin/sh\n")
	os.Chmod(filepath.Join(s.sys, "opt/vendor/run.sh"), 0o755)
	s.plist(dlabel, `<key>ProgramArguments</key><array><string>/bin/sh</string><string>/opt/vendor/run.sh</string></array>`)
	if res := s.disable(dlabel); res.State != StateDone {
		t.Errorf("interpreter with a script: %+v", res)
	}
	s2 := newSW(t)
	s2.plist(dlabel, programKeys("/usr/local/bin/not-there"))
	if res := s2.disable(dlabel); res.State != StateDone {
		t.Errorf("missing program: %+v", res)
	}
	// The script of an interpreter is what is judged: one in a system folder is
	// Apple's.
	s3 := newSW(t)
	s3.plist(dlabel, `<key>ProgramArguments</key><array><string>/bin/sh</string><string>/usr/libexec/x.sh</string></array>`)
	s3.wantRefused(s3.disable(dlabel), ReasonApple)
}

// The program, every folder on the way, their owners and their modes are all looked at.
func TestEnableRefusesAProgramAnotherUserCouldReplace(t *testing.T) {
	prog := func(s *swWorld) string { return filepath.Join(s.sys, "usr/local/bin/exampled") }
	cases := map[string]func(s *swWorld){
		"program not owned by root": func(s *swWorld) {
			s.t.Cleanup(SetProgramOwnerForTest(func(p string) uint32 {
				if strings.HasSuffix(p, "/exampled") {
					return s.uid + 1
				}
				return s.uid
			}))
		},
		"folder of the program not owned by root": func(s *swWorld) {
			s.t.Cleanup(SetProgramOwnerForTest(func(p string) uint32 {
				if strings.HasSuffix(p, "/exampled") {
					return s.uid
				}
				return s.uid + 1
			}))
		},
		"program writable by the group":  func(s *swWorld) { os.Chmod(prog(s), 0o775) },
		"program writable by others":     func(s *swWorld) { os.Chmod(prog(s), 0o757) },
		"folder of the program writable": func(s *swWorld) { os.Chmod(filepath.Dir(prog(s)), 0o777) },
		"program is a folder": func(s *swWorld) {
			os.Remove(prog(s))
			os.Mkdir(prog(s), 0o755)
		},
		"program cannot be found": func(s *swWorld) { os.Remove(prog(s)) },
		"script of an interpreter writable": func(s *swWorld) {
			s.write(filepath.Join(s.sys, "opt/run.sh"), "x")
			os.Chmod(filepath.Join(s.sys, "opt/run.sh"), 0o666)
			s.plist(dlabel, `<key>ProgramArguments</key><array><string>/bin/sh</string><string>/opt/run.sh</string></array>`)
		},
	}
	for name, prep := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSW(t)
			s.program()
			prep(s)
			res := s.enable(dlabel)
			if res.State != StateRefused || res.Reason != ReasonProgramNotSafe {
				t.Fatalf("%+v", res)
			}
			if len(s.f.changes()) != 0 {
				t.Errorf("a form ran: %v", s.f.changes())
			}
		})
	}
	// Disable does not need the program to be safe: it only switches it off.
	s := newSW(t)
	os.Chmod(prog(s), 0o777)
	if res := s.disable(dlabel); res.State != StateDone {
		t.Errorf("disable: %+v", res)
	}
	// The program is looked at again right before the plist is loaded.
	s2 := newSW(t)
	defer SetBeforeLoadForTest(func() { os.Chmod(prog(s2), 0o777) })()
	res := s2.enable(dlabel)
	s2.wantFailed(res, ReasonProgramNotSafe)
	if got := strings.Join(s2.f.changes(), " | "); got != "enable system/"+dlabel {
		t.Errorf("changes %s", got)
	}
}

// A program is safe only when no folder on the way to it, links included, can be
// written by a person who is not root. Each folder is opened up on its own.
func TestProgramSafeLooksAtEveryFolderOnTheWay(t *testing.T) {
	s := newSW(t)
	s.write(filepath.Join(s.sys, "a/real/tool"), "x")
	s.write(filepath.Join(s.sys, "b/keep"), "x")
	for l, target := range map[string]string{"a/rel": "real", "b/abs": "/a/rel/tool"} {
		if err := os.Symlink(target, filepath.Join(s.sys, l)); err != nil {
			t.Fatal(err)
		}
	}
	chmod := func(rel string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(filepath.Join(s.sys, rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	way := []string{".", "a", "a/real", "b"}
	for _, rel := range way {
		chmod(rel, 0o755)
	}
	chmod("a/real/tool", 0o755)
	safe := func(when string) {
		t.Helper()
		if p := programSafe("/b/abs"); p != nil {
			t.Fatalf("refused %s: %+v", when, p)
		}
	}
	safe("at the start")
	for _, rel := range way {
		for _, mode := range []os.FileMode{0o775, 0o757} {
			chmod(rel, mode)
			if p := programSafe("/b/abs"); p == nil || p.reason != ReasonProgramNotSafe {
				t.Errorf("%s with mode %o: %+v", rel, mode, p)
			}
			chmod(rel, 0o755)
			safe("after " + rel)
		}
	}
}

// The folders are looked at again right before the plist is loaded.
func TestEnableLooksAtTheFoldersAgainBeforeLoadingIt(t *testing.T) {
	for name, folder := range map[string]func(s *swWorld) string{
		"the folder of the plists": func(s *swWorld) string { return s.lib("LaunchDaemons") },
		"/Library":                 func(s *swWorld) string { return s.lib() },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSW(t)
			defer SetBeforeLoadForTest(func() { os.Chmod(folder(s), 0o777) })()
			res := s.enable(dlabel)
			s.wantFailed(res, ReasonChanged)
			if got := strings.Join(s.f.changes(), " | "); got != "enable system/"+dlabel {
				t.Errorf("changes %s", got)
			}
		})
	}
}

// A daemon that carries this session is not stopped.
func TestDisableRefusesADaemonThatCarriesThisSession(t *testing.T) {
	cases := map[string]struct {
		prep   func(s *swWorld)
		reason string
	}{
		"it is the engine": {func(s *swWorld) { s.f.pid = 4242 }, ReasonThisSession},
		"it is the parent": {func(s *swWorld) { s.f.pid = 4000 }, ReasonThisSession},
		"it is pid 1":      {func(s *swWorld) { s.f.pid = 1 }, ReasonThisSession},
		"the chain breaks": {func(s *swWorld) {
			s.t.Cleanup(SetProcessTreeForTest(4242, map[int]int{4242: 4000}))
		}, ReasonThisSession},
		"the engine's parent cannot be read": {func(s *swWorld) {
			s.t.Cleanup(SetProcessTreeForTest(4242, map[int]int{}))
		}, ReasonThisSession},
		"no pid and a state that says nothing": {func(s *swWorld) { s.f.noPID = true }, ReasonThisSession},
		"the print cannot be read":             {func(s *swWorld) { s.f.printBad = true }, ReasonThisSession},
		"the print is cut":                     {func(s *swWorld) { s.t.Cleanup(SetFormFlagsForTest(func(a []string) string { return "cut" })) }, ReasonThisSession},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSW(t)
			s.loaded[dlabel] = true
			c.prep(s)
			s.wantRefused(s.disable(dlabel), c.reason)
			if len(s.f.changes()) != 0 {
				t.Errorf("a form ran: %v", s.f.changes())
			}
		})
	}
	// Another process, with the chain readable, is switched off; a daemon that
	// is loaded and does not run needs no chain at all.
	s := newSW(t)
	s.loaded[dlabel] = true
	if res := s.disable(dlabel); res.State != StateDone {
		t.Errorf("%+v", res)
	}
	// A dry run refuses the same way and enable is not affected.
	s2 := newSW(t)
	s2.loaded[dlabel] = true
	s2.f.pid = 4242
	res, _ := DisableDaemon(context.Background(), nil, dlabel, Options{DryRun: true})
	s2.wantRefused(res, ReasonThisSession)
	if res := s2.enable(dlabel); res.State != StateDone {
		t.Errorf("enable: %+v", res)
	}
}

// A form that timed out, was stopped or left cut output is not taken for one that ended well.
func TestOutcomesOfARunAreNotTakenForSuccess(t *testing.T) {
	for _, flag := range []string{"timeout", "canceled", "incomplete", "cut"} {
		t.Run("change form "+flag, func(t *testing.T) {
			s := newSW(t)
			s.f.applies[verbDisable] = true
			s.f.failErr[verbDisable] = nil
			defer SetFormFlagsForTest(func(a []string) string {
				if a[0] == verbDisable {
					return flag
				}
				return ""
			})()
			res := s.disable(dlabel)
			last := s.log.lines[len(s.log.lines)-1]
			if len(last.Runs) == 0 || last.Runs[0].Exit != -1 {
				t.Errorf("the run was logged as ended well: %+v", last.Runs)
			}
			if !strings.Contains(s.f.all(), "disable system/"+dlabel+" | print-disabled system") {
				t.Errorf("no read followed: %s", s.f.all())
			}
			// What the read showed decides, not the run that did not end well.
			if res.State != StateDone || res.Enabled != "off" {
				t.Errorf("state %s, enabled %s, want done and off", res.State, res.Enabled)
			}
		})
		t.Run("read "+flag, func(t *testing.T) {
			s := newSW(t)
			defer SetFormFlagsForTest(func(a []string) string {
				if a[0] == verbPrintDisabled {
					return flag
				}
				return ""
			})()
			res := s.disable(dlabel)
			s.wantFailed(res, ReasonUnverified)
			if res.Enabled != "unknown" {
				t.Errorf("a state was claimed: %+v", res)
			}
		})
	}
}

// An incomplete list of apps refuses even a daemon tied to an installed app.
func TestIncompleteIndexRefusesADaemonTiedToAnInstalledApp(t *testing.T) {
	s := newSW(t)
	s.install("Example", "com.example.sw")
	s.plist(dlabel, associatedKeys("com.example.sw"))
	apps.SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return nil, false, nil })
	s.wantRefused(s.disable(dlabel), ReasonIndexUnsure)
	s.wantRefused(s.enable(dlabel), ReasonIndexUnsure)
}

// The second look compares the label too.
func TestEnableComparesTheLabelAgain(t *testing.T) {
	s := newSW(t)
	p := s.lib("LaunchDaemons", dlabel+".plist")
	defer SetBeforeLoadForTest(func() {
		fi, _ := os.Stat(p)
		b, _ := os.ReadFile(p)
		b = []byte(strings.Replace(string(b), dlabel, dlabel[:len(dlabel)-1]+"x", 1))
		os.WriteFile(p, b, 0o644)
		os.Chtimes(p, fi.ModTime(), fi.ModTime())
	})()
	res := s.enable(dlabel)
	s.wantFailed(res, ReasonChanged)
	if !strings.Contains(res.Detail, "Label") {
		t.Errorf("detail %q", res.Detail)
	}
}

// The texts of a failure say only what the read showed.
func TestFailureTextsClaimOnlyWhatWasRead(t *testing.T) {
	s := newSW(t)
	s.loaded[dlabel] = true
	s.f.fail["bootout"] = 5
	s.f.listBad = true
	res := s.disable(dlabel)
	if res.State != StateFailed || strings.Contains(res.Detail, "stays off") || strings.Contains(res.Detail, "restart") {
		t.Errorf("%+v", res)
	}
	s2 := newSW(t)
	defer SetBeforeLoadForTest(func() { os.Chmod(s2.lib("LaunchDaemons", dlabel+".plist"), 0o666) })()
	res = s2.enable(dlabel)
	if strings.Contains(res.Detail, "switched on") {
		t.Errorf("a state was claimed: %q", res.Detail)
	}
}

// A folder or a program that root's mode closes can still be opened to others by
// an access list. An entry that only denies changes nothing.
func TestEnableReadsTheAccessLists(t *testing.T) {
	const allow, deny = "everyone allow write", "everyone deny delete"
	for _, c := range []struct {
		path, entry, reason string
	}{
		{"usr/local/bin/exampled", allow, ReasonProgramNotSafe},
		{"usr/local/bin", allow, ReasonProgramNotSafe},
		{"Library/LaunchDaemons", allow, ReasonFolderNotSafe},
		{"Library", allow, ReasonFolderNotSafe},
		{"usr/local/bin/exampled", deny, ""},
		{"Library/LaunchDaemons", deny, ""},
	} {
		t.Run(c.path+" "+c.entry, func(t *testing.T) {
			s := newSW(t)
			s.program()
			p := filepath.Join(s.sys, c.path)
			if out, err := exec.Command("/bin/chmod", "+a", c.entry, p).CombinedOutput(); err != nil {
				t.Fatalf("chmod +a: %v %s", err, out)
			}
			t.Cleanup(func() { _ = exec.Command("/bin/chmod", "-N", p).Run() })
			res := s.enable(dlabel)
			if c.reason == "" {
				if res.State != StateDone {
					t.Errorf("%+v", res)
				}
				return
			}
			if res.State != StateRefused || res.Reason != c.reason || len(s.f.changes()) != 0 {
				t.Errorf("%+v, forms %v", res, s.f.changes())
			}
		})
	}
}
