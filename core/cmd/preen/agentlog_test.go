//go:build preentest

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/serve"
)

// No test opens the log of the real home: the run ends if one tries.
func init() {
	u, err := user.Current()
	if err != nil {
		panic(err)
	}
	real, inner := filepath.Clean(u.HomeDir), agentLogHome
	agentLogHome = func() (string, error) {
		home, err := inner()
		if strings.EqualFold(filepath.Clean(home), real) {
			panic("a test reached the agent log of the real home")
		}
		return home, err
	}
}

func alPut(t *testing.T, home, rel, text string) {
	t.Helper()
	p := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

const alSession = ".claude/projects/-p/s1.jsonl"

func alRec(typ string, at time.Time, content any) string {
	b, err := json.Marshal(map[string]any{"type": typ, "sessionId": "s1", "cwd": "/work/demo", "version": "2.0.0",
		"timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z"), "uuid": "u" + at.String(),
		"message": map[string]any{"role": typ, "content": content}})
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func alUse(id, command string, at time.Time) string {
	return alRec("assistant", at, []any{map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": command}}})
}

func alEnd(id string, failed bool, at time.Time) string {
	return alRec("user", at, []any{map[string]any{"type": "tool_result", "tool_use_id": id, "is_error": failed, "content": "out of " + id}})
}

// alHome is a fake home with one session of two commands, two hours ago.
func alHome(t *testing.T) (string, time.Time) {
	t.Helper()
	home := fakeHome(t)
	if got, _ := paths.Expand("~"); got != home {
		t.Fatalf("home %s", got)
	}
	at := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	// The session is of today also right after midnight.
	if y, m, d := time.Now().Date(); at.Before(time.Date(y, m, d, 0, 0, 0, 0, time.Local)) {
		at = time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	}
	alPut(t, home, alSession, alRec("user", at, "please run make")+
		alUse("c1", "make test", at.Add(time.Second))+alEnd("c1", false, at.Add(3*time.Second))+
		alUse("c2", "make lint", at.Add(4*time.Second))+alEnd("c2", true, at.Add(5*time.Second)))
	return home, at
}

func alRun(t *testing.T, o opts, code int, args ...string) result {
	t.Helper()
	r := runCmd(t, o, append([]string{"agents"}, args...)...)
	if r.code != code {
		t.Fatalf("%v: exit %d, want %d\n%s\n%s", args, r.code, code, r.stdout, r.err)
	}
	return r
}

func TestAgentLogCommandOffOnStatus(t *testing.T) {
	home, _ := alHome(t)
	for _, args := range [][]string{{"log"}, {"activity"}, {"log", "--follow"}} {
		r := alRun(t, opts{}, exitError, args...)
		if r.stdout != agentLogOffText+"\n" {
			t.Errorf("%v: %q", args, r.stdout)
		}
	}
	if exists(serve.AgentLogDir(home)) {
		t.Error("the folder was made while off")
	}
	if r := alRun(t, opts{}, exitOK, "log", "status"); !strings.Contains(r.stdout, "Agent log: off") {
		t.Error(r.stdout)
	}
	r := alRun(t, opts{}, exitOK, "log", "on")
	for _, word := range []string{"requests", "answers", "outputs", "changes", "masked", "30 days", "1 GB", "only on this Mac", "7 days", "is on"} {
		if !strings.Contains(strings.ReplaceAll(r.stdout, "\n", " "), word) {
			t.Errorf("on does not say %q: %s", word, r.stdout)
		}
	}
	alRun(t, opts{}, exitOK, "log")
	r = alRun(t, opts{}, exitOK, "log", "status")
	for _, word := range []string{"on, keeps everything", "Size:", "Claude Code: last action 2", "Codex: last action -"} {
		if !strings.Contains(r.stdout, word) {
			t.Errorf("status lacks %q: %s", word, r.stdout)
		}
	}
	alRun(t, opts{}, exitOK, "log", "off")
	alRun(t, opts{}, exitError, "log")
	alRun(t, opts{}, exitOK, "log", "on", "--actions-only")
	if r = alRun(t, opts{}, exitOK, "log", "status"); !strings.Contains(r.stdout, "keeps actions") {
		t.Error(r.stdout)
	}
	alRun(t, opts{root: true}, exitError, "log", "status")
}

func TestAgentLogCommandFlags(t *testing.T) {
	_, at := alHome(t)
	alRun(t, opts{}, exitOK, "log", "on")
	r := alRun(t, opts{}, exitOK, "log")
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "Claude Code  command  make test  done  2s") ||
		!strings.Contains(lines[1], "make lint  failed  1s") ||
		!strings.HasPrefix(lines[0], at.Add(time.Second).Local().Format("2006-01-02 15:04:05")) {
		t.Fatalf("newest last: %q", r.stdout)
	}
	today := at.Local().Format("2006-01-02")
	for _, c := range []struct {
		args string
		want int
	}{
		{"--agent claude-code", 2}, {"--agent CLAUDE-CODE", 2}, {"--agent=Claude_Code", -1}, {"--agent codex", 0},
		{"--session s1", 2}, {"--session s2", 0}, {"--project /work/demo", 2}, {"--project /work", 0},
		{"--kind command", 2}, {"--kind web", 0}, {"--result failed", 1}, {"--since 3h", 2}, {"--since 1h", 0},
		{"--since " + today, 2}, {"--search LINT", 1}, {"--search c1", 1}, {"--limit 1", 1},
		{"--limit 0", -1}, {"--kind x", -1}, {"--result x", -1}, {"--since x", -1}, {"--since -1h", -1},
	} {
		code := exitOK
		if c.want < 0 {
			code = exitUsage
		}
		r = alRun(t, opts{}, code, append([]string{"log", "--json"}, strings.Fields(c.args)...)...)
		if n := strings.Count(r.stdout, "\n"); c.want >= 0 && n != c.want {
			t.Errorf("%s: %d lines %s", c.args, n, r.stdout)
		}
	}
	r = alRun(t, opts{}, exitOK, "log", "--agent", "Claude Code", "--limit", "1")
	if !strings.Contains(r.stdout, "make lint") {
		t.Error("the limit keeps the newest:", r.stdout)
	}
	r = alRun(t, opts{}, exitUsage, "log", "--agent", "nobody")
	for _, word := range []string{"claude-code (Claude Code)", "codex", "copilot-cli", "gemini-cli", "opencode"} {
		if !strings.Contains(r.err, word) {
			t.Errorf("the known agents: %s", r.err)
		}
	}
	r = alRun(t, opts{}, exitOK, "log", "--full")
	if !strings.Contains(r.stdout, "out of c1") || strings.Contains(r.stdout, "please run make") {
		t.Error("full:", r.stdout)
	}
	r = alRun(t, opts{}, exitOK, "log", "--full", "--session", "s1")
	if i, j := strings.Index(r.stdout, "please run make"), strings.Index(r.stdout, "make test  done"); i < 0 || i > j {
		t.Error("the words of the session stand first:", r.stdout)
	}
	r = alRun(t, opts{}, exitOK, "log", "--full", "--json", "--limit", "1")
	var v map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil || v["target"] != "make lint" || len(v["entries"].([]any)) == 0 {
		t.Error("full JSON:", r.stdout, err)
	}
	r = alRun(t, opts{}, exitOK, "activity")
	if !strings.Contains(r.stdout, "Claude Code: ") || !strings.Contains(r.stdout, "0 open") || !strings.Contains(r.stdout, "last: ") {
		t.Error("activity:", r.stdout)
	}
	r = alRun(t, opts{}, exitOK, "activity", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil || v["agent"] != "Claude Code" || v["open"] == nil {
		t.Error("activity JSON:", r.stdout, err)
	}
}

func TestAgentLogCommandProgress(t *testing.T) {
	alHome(t)
	was := agentLogSlow
	t.Cleanup(func() { agentLogSlow = was })
	agentLogSlow = 0
	alRun(t, opts{}, exitOK, "log", "on")
	if r := alRun(t, opts{}, exitOK, "log"); !strings.Contains(r.err, "reading agent files:") || strings.Contains(r.stdout, "reading") {
		t.Error("progress goes to stderr:", r.err, r.stdout)
	}
}

func TestAgentLogCommandClear(t *testing.T) {
	alHome(t)
	alRun(t, opts{}, exitOK, "log", "on")
	alRun(t, opts{}, exitOK, "log")
	holds := func() bool { return strings.Contains(alRun(t, opts{}, exitOK, "log").stdout, "make lint") }
	// Without a terminal it refuses, also with a yes on stdin, and no flag stands for it.
	alRun(t, opts{stdin: "yes\n"}, exitUsage, "log", "clear")
	alRun(t, opts{}, exitUsage, "log", "clear", "--yes")
	if !holds() {
		t.Fatal("cleared without a terminal")
	}
	for _, answer := range []string{"\n", "y\n", "no\n"} {
		alRun(t, opts{terminal: true, stdin: answer}, exitDeclined, "log", "clear")
	}
	if !holds() {
		t.Fatal("cleared without the word yes")
	}
	alRun(t, opts{terminal: true, stdin: "yes\n"}, exitOK, "log", "clear")
	if holds() {
		t.Fatal("not cleared")
	}
}

// The record lies where an agent can change it: nothing in it may move the
// cursor or fake a line.
func TestAgentLogCommandControlCharacters(t *testing.T) {
	home, _ := alHome(t)
	alRun(t, opts{}, exitOK, "log", "on")
	alRun(t, opts{}, exitOK, "log")
	days, err := filepath.Glob(filepath.Join(serve.AgentLogDir(home), "20*.jsonl"))
	if err != nil || len(days) == 0 {
		t.Fatal(days, err)
	}
	evil := `\u001b[31m\u009b2J\u202e\nfake`
	for _, d := range days {
		b, err := os.ReadFile(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"make lint", "out of c2", "please run make", "Claude Code"} {
			to := word + evil
			if word == "Claude Code" {
				// The name is what a query matches: only the shown field changes.
				b = bytes.ReplaceAll(b, []byte(`"tool":"Bash"`), []byte(`"tool":"Bash`+evil+`"`))
				continue
			}
			b = bytes.ReplaceAll(b, []byte(word), []byte(to))
		}
		if err := os.WriteFile(d, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"log"}, {"log", "--full"}, {"log", "--full", "--session", "s1"},
		{"log", "--full", "--json"}, {"activity"}, {"activity", "--json"}} {
		r := alRun(t, opts{}, exitOK, args...)
		if !strings.Contains(r.stdout, "make lint") {
			t.Fatalf("%v: %q", args, r.stdout)
		}
		for _, bad := range []string{"\x1b", "\u009b", "\u202e"} {
			if strings.Contains(r.stdout, bad) {
				t.Errorf("%v: %q reaches the terminal", args, bad)
			}
		}
		for _, l := range strings.Split(r.stdout, "\n") {
			if strings.HasPrefix(l, "fake") {
				t.Errorf("%v: a line was broken: %q", args, r.stdout)
			}
		}
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestAgentLogCommandFollow(t *testing.T) {
	home, _ := alHome(t)
	was := agentLogEvery
	t.Cleanup(func() { agentLogEvery = was })
	agentLogEvery = 10 * time.Millisecond
	alRun(t, opts{}, exitOK, "log", "on")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, errb := &lockedBuffer{}, &lockedBuffer{}
	a := newApp(strings.NewReader(""), out, errb)
	a.ctx = ctx
	a.isTerminal = func(io.Reader) bool { return false }
	done := make(chan int, 1)
	go func() { done <- a.execute([]string{"agents", "log", "--follow", "--search", "vet"}) }()
	wait := func(word string) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !strings.Contains(out.String(), word); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %q in %q %q", word, out.String(), errb.String())
			}
		}
	}
	now := time.Now()
	// The filter holds for what comes: the first is not shown.
	alPut(t, home, alSession, alUse("n1", "go build", now)+alUse("n2", "go vet", now))
	wait("go vet  open")
	alPut(t, home, alSession, alEnd("n2", false, now.Add(time.Second)))
	wait("go vet  done")
	cancel()
	if code := <-done; code != exitOK {
		t.Fatal(code, errb.String())
	}
	if got := out.String(); strings.Contains(got, "go build") || strings.Count(got, "go vet") != 2 {
		t.Errorf("follow: %q", got)
	}
}

func TestAgentLogCommandLook(t *testing.T) {
	home, _ := alHome(t)
	// Added to the session of alHome, now, so that they count for today.
	at := time.Now().Truncate(time.Second)
	alPut(t, home, alSession, alUse("d1", "make test", at.Add(time.Second))+alEnd("d1", false, at.Add(2*time.Second))+
		alUse("d2", "sudo rm -rf ~", at.Add(3*time.Second))+alEnd("d2", true, at.Add(4*time.Second))+
		alUse("d3", "sudo ls", at.Add(5*time.Second)))
	alRun(t, opts{}, exitOK, "log", "on")
	out := alRun(t, opts{}, exitOK, "log", "--look").stdout
	for _, want := range []string{"!! ", "\n! ", "    Deletes a home folder.\n", "    Runs a command as the administrator with sudo.\n", "failed"} {
		if !strings.Contains("\n"+out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "make test") {
		t.Errorf("an unmarked action is shown:\n%s", out)
	}
	if out = alRun(t, opts{}, exitOK, "log", "--look", "--json").stdout; !strings.Contains(out, `"look":[{"rule":"big-delete","high":true,`) {
		t.Error(out)
	}
	if out = alRun(t, opts{}, exitOK, "activity", "--json").stdout; !strings.Contains(out, `"marked":2,"high":1`) {
		t.Error(out)
	}
}

func TestAgentLogCommandTokens(t *testing.T) {
	home, now := alHome(t)
	answer := func(session, id, model string) string {
		b, err := json.Marshal(map[string]any{"type": "assistant", "sessionId": session, "timestamp": now.UTC().Format(time.RFC3339),
			"message": map[string]any{"id": id, "model": model, "content": []any{},
				"usage": map[string]any{"input_tokens": 800_000, "output_tokens": 36_500}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	alRun(t, opts{}, 0, "log", "on")
	out := alRun(t, opts{}, 0, "activity").stdout
	if !strings.Contains(out, "no tokens recorded today") || strings.Contains(out, "0 tokens") {
		t.Fatal(out)
	}
	alPut(t, home, ".claude/projects/-p/s2.jsonl", answer("s2", "msg_1", "claude-sonnet-5-5"))
	out = alRun(t, opts{}, 0, "activity").stdout
	if !strings.Contains(out, "836.5K tokens today, $1.97 at API prices\n") {
		t.Fatal(out)
	}
	alPut(t, home, ".claude/projects/-p/s3.jsonl", answer("s3", "msg_2", "unlisted-model"))
	out = alRun(t, opts{}, 0, "activity").stdout
	if !strings.Contains(out, "1.7M tokens today, $1.97 at API prices (1 of 2 calls have no price)") {
		t.Fatal(out)
	}
	out = alRun(t, opts{}, 0, "activity", "--json").stdout
	for _, want := range []string{`"calls":2`, `"unpriced":1`, `"recorded":true`, `"tokens_since":`, `"model":"unlisted-model"`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in %s", want, out)
		}
	}
}

// With --json a program reads standard output, so the sentence that the log is
// off goes beside it.
func TestAgentLogOffKeepsJSONOutputClean(t *testing.T) {
	alHome(t)
	for _, args := range [][]string{{"log", "--json"}, {"activity", "--json"}} {
		if r := alRun(t, opts{}, exitError, args...); r.stdout != "" || !strings.Contains(r.err, agentLogOffText) {
			t.Errorf("%v: %q %q", args, r.stdout, r.err)
		}
	}
}
