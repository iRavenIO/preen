//go:build preentest

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/startup"
	"gitlab.com/koushamad/preen/core/trash"
)

// StartupSimTB is the part of *testing.T the startup simulation needs.
type StartupSimTB interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
	Cleanup(func())
	TempDir() string
}

// StartupSim is a fake Mac with a small launchd behind the fake runners of
// package startup: the reads answer from its state, and the forms that change
// state change it. It starts no program, reads no real launch folder, asks no
// launchd and moves no real file. The texts it answers with were written by
// hand, in the shapes of the research; nothing is pasted from a real Mac.
type StartupSim struct {
	t StartupSimTB
	// Home is the fake home and Sys the fake system root.
	Home, Sys string
	// Tool is the program the simulated jobs run.
	Tool string

	mu      sync.Mutex
	over    map[string]bool   // label -> disabled
	loaded  map[string]string // label -> the plist launchd reports
	pid     map[string]int
	byPlist map[string]string
	changes []string
	// Fail makes the form with this verb end with status 1 and apply nothing.
	Fail map[string]bool
	// answers is what the read forms answer.
	answers map[string]simAnswer
}

type simAnswer struct {
	exit int
	text string
}

// NewStartupSim sets up the fake Mac. With home empty it makes a fake home and
// points the paths at it; a caller that has set the fake home already passes it.
func NewStartupSim(t StartupSimTB, home string) *StartupSim {
	t.Helper()
	if home == "" {
		h, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		home = h
		t.Cleanup(paths.SetRootForTest(home))
	}
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &StartupSim{t: t, Home: home, Sys: sys, Tool: "/usr/local/bin/tool",
		over: map[string]bool{}, loaded: map[string]string{}, pid: map[string]int{}, byPlist: map[string]string{},
		Fail: map[string]bool{}}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	t.Cleanup(startup.SetLaunchctlForTest(s.read))
	t.Cleanup(startup.SetLaunchctlChangeForTest(s.change))
	t.Cleanup(startup.SetUIDForTest(uint32(os.Getuid())))
	t.Cleanup(startup.SetSelfForTest(4242, "/Applications/Preen.app/Contents/Helpers/preen", []int{4000, 1}, true))
	t.Cleanup(startup.SetMoveForTest(func(p string) (string, error) { return trash.Default().Move(p) }))
	t.Cleanup(apps.SetLaunchServicesForTest(nil))
	t.Cleanup(apps.SetRunningIDsForTest(nil))
	t.Cleanup(apps.SetWritableForTest(nil))
	t.Cleanup(apps.SetLastOpenedForTest(func(string) (time.Time, bool) {
		return time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC), true
	}))
	for _, d := range []string{filepath.Join(home, "Library/LaunchAgents")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"Library/LaunchAgents", "Library/LaunchDaemons", "Applications", "usr/local/bin",
		"System/Library/LaunchAgents", "System/Library/LaunchDaemons"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := apps.Roots()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if err := os.MkdirAll(r.Path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.Put(filepath.Join(sys, "usr/local/bin/tool"), "x")
	s.Put(filepath.Join(sys, "bin/bash"), "x")
	s.sync()
	return s
}

// Put writes a file, with its folders.
func (s *StartupSim) Put(path, body string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *StartupSim) uid() string { return strconv.FormatUint(uint64(os.Getuid()), 10) }

// AgentDir is the person's LaunchAgents folder, DaemonDir the system's
// LaunchDaemons folder, both in the fake roots.
func (s *StartupSim) AgentDir() string  { return filepath.Join(s.Home, "Library/LaunchAgents") }
func (s *StartupSim) DaemonDir() string { return filepath.Join(s.Sys, "Library/LaunchDaemons") }

// Agent writes the plist of one launch agent of the person that runs the tool,
// and says whether launchd has it loaded (with a pid when loaded and pid > 0).
// A disabled agent has an override that switches it off.
func (s *StartupSim) Agent(label string, loaded bool, pid int, disabled bool) string {
	s.t.Helper()
	return s.AgentRunning(label, s.Tool, loaded, pid, disabled)
}

// AgentRunning is Agent for an agent that runs the given program.
func (s *StartupSim) AgentRunning(label, program string, loaded bool, pid int, disabled bool) string {
	s.t.Helper()
	plist := filepath.Join(s.AgentDir(), label+".plist")
	s.Put(plist, simAgentPlist(label, program))
	s.mu.Lock()
	s.byPlist[plist] = label
	if loaded {
		s.loaded[label] = plist
		s.pid[label] = pid
	}
	if disabled {
		s.over[label] = true
	}
	s.mu.Unlock()
	s.sync()
	return plist
}

// AgentWithSecrets is AgentRunning for an agent whose arguments and
// environment hold the simulator's token, which no list, event or log may show.
func (s *StartupSim) AgentWithSecrets(label, program string) string {
	s.t.Helper()
	plist := filepath.Join(s.AgentDir(), label+".plist")
	s.Put(plist, simLaunchPlist(`<key>Label</key><string>`+label+`</string><key>ProgramArguments</key><array><string>`+program+
		`</string><string>--token</string><string>`+SimSecret+`-arg</string></array><key>EnvironmentVariables</key><dict><key>API_KEY</key><string>`+
		SimSecret+`-env</string></dict><key>RunAtLoad</key><true/>`))
	s.mu.Lock()
	s.byPlist[plist] = label
	s.mu.Unlock()
	s.sync()
	return plist
}

// LoadedAgentWithSecrets is AgentWithSecrets for an agent that launchd has
// loaded, from its plist, with the given pid.
func (s *StartupSim) LoadedAgentWithSecrets(label, program string, pid int) string {
	s.t.Helper()
	plist := s.AgentWithSecrets(label, program)
	s.mu.Lock()
	s.loaded[label] = plist
	s.pid[label] = pid
	s.mu.Unlock()
	s.sync()
	return plist
}

// AllUsersAgent writes the plist of one launch agent in the system's
// LaunchAgents folder, which runs for every user, and says whether launchd has
// it loaded.
func (s *StartupSim) AllUsersAgent(label string, loaded bool, pid int) string {
	s.t.Helper()
	plist := filepath.Join(s.Sys, "Library/LaunchAgents", label+".plist")
	s.Put(plist, simAgentPlist(label, s.Tool))
	s.mu.Lock()
	s.byPlist[plist] = label
	if loaded {
		s.loaded[label] = plist
		s.pid[label] = pid
	}
	s.mu.Unlock()
	s.sync()
	return plist
}

// App installs an app with the given name and bundle id in the fake
// Applications folder and returns the folder of the bundle.
func (s *StartupSim) App(name, id string) string {
	s.t.Helper()
	dir := filepath.Join(s.Sys, "Applications", name+".app")
	s.Put(filepath.Join(dir, "Contents/Info.plist"), `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>`+
		id+`</string><key>CFBundleName</key><string>`+name+`</string></dict></plist>`)
	s.Put(filepath.Join(dir, "Contents/MacOS/"+name), "x")
	return dir
}

// UID is the user id of the fake Mac, as launchd domains name it.
func (s *StartupSim) UID() string { return s.uid() }

// Daemon writes the plist of one launch daemon of a command line tool. The
// plist's arguments hold a token, which no list or log may show.
func (s *StartupSim) Daemon(label string) string {
	s.t.Helper()
	plist := filepath.Join(s.DaemonDir(), label+".plist")
	s.Put(plist, simLaunchPlist(`<key>Label</key><string>`+label+`</string><key>ProgramArguments</key><array><string>`+s.Tool+
		`</string><string>--token</string><string>`+SimSecret+`</string></array><key>RunAtLoad</key><true/>`))
	s.sync()
	return plist
}

// SimSecret is the token the simulated daemon carries in its arguments.
const SimSecret = "TOKEN-7c1f90ab42d3e856"

// Changes lists the forms of launchctl that changed state, in order, each as
// one line.
func (s *StartupSim) Changes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.changes...)
}

// sync rewrites the answers of the read forms from the state.
func (s *StartupSim) sync() {
	u := s.uid()
	s.mu.Lock()
	defer s.mu.Unlock()
	var labels []string
	for l := range s.loaded {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	var list, dom []string
	for _, l := range labels {
		p := "-"
		if s.pid[l] > 0 {
			p = strconv.Itoa(s.pid[l])
		}
		list = append(list, p+"\t0\t"+l)
		dom = append(dom, strconv.Itoa(s.pid[l])+" 0 "+l)
	}
	var overLabels []string
	for l := range s.over {
		overLabels = append(overLabels, l)
	}
	sort.Strings(overLabels)
	a := map[string]simAnswer{
		"list":                    {0, simListText(list...)},
		"print gui/" + u:          {0, simDomainText("gui/"+u, dom...)},
		"print system":            {0, simDomainText("system")},
		"print-disabled gui/" + u: {0, simDisabledText(s.over, overLabels...)},
		"print-disabled system":   {0, simDisabledText(nil)},
	}
	for _, l := range labels {
		a["print gui/"+u+"/"+l] = simAnswer{0, simServiceText("gui/"+u, l, s.loaded[l], s.pid[l])}
	}
	s.answers = a
}

// read answers the forms of launchctl that only read.
func (s *StartupSim) read(args []string) (int, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.Join(args, " ")
	if a, ok := s.answers[key]; ok {
		return a.exit, a.text, nil
	}
	if args[0] == "print" && len(args) > 1 && strings.Contains(args[1], "/") {
		return 113, "", nil
	}
	return 0, "", fmt.Errorf("nothing was set up for %s", key)
}

// change answers the forms that change state, and changes the state.
func (s *StartupSim) change(args []string) (int, error) {
	s.mu.Lock()
	s.changes = append(s.changes, strings.Join(args, " "))
	verb := args[0]
	if s.Fail[verb] {
		s.mu.Unlock()
		return 1, nil
	}
	label := ""
	if len(args) > 1 {
		label = args[1][strings.LastIndex(args[1], "/")+1:]
	}
	switch verb {
	case "disable":
		s.over[label] = true
	case "enable":
		s.over[label] = false
	case "bootout":
		delete(s.loaded, label)
		delete(s.pid, label)
	case "bootstrap":
		l := s.byPlist[args[2]]
		s.loaded[l] = args[2]
	}
	s.mu.Unlock()
	s.sync()
	return 0, nil
}

func simListText(lines ...string) string {
	return "PID\tStatus\tLabel\n" + strings.Join(lines, "\n") + "\n"
}

func simDomainText(domain string, services ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s = {\n\ttype = login\n\thandle = 501\n\tservice count = %d\n\n\tservices = {\n", domain, len(services))
	for _, s := range services {
		f := strings.Fields(s)
		fmt.Fprintf(&b, "\t\t%8s %6s \t%s\n", f[0], f[1], f[2])
	}
	b.WriteString("\t}\n\n\tendpoints = {\n\t\t\"com.example.port\" = {\n\t\t\tport = 0x1234\n\t\t}\n\t}\n}\n")
	return b.String()
}

// simServiceText is the print of one service. Its arguments and environment
// blocks hold the token, as real ones may.
func simServiceText(domain, label, path string, pid int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%s = {\n\tactive count = 1\n\tpath = %s\n\ttype = LaunchAgent\n\tstate = running\n", domain, label, path)
	if pid > 0 {
		fmt.Fprintf(&b, "\tpid = %d\n", pid)
	}
	b.WriteString("\targuments = {\n\t\t/usr/local/bin/tool\n\t\t--token\n\t\t" + SimSecret + "-arg\n\t}\n")
	b.WriteString("\tenvironment = {\n\t\tAPI_KEY => " + SimSecret + "-env\n\t\tPATH => /usr/bin\n\t}\n")
	b.WriteString("\tendpoints = {\n\t\t\"x\" = {\n\t\t\tpath = /not/this/one\n\t\t}\n\t}\n}\n")
	return b.String()
}

func simDisabledText(over map[string]bool, labels ...string) string {
	var b strings.Builder
	b.WriteString("\n\tdisabled services = {\n")
	for _, l := range labels {
		state := "enabled"
		if over[l] {
			state = "disabled"
		}
		fmt.Fprintf(&b, "\t\t\"%s\" => %s\n", l, state)
	}
	b.WriteString("\t}\n\n")
	return b.String()
}

func simLaunchPlist(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>` + body + `</dict></plist>`
}

func simAgentPlist(label, program string) string {
	return simLaunchPlist(`<key>Label</key><string>` + label + `</string><key>ProgramArguments</key><array><string>` + program +
		`</string></array><key>RunAtLoad</key><true/>`)
}
