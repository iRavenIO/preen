package seen

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/speedtest"
)

const helperEnv = "PREEN_SEEN_HELPER"

// TestMain also is the invented agent: it starts a shell that starts a sleep.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) != "" {
		sh := exec.Command("/bin/sh", "-c", "/bin/sleep 600 & echo ready; wait")
		sh.Stdout = os.Stdout
		if err := sh.Start(); err != nil {
			os.Exit(1)
		}
		sh.Wait()
		time.Sleep(10 * time.Minute)
		return
	}
	os.Exit(m.Run())
}

// fake is an invented Mac.
type fake struct {
	rows  []procs.Row
	paths map[int]string
	args  map[int][]string
	conns []netmon.Conn
	asked map[int]int // how often the arguments were read
	err   error
}

func newFake() *fake {
	return &fake{paths: map[int]string{}, args: map[int][]string{}, asked: map[int]int{}}
}

func (f *fake) add(pid, ppid int, start int64, path string, args ...string) {
	f.remove(pid)
	f.rows = append(f.rows, procs.Row{PID: pid, PPID: ppid, Start: start, Name: filepath.Base(path)})
	f.paths[pid], f.args[pid] = path, args
}

func (f *fake) remove(pid int) {
	f.rows = slices.DeleteFunc(f.rows, func(r procs.Row) bool { return r.PID == pid })
}

func (f *fake) orphan(pid int) {
	for i := range f.rows {
		if f.rows[i].PID == pid {
			f.rows[i].PPID = 1
		}
	}
}

func (f *fake) reads() Reads {
	return Reads{
		Table: func() ([]procs.Row, error) { return slices.Clone(f.rows), f.err },
		Path:  func(pid int, _ int64) (string, error) { return f.paths[pid], nil },
		Args: func(pid int, _ int64) (procs.Program, error) {
			f.asked[pid]++
			return procs.Program{Path: f.paths[pid], Args: f.args[pid]}, nil
		},
		Folder: func(int, int64) (string, error) { return "/invented/project", nil },
		Conns:  func([]int) ([]netmon.Conn, error) { return f.conns, nil },
	}
}

var at = time.Unix(1000, 0)

func tick(t *testing.T, w *Watcher, n int) Changes {
	t.Helper()
	ch, err := w.Tick(at.Add(time.Duration(n) * 2 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func pidsOf(ps []Program) []int {
	out := []int{}
	for _, p := range ps {
		out = append(out, p.PID)
	}
	return out
}

func TestAgentOf(t *testing.T) {
	node := "/opt/bin/node"
	for _, c := range []struct {
		path string
		args []string
		want string
	}{
		{path: "/opt/homebrew/bin/claude", want: claudeCode},
		{path: "/x/Claude/claude-code/2.1/claude.app/Contents/MacOS/claude", want: claudeCode},
		{path: "/x/.local/share/claude/versions/2.1.3", want: claudeCode},
		{path: "/Applications/Claude.app/Contents/MacOS/Claude"},
		{path: "/Applications/Claude.app/Contents/Frameworks/Claude Helper.app/Contents/MacOS/Claude Helper"},
		{path: "/x/codex", want: codex},
		{path: "/x/codex-aarch64-apple-darwin", want: codex},
		{path: "/x/gemini", want: geminiCLI},
		{path: "/x/copilot", want: copilotCLI},
		{path: "/x/opencode", want: opencode},
		{path: "/x/node_modules/@anthropic-ai/claude-code/bin/claude.exe", want: claudeCode},
		{path: "/x/node_modules/@anthropic-ai/claude-code/vendor/rg"},
		{path: node, args: []string{"node", "/x/node_modules/@openai/codex/bin/codex.js"}, want: codex},
		{path: node, args: []string{"node", "-r", "/x/@openai/codex/hook.js", "app.js"}},
		{path: node, args: []string{"node", "--require", "h.js", "--max-old-space-size=8", "/x/@google/gemini-cli/dist/i.js"}, want: geminiCLI},
		{path: node, args: []string{"node", "/x/bin/codex"}, want: codex},
		{path: node, args: []string{"node", "/x/lib/codex"}},
		{path: node, args: []string{"node", "/x/@openai/codex-other/i.js"}},
		{path: node, args: []string{"node", "server.js", "/x/@openai/codex/i.js"}},
		{path: node, args: []string{"node", "-e", "/x/bin/claude"}},
		{path: node, args: []string{"node", "--", "/x/@github/copilot/index.js"}, want: copilotCLI},
		{path: node, args: []string{"node"}},
		{path: node, args: []string{"gemini"}, want: geminiCLI},
		{path: node, args: []string{"gemini-server"}},
		{path: node},
		{path: "/x/bun", args: []string{"bun", "run", "/x/node_modules/opencode-ai/bin/opencode"}, want: opencode},
		{path: "/x/deno", args: []string{"deno", "run", "-A", "/x/@anthropic-ai/claude-code/cli.js"}, want: claudeCode},
		{path: "/bin/sh", args: []string{"sh", "/x/bin/claude"}},
		{path: ""},
	} {
		got, ok := AgentOf(c.path, c.args)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%q %q: %q %v, want %q", c.path, c.args, got, ok, c.want)
		}
	}
	var names []string
	for _, r := range agentlog.Readers() {
		names = append(names, r.Agent())
	}
	for _, n := range []string{claudeCode, codex, geminiCLI, copilotCLI, opencode} {
		if !slices.Contains(names, n) {
			t.Errorf("core/agentlog has no agent %q", n)
		}
	}
}

func TestTreeFollowsChildrenOfAnEndedParent(t *testing.T) {
	f := newFake()
	f.add(10, 1, 100, "/b/claude", "claude")
	f.add(11, 10, 110, "/bin/sh", "sh")
	f.add(12, 11, 120, "/bin/sleep", "sleep", "60")
	f.add(20, 1, 90, "/bin/other", "other")
	w := New(f.reads())
	ch := tick(t, w, 0)
	if got := pidsOf(ch.New); !slices.Equal(got, []int{10, 11, 12}) && len(got) != 3 {
		t.Fatalf("new %v", got)
	}
	tree := w.Tree(ch.New[slices.IndexFunc(ch.New, func(p Program) bool { return p.PID == 10 })].Root)
	if !slices.Equal(pidsOf(tree), []int{10, 11, 12}) {
		t.Fatalf("tree %v", pidsOf(tree))
	}
	root := tree[0]
	if root.Agent != claudeCode || !root.Early || root.Parent != "" || tree[2].Parent != tree[1].ID ||
		tree[2].Root != root.ID || tree[2].Folder != "/invented/project" || tree[2].Args != "sleep 60" ||
		!root.Start.Equal(time.Unix(0, 100)) {
		t.Fatalf("%+v", tree)
	}
	if f.asked[20] != 0 {
		t.Fatal("read the arguments of a process outside the tree")
	}
	f.remove(11)
	f.orphan(12)
	f.add(13, 12, 130, "/bin/date", "date")
	ch = tick(t, w, 1)
	if !slices.Equal(pidsOf(ch.Ended), []int{11}) || !ch.Ended[0].End.Equal(at.Add(2*time.Second)) {
		t.Fatalf("ended %+v", ch.Ended)
	}
	if !slices.Equal(pidsOf(ch.New), []int{13}) || ch.New[0].Early {
		t.Fatalf("new %+v", ch.New)
	}
	if got := pidsOf(w.Tree(root.ID)); !slices.Equal(got, []int{10, 12, 13}) {
		t.Fatalf("tree %v", got)
	}
	// A table that cannot be read changes nothing.
	f.err, f.rows = errors.New("no table"), nil
	if _, err := w.Tick(at); err == nil || len(w.Tree(root.ID)) != 3 {
		t.Fatal("the state did not stay")
	}
}

func TestUnplacedIsNotGuessed(t *testing.T) {
	f := newFake()
	f.add(10, 1, 100, "/b/claude", "claude")
	w := New(f.reads())
	tick(t, w, 0)
	f.add(30, 1, 200, "/bin/sleep", "sleep")
	if ch := tick(t, w, 1); len(ch.New) != 0 || f.asked[30] != 0 {
		t.Fatalf("placed %+v", ch.New)
	}
}

func TestNumberUsedAgain(t *testing.T) {
	f := newFake()
	f.add(10, 1, 100, "/b/claude", "claude")
	f.add(11, 10, 110, "/bin/sh", "sh")
	f.add(40, 10, 50, "/bin/older", "older") // older than the agent: the number 10 was another's
	w := New(f.reads())
	if ch := tick(t, w, 0); len(ch.New) != 2 {
		t.Fatalf("new %v", pidsOf(ch.New))
	}
	// The child's number now belongs to a program of its own.
	f.add(11, 1, 300, "/bin/sh", "sh")
	ch := tick(t, w, 1)
	if !slices.Equal(pidsOf(ch.Ended), []int{11}) || len(ch.New) != 0 {
		t.Fatalf("%+v", ch)
	}
	// The agent's number is used again by no agent.
	f.add(10, 1, 400, "/bin/sh", "sh")
	f.add(12, 10, 410, "/bin/sleep", "sleep")
	if ch := tick(t, w, 2); len(ch.New) != 0 || !slices.Equal(pidsOf(ch.Ended), []int{10}) {
		t.Fatalf("%+v", ch)
	}
}

func TestExecIsAProgramOfItsOwn(t *testing.T) {
	f := newFake()
	f.add(10, 1, 100, "/b/claude", "claude")
	f.add(11, 10, 110, "/bin/sh", "sh", "-c", "x")
	f.add(50, 1, 90, "/bin/zsh", "zsh")
	f.add(51, 50, 95, "/bin/zsh", "zsh")
	f.add(52, 51, 96, "/bin/cat", "cat")
	w := New(f.reads())
	one := tick(t, w, 0)
	old := one.New[slices.IndexFunc(one.New, func(p Program) bool { return p.PID == 11 })]
	f.add(11, 10, 110, "/bin/make", "make")
	ch := tick(t, w, 1)
	if len(ch.Ended) != 1 || ch.Ended[0].ID != old.ID || len(ch.New) != 1 || ch.New[0].ID == old.ID ||
		ch.New[0].Parent != old.Parent || ch.New[0].Root != old.Root || ch.New[0].Args != "make" ||
		!ch.New[0].Start.Equal(at.Add(2*time.Second)) {
		t.Fatalf("%+v", ch)
	}
	// A shell that was in no tree execs into an agent: its child joins.
	f.add(51, 50, 95, "/b/codex", "codex")
	ch = tick(t, w, 2)
	if got := pidsOf(ch.New); len(got) != 2 || !slices.Contains(got, 51) || !slices.Contains(got, 52) {
		t.Fatalf("new %v", got)
	}
}

func TestNodeThatIsNoAgentIsForgotten(t *testing.T) {
	f := newFake()
	f.add(60, 1, 100, "/b/node", "node", "server.js", "--invented-marker")
	w := New(f.reads())
	ch := tick(t, w, 0)
	tick(t, w, 1)
	if len(ch.New) != 0 || f.asked[60] != 1 {
		t.Fatalf("new %d, asked %d", len(ch.New), f.asked[60])
	}
	if n := w.nodes[60]; n.args != nil {
		t.Fatal("the arguments are kept")
	}
	var walk func(v reflect.Value, seen map[uintptr]bool)
	walk = func(v reflect.Value, seen map[uintptr]bool) {
		switch v.Kind() {
		case reflect.String:
			if strings.Contains(v.String(), "invented-marker") {
				t.Fatal("the arguments are somewhere in the watcher")
			}
		case reflect.Pointer:
			if !v.IsNil() && !seen[v.Pointer()] {
				seen[v.Pointer()] = true
				walk(v.Elem(), seen)
			}
		case reflect.Struct:
			for i := range v.NumField() {
				walk(v.Field(i), seen)
			}
		case reflect.Slice, reflect.Array:
			for i := range v.Len() {
				walk(v.Index(i), seen)
			}
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				walk(it.Value(), seen)
			}
		}
	}
	// Every field but the reads, which hold the invented Mac itself.
	v := reflect.ValueOf(w).Elem()
	for i := range v.NumField() {
		walk(v.Field(i), map[uintptr]bool{})
	}
}

func TestArgsAreMaskedBeforeTheCut(t *testing.T) {
	const s = "Zq8vT3nLw6Rk1Yp4Xc7B"
	for _, args := range [][]string{
		{"tool", "--token", s},
		{"tool", "--token=" + s},
		{"tool", "--password", s + " with spaces"},
		{"curl", "-H", "Authorization: Bearer " + s, "https://example.com/a"},
		{"env", "KEY=" + s, "cmd"},
		{"tool", "MYSQL_PWD=" + s},
		{"git", "clone", "https://user:" + s + "@example.com/r.git"},
		{"mysql", "-p", s},
		{"sh", "-c", "export API_TOKEN=" + s + "; run"},
	} {
		out, masked, _ := line(args, false)
		if !masked || strings.Contains(out, s[4:16]) {
			t.Errorf("%q came out as %q", args, out)
		}
	}
	if out, _, _ := line([]string{"curl", "-H", "Authorization: Bearer " + s, "https://example.com/a"}, false); !strings.HasSuffix(out, " https://example.com/a") {
		t.Errorf("too much is masked: %q", out)
	}
	for _, args := range [][]string{
		{"ls", "/private/var/folders/z4/2jjq_wbs5qjbxhz_gb2pd2040000gp/T/TestRealTree3764524177/001/claude"},
		{"ls", "-la", "/usr/local/bin"},
		{"go", "test", "-count=1", "./..."},
		{"sh", "-c", "echo 'a b'"},
	} {
		if out, masked, cut := line(args, false); masked || cut {
			t.Errorf("%q came out as %q", args, out)
		}
	}
	// A key that lies over the cut: every place of the cut within it.
	key := "ghp_" + "aB3dE5fG7hJ9kL1mN3pQ5rS7tU9vW1xY3zA5"
	for pad := maxLine - 60; pad < maxLine; pad++ {
		out, _, cut := line([]string{"echo", strings.Repeat("a ", pad/2) + strings.Repeat(" ", pad%2) + " " + key}, false)
		if strings.Contains(out, key[6:14]) || len(out) > maxLine || pad > maxLine-12 && !cut {
			t.Fatalf("pad %d: %q %v", pad, out[len(out)-60:], cut)
		}
	}
	// A password that is only known by what stands after it: cut before the
	// mask, its end is gone and nothing says that it was one.
	const password = "Hunter2invented"
	for pad := maxLine - 80; pad < maxLine; pad++ {
		url := "https://someone:" + password + "@example.com/"
		out, _, _ := line([]string{"echo", strings.Repeat("a ", pad/2) + strings.Repeat(" ", pad%2) + url}, false)
		if strings.Contains(out, password[:8]) {
			t.Fatalf("pad %d: %q", pad, out[len(out)-60:])
		}
	}
	if out, _, _ := line([]string{"a\x1b[31m\u202eb\nc", "it's"}, false); out != `'ab c' 'it'\''s'` {
		t.Errorf("got %q", out)
	}
	if out, _, _ := line([]string{"echo", strings.Repeat("é", 3*maxLine)}, false); len(out) > maxLine || !strings.HasSuffix(out, "é…") {
		t.Error("the cut is not on a rune")
	}
}

func TestConnsOfTheTreeOnly(t *testing.T) {
	f := newFake()
	f.add(10, 1, 100, "/b/claude", "claude")
	f.add(20, 1, 100, "/bin/other", "other")
	to := func(pid int, addr string, port uint16, state string) netmon.Conn {
		return netmon.Conn{PID: pid, Proto: "tcp", RemoteIP: netip.MustParseAddr(addr), RemotePort: port, State: state}
	}
	f.conns = []netmon.Conn{
		to(10, "203.0.113.5", 443, "established"), to(10, "127.0.0.1", 80, "established"),
		to(10, "::1", 80, "established"), to(10, "fe80::1", 80, "established"),
		to(10, "0.0.0.0", 0, "listen"), to(20, "203.0.113.9", 443, "established"),
	}
	w := New(f.reads())
	ch := tick(t, w, 0)
	if len(ch.New) != 1 || len(ch.New[0].Conns) != 1 || ch.New[0].Conns[0].Port != 443 || len(ch.Conns) != 0 {
		t.Fatalf("%+v", ch)
	}
	if ch = tick(t, w, 1); len(ch.Conns) != 0 {
		t.Fatal("a later sight is not a change")
	}
	got := w.Tree(w.live[0].Root)[0].Conns[0]
	if !got.First.Equal(at) || !got.Last.Equal(at.Add(2*time.Second)) {
		t.Fatalf("%+v", got)
	}
	for i := range maxConns + 5 {
		f.conns = append(f.conns, to(10, "198.51.100.1", uint16(1000+i), "established"))
	}
	ch = tick(t, w, 2)
	if len(ch.Conns) != 1 || len(ch.Conns[0].Conns) != maxConns || ch.Conns[0].MoreConns != 6 {
		t.Fatalf("%d %d", len(ch.Conns[0].Conns), ch.Conns[0].MoreConns)
	}
}

func TestLimitOfARoot(t *testing.T) {
	f := newFake()
	f.add(10, 1, 100, "/b/claude", "claude")
	for i := range maxPerRoot + 2 {
		f.rows = append(f.rows, procs.Row{PID: 100 + i, PPID: 10, Start: 200, Name: "x"})
	}
	w := New(f.reads())
	if ch := tick(t, w, 0); len(ch.New) != maxPerRoot || ch.LeftOut != 3 {
		t.Fatalf("%d, left out %d", len(ch.New), ch.LeftOut)
	}
	if ch := tick(t, w, 1); ch.LeftOut != 0 || len(ch.New) != 0 {
		t.Fatal("counted twice")
	}
}

func TestTickIsQuick(t *testing.T) {
	f := newFake()
	f.add(10, 1, 100, "/b/claude", "claude")
	for i := range 2000 {
		ppid := 1
		if i < 100 {
			ppid = 10
		}
		f.add(100+i, ppid, 200, fmt.Sprintf("/bin/p%d", i), "p")
	}
	w := New(f.reads())
	tick(t, w, 0)
	const times = 50
	begin := time.Now()
	for i := range times {
		tick(t, w, i+1)
	}
	each := time.Since(begin) / times
	t.Logf("2000 rows, 101 in a tree: %v a tick, the invented table included", each)
	if speedtest.Over(each, 50*time.Millisecond) && !raceOn {
		speedtest.Slow(t, "a tick takes %v", each)
	}
}

// TestRealTree runs an invented agent. The watcher is shown only processes that
// descend from this test, so that nothing of another program is read.
func TestRealTree(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(dir, "claude")
	if err := os.WriteFile(claude, bin, 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	cmd := exec.Command(claude, "--invented")
	cmd.Dir = dir
	cmd.Env = []string{helperEnv + "=1"}
	// A group of its own, so that all of it can be ended, also the orphan.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	})
	if _, err := io.ReadFull(out, make([]byte, len("ready\n"))); err != nil {
		t.Fatal(err)
	}

	ours := map[int]int64{}
	reads := Mac()
	reads.Table = func() ([]procs.Row, error) {
		all, err := procs.Table()
		var rows []procs.Row
		for grew := true; grew; {
			grew = false
			for _, r := range all {
				_, known := ours[r.PID]
				_, child := ours[r.PPID]
				if !known && (r.PID == cmd.Process.Pid || child) {
					ours[r.PID], grew = r.Start, true
				}
			}
		}
		for _, r := range all {
			if start, ok := ours[r.PID]; ok && start == r.Start {
				rows = append(rows, r)
			}
		}
		return rows, err
	}
	w := New(reads)
	var tree []Program
	var root string
	// The sleep can be seen between its fork and its exec, as a shell still.
	for i := 0; len(tree) != 3 || tree[2].Path != "/bin/sleep"; i++ {
		ch := tick(t, w, i)
		for _, p := range ch.New {
			root = p.Root
		}
		if tree = w.Tree(root); len(tree) != 3 || tree[2].Path != "/bin/sleep" {
			if i > 100 {
				t.Fatalf("tree %+v", tree)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if tree[0].Agent != claudeCode || tree[0].Path != claude || tree[0].Folder != dir ||
		!strings.HasSuffix(tree[0].Args, "/claude --invented") || tree[2].Path != "/bin/sleep" || tree[2].Args != "/bin/sleep 600" {
		t.Fatalf("%+v", tree)
	}
	begin := time.Now()
	for i := range 20 {
		tick(t, w, 200+i)
	}
	t.Logf("real tick with a tree of 3, the filter of the test included: %v", time.Since(begin)/20)

	syscall.Kill(tree[1].PID, syscall.SIGKILL) // the shell, this test's grandchild
	for i := 0; ; i++ {
		tick(t, w, 300+i)
		if got := w.Tree(root); len(got) == 2 {
			if got[1].PID != tree[2].PID {
				t.Fatalf("tree %+v", got)
			}
			return
		}
		if i > 100 {
			t.Fatal("the shell did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestArgumentsThatCannotBeReadAreAskedForAgain(t *testing.T) {
	f := newFake()
	f.add(100, 1, 1e9, "/usr/local/bin/node", "node", "/opt/homebrew/lib/node_modules/@anthropic-ai/claude-code/cli.js")
	reads := f.reads()
	args, fails, asked := reads.Args, 1, 0
	reads.Args = func(pid int, start int64) (procs.Program, error) {
		asked++
		if asked <= fails {
			return procs.Program{}, errors.New("not now")
		}
		return args(pid, start)
	}
	w := New(reads)
	for range 2 {
		if _, err := w.Tick(time.Unix(100, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.Agents()) != 1 {
		t.Fatalf("not found after %d asks", asked)
	}
	// At most five times for one that never answers.
	fails, asked = 100, 0
	w = New(reads)
	for range 10 {
		if _, err := w.Tick(time.Unix(100, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if asked != maxArgsTries {
		t.Fatalf("asked %d times", asked)
	}
}
