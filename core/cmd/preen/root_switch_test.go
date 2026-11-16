//go:build preentest

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
	rootengine "gitlab.com/koushamad/preen/core/root"
)

const switchLabel = "com.example.cmd.daemon"

// launchdStub is a small launchd: which labels carry an override and which are
// loaded. It records every form and starts nothing.
type launchdStub struct {
	mu       sync.Mutex
	calls    []string
	disabled map[string]bool
	loaded   map[string]bool
	plist    string
}

func (l *launchdStub) changing() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, c := range l.calls {
		if !strings.HasPrefix(c, "print") {
			out = append(out, c)
		}
	}
	return out
}

// switchWorld puts one launch daemon's plist in the fake /Library/LaunchDaemons
// and a launchd stub behind the engine.
func switchWorld(t *testing.T) (home string, l *launchdStub) {
	t.Helper()
	home, _, _ = rootWorld(t)
	l = &launchdStub{disabled: map[string]bool{}, loaded: map[string]bool{}}
	p, err := paths.SystemPath("/Library/LaunchDaemons/" + switchLabel + ".plist")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := paths.SystemPath("/usr/local/bin/exampled")
	if err != nil {
		t.Fatal(err)
	}
	writeText(t, prog, "#!/bin/sh\n")
	if err := os.Chmod(prog, 0o755); err != nil {
		t.Fatal(err)
	}
	writeText(t, p, `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Label</key><string>`+switchLabel+`</string><key>ProgramArguments</key><array><string>/usr/local/bin/exampled</string></array></dict></plist>`)
	l.plist = p
	t.Cleanup(rootengine.SetFormForTest(func(args []string) (int, string, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.calls = append(l.calls, strings.Join(args, " "))
		switch args[0] {
		case "disable":
			l.disabled[switchLabel] = true
		case "enable":
			l.disabled[switchLabel] = false
		case "bootstrap":
			l.loaded[switchLabel] = true
		case "print":
			if !l.loaded[switchLabel] {
				return 113, "", nil
			}
			return 0, "system/" + switchLabel + " = {\n\tpath = " + l.plist + "\n\tstate = running\n\tpid = 5555\n}\n", nil
		case "print-disabled":
			state := "enabled"
			if l.disabled[switchLabel] {
				state = "disabled"
			}
			return 0, "disabled services = {\n\t\"" + switchLabel + "\" => " + state + "\n}\n", nil
		}
		return 0, "", nil
	}))
	t.Cleanup(rootengine.SetLaunchctlForTest(
		func(ctx context.Context, label string) (bool, string, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.calls = append(l.calls, "print system/"+label)
			return l.loaded[label], l.plist, nil
		},
		func(ctx context.Context, label string) (int, string, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.calls = append(l.calls, "bootout system/"+label)
			l.loaded[label] = false
			return 0, "", nil
		}))
	return home, l
}

// Mutation caught: the command acts, or opens the log, without root.
func TestSwitchCommandsNeedSudo(t *testing.T) {
	home, l := switchWorld(t)
	for _, args := range [][]string{
		{"root", "disable-daemon", switchLabel},
		{"root", "enable-daemon", switchLabel},
	} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "sudo preen root "+args[1]+" "+switchLabel) || !strings.Contains(r.err, "nothing was done") {
			t.Errorf("%v: code %d stderr %q", args, r.code, r.err)
		}
	}
	if len(l.calls) != 0 || exists(filepath.Join(home, "Library/Application Support/preen")) {
		t.Errorf("something was done or logged: %v", l.calls)
	}
}

// Mutation caught: a dry run needs root, runs a form that changes state or
// creates the log; a refused dry run does not exit 3.
func TestSwitchDryRun(t *testing.T) {
	home, l := switchWorld(t)
	before := snapshot(t, home)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"root", "disable-daemon", "--dry-run", switchLabel}, "launchctl disable system/" + switchLabel},
		{[]string{"root", "enable-daemon", "--dry-run", switchLabel}, "launchctl bootstrap system /Library/LaunchDaemons/" + switchLabel + ".plist"},
	} {
		r := runCmd(t, opts{}, c.args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "Dry run") || !strings.Contains(r.stdout, c.want) {
			t.Errorf("%v: code %d out %q err %q", c.args, r.code, r.stdout, r.err)
		}
	}
	if ch := l.changing(); len(ch) != 0 {
		t.Errorf("a form that changes state ran: %v", ch)
	}
	if !same(before, snapshot(t, home)) || exists(filepath.Join(home, "Library/Application Support/preen")) {
		t.Error("the home changed or the log was created")
	}
	for _, name := range []string{"disable-daemon", "enable-daemon"} {
		r := runCmd(t, opts{}, "root", name, "--dry-run", "com.apple.x.y")
		if r.code != exitFailed || !strings.Contains(r.stdout, "refused (apple)") {
			t.Errorf("%s: code %d out %q", name, r.code, r.stdout)
		}
	}
}

// Mutation caught: the real run does not reach the engine, prints no result, or
// leaves no line with the forms.
func TestSwitchRealRunAsRoot(t *testing.T) {
	_, l := switchWorld(t)
	t.Cleanup(rootengine.SetEffectiveUIDForTest(0))
	l.mu.Lock()
	l.loaded[switchLabel] = true
	l.mu.Unlock()
	r := runCmd(t, opts{root: true}, "root", "disable-daemon", switchLabel)
	if r.code != exitOK || !strings.Contains(r.stdout, "The launch daemon "+switchLabel+": switched off, and stopped now") ||
		!strings.Contains(r.stdout, "Read from launchd afterwards: switched off, loaded no") || !strings.Contains(r.stdout, "Recorded in") {
		t.Fatalf("disable: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if got := strings.Join(l.changing(), " | "); got != "disable system/"+switchLabel+" | bootout system/"+switchLabel {
		t.Errorf("forms %s", got)
	}
	r = runCmd(t, opts{root: true}, "root", "enable-daemon", switchLabel)
	if r.code != exitOK || !strings.Contains(r.stdout, "switched on, and loaded now") {
		t.Fatalf("enable: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	lr := result{stdout: rootLogText(t, personDirOf(t))}
	for _, s := range []string{"asked disable-daemon", "did disable-daemon", "asked enable-daemon", "did enable-daemon"} {
		if !strings.Contains(lr.stdout, s) {
			t.Errorf("log lacks %q: %q", s, lr.stdout)
		}
	}
	// A refusal of the engine is a failure exit.
	r = runCmd(t, opts{root: true}, "root", "disable-daemon", "com.example.nothere.daemon")
	if r.code != exitFailed || !strings.Contains(r.stdout, "refused (gone)") {
		t.Errorf("code %d out %q", r.code, r.stdout)
	}
}

// Mutation caught: the help does not say what each action does, that Disable
// holds after a restart until Enable, or that there is a dry run; a wrong number
// of arguments is not a usage error.
func TestSwitchUsageAndHelp(t *testing.T) {
	switchWorld(t)
	for _, a := range [][]string{{"root", "disable-daemon"}, {"root", "enable-daemon"}, {"root", "disable-daemon", "a", "b"}} {
		if r := runCmd(t, opts{}, a...); r.code != exitUsage {
			t.Errorf("%v: code %d", a, r.code)
		}
	}
	r := runCmd(t, opts{}, "root", "disable-daemon", "--help")
	for _, s := range []string{"launchctl disable system/LABEL", "launchctl bootout", "off after a restart until you run", "Enable", "--dry-run", "cannot find out", "carries this"} {
		if r.code != exitOK || !strings.Contains(r.stdout, s) {
			t.Errorf("disable help lacks %q: code %d", s, r.code)
		}
	}
	r = runCmd(t, opts{}, "root", "enable-daemon", "--help")
	for _, s := range []string{"launchctl enable system/LABEL", "launchctl", "bootstrap system", "--dry-run", "another user could replace"} {
		if r.code != exitOK || !strings.Contains(r.stdout, s) {
			t.Errorf("enable help lacks %q: code %d", s, r.code)
		}
	}
	r = runCmd(t, opts{}, "root", "--help")
	if !strings.Contains(r.stdout, "disable-daemon") || !strings.Contains(r.stdout, "enable-daemon") {
		t.Error("the root help does not list the two actions")
	}
}
