package agentcheck

// The jobs that run by themselves: hooks and scheduled tasks of an agent,
// launchd jobs and the cron table. A planted job works every day, so a job
// that starts an agent or acts like an attack is listed. Preen cannot tell who
// set a job up, and reads only its command, never a script it starts.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"
)

// The kinds of a job.
const (
	JobHook    = "hook"
	JobTask    = "task"
	JobLaunchd = "launchd"
	JobCron    = "cron"
)

// jobKind is the kind a rule names to be applied to the command of a job.
const jobKind = "job"

const (
	maxJobsPerFile = 200

	whenUnknown = "at times Preen cannot read"
	whenInAgent = "on a schedule set in the agent"
)

// Job is one thing that runs by itself. Every string field but Path, SHA256
// and Key goes through redact (see seal) before it leaves the package.
type Job struct {
	Kind        string `json:"kind"`
	Agent       string `json:"agent,omitempty"`
	Path        string `json:"path,omitempty" redact:"no"` // the real path of the source file; empty for cron
	DisplayPath string `json:"displayPath,omitempty"`
	SHA256      string `json:"sha256,omitempty" redact:"no"` // of the source file; of the line for cron
	Key         string `json:"key,omitempty" redact:"no"`    // cron only: what a Keep names
	When        string `json:"when,omitempty"`
	Command     string `json:"command,omitempty"`
	StartsAgent bool   `json:"startsAgent,omitempty"`
	// StartsScript says that a script is started by its path. It is not read.
	StartsScript bool      `json:"startsScript,omitempty"`
	Kept         bool      `json:"kept,omitempty"`
	Unreadable   bool      `json:"unreadable,omitempty"`
	ErrorKind    string    `json:"errorKind,omitempty"`
	Findings     []Finding `json:"findings,omitempty"`
}

// seal is File.seal for a job.
func (j *Job) seal() {
	j.DisplayPath = Shown(redactPath(j.Path))
	j.Command = cutShown(redact(j.Command), maxCommandShown)
	for _, p := range []*string{&j.Kind, &j.Agent, &j.When, &j.ErrorKind} {
		*p = Shown(redact(*p))
	}
}

// jobCheck is what every job of one scan is judged with.
type jobCheck struct {
	rules []crule
	o     Options
	end   time.Time
}

func (c *jobCheck) stop(ctx context.Context) bool {
	return ctx.Err() != nil || c.o.now().After(c.end)
}

// fill judges the command of a job: what it starts, what the rules find, and
// the text that may be shown. line is the line of the command in its file.
// unsplit says that the command could not be split into its words, and cut
// that the time ran out before all of it was checked.
func (c *jobCheck) fill(ctx context.Context, j *Job, command string, line int) (unsplit, cut bool) {
	return c.fillIn(ctx, j, command, line, false)
}

// fillIn is fill for a job whose working folder may be temporary or hidden.
func (c *jobCheck) fillIn(ctx context.Context, j *Job, command string, line int, inDir bool) (unsplit, cut bool) {
	s := judgeIn(command, c.o.Home, c.o.Programs, inDir)
	j.StartsAgent = j.StartsAgent || s.agent != ""
	j.StartsScript = s.script
	if j.Agent == "" {
		j.Agent = s.agent
	}
	return s.unsplit, c.judge(ctx, j, command, docOpts{spans: commandSpans(command), inUnsafeDir: inDir}, line)
}

// judge applies the rules to the text of a job and sets what is shown of it.
// o.spans are the parts to mask beside the secrets known by their form.
func (c *jobCheck) judge(ctx context.Context, j *Job, command string, o docOpts, line int) (cut bool) {
	o.stop = func() bool { return c.stop(ctx) }
	spans := o.spans
	res := analyze(c.rules, jobKind, "", c.o.Home, command, o)
	for i := range res.findings {
		res.findings[i].Line = line
	}
	j.Findings = res.findings
	j.Command = shownCommand(command, spans)
	return res.cutShort
}

// shownCommand masks the secrets of a command, writes hidden characters as
// codes. seal cuts a long one afterwards.
func shownCommand(command string, spans [][2]int) string {
	all := mergeRanges(append(findSecrets(command), spans...))
	var out []byte
	pos := 0
	for _, s := range all {
		if s[0] < pos || s[1] > len(command) {
			continue
		}
		out = appendEscaped(out, command[pos:s[0]])
		out = appendEscaped(out, maskMark(command[s[0]:s[1]], runeCount(command[s[0]:s[1]])))
		pos = s[1]
	}
	out = appendEscaped(out, command[pos:])
	return string(out)
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var eventWords = map[string]string{
	"PreToolUse": "before a tool runs", "PostToolUse": "after a tool runs", "PostToolUseFailure": "after a tool fails",
	"UserPromptSubmit": "when you send a message", "SessionStart": "when a session starts", "SessionEnd": "when a session ends",
	"Stop": "when the agent ends its answer", "SubagentStart": "when a helper agent starts", "SubagentStop": "when a helper agent ends",
	"Notification": "when the agent sends a notice", "PreCompact": "before the conversation is made shorter",
	"PermissionRequest": "when the agent asks for permission",
	"BeforeTool":        "before a tool runs", "AfterTool": "after a tool runs", "BeforeAgent": "before the agent starts a task",
	"AfterAgent": "after the agent ends a task", "BeforeModel": "before the model is asked", "AfterModel": "after the model answers",
}

// jobLines are the lines of one judged job. A command that could not be split
// was not checked and gets a line that says so. The job itself stays beside it
// when it has findings, since a line that was not checked shows none.
func jobLines(j Job, unsplit, flagged, show bool) []Job {
	if !unsplit {
		if show {
			return []Job{j}
		}
		return nil
	}
	not := Job{Kind: j.Kind, Agent: j.Agent, Path: j.Path, SHA256: j.SHA256, When: j.When, Unreadable: true, ErrorKind: "parse"}
	if flagged {
		return []Job{j, not}
	}
	not.Key, not.Command, not.StartsAgent, not.Kept = j.Key, j.Command, j.StartsAgent, j.Kept
	return []Job{not}
}

// fileJobs makes the jobs of an agent file from the bytes the check read. cut
// is set when a job was left out or not checked to its end.
func (c *jobCheck) fileJobs(ctx context.Context, f File, base, text string) (jobs []Job, cut bool) {
	switch {
	case f.Kind == "task":
		j, short := c.task(ctx, text)
		jobs, cut = []Job{j}, short
	case f.Kind == "settings" && isJSONName(base):
		jobs, cut = c.hooks(ctx, text)
	}
	for i := range jobs {
		j := &jobs[i]
		j.Agent, j.Path, j.SHA256 = f.Agent, f.Path, f.SHA256
		if f.Ignored {
			j.Kept, j.Findings = true, nil
		}
	}
	return jobs, cut
}

// maxTwice bounds the commands made of one entry whose keys stand twice.
const maxTwice = 32

type hookRun struct {
	command string
	at      int
}

// hookCommands are the commands of a hook entry with their arguments, and where
// each stands in the file: every command key with every args key. cut is set
// when there are too many.
func hookCommands(n *node) (out []hookRun, cut bool) {
	argLists := n.all("args")
	for _, v := range n.all("command") {
		if v.kind != 's' && v.kind != 'a' {
			continue
		}
		lists := argLists
		if v.kind == 'a' || len(lists) == 0 {
			lists = []*node{nil}
		}
		for _, a := range lists {
			if len(out) == maxTwice {
				return out, true
			}
			command := v.s
			var args []string
			if v.kind == 'a' {
				for _, e := range v.arr {
					args = append(args, e.s)
				}
				command = quoteArgs(args)
			} else if a != nil && a.kind == 'a' {
				for _, e := range a.arr {
					args = append(args, e.s)
				}
				command += " " + quoteArgs(args)
			}
			out = append(out, hookRun{command, v.start})
		}
	}
	return out, false
}

func (c *jobCheck) hooks(ctx context.Context, text string) (out []Job, cut bool) {
	root, _, err := parseJSON(text, nil, func() bool { return c.stop(ctx) })
	if err != nil {
		if !strings.Contains(text, `"hooks"`) {
			return nil, false
		}
		return []Job{{Kind: JobHook, Unreadable: true, ErrorKind: "parse"}}, false
	}
	if root == nil || root.kind != 'o' {
		return nil, false
	}
	hooks := root.get("hooks")
	if hooks == nil || hooks.kind != 'o' {
		return nil, false
	}
	entries := 0
	lineOf := func(at int) int { return 1 + strings.Count(text[:at], "\n") }
	// full counts one more entry, unless the file has too many or the time ran out.
	full := func() bool {
		if entries >= maxJobsPerFile || c.stop(ctx) {
			cut = true
			return true
		}
		entries++
		return false
	}
	for i, event := range hooks.keys {
		when, ok := eventWords[event]
		if !ok {
			when = event
		}
		var walk func(n *node, depth int)
		walk = func(n *node, depth int) {
			if n == nil || n.kind != 'a' && n.kind != 'o' {
				return
			}
			if depth > 12 {
				cut = true
				return
			}
			if n.kind == 'a' {
				for _, e := range n.arr {
					walk(e, depth+1)
				}
				return
			}
			typ, _ := n.get("type").str()
			web := false
			for _, t := range n.all("type") {
				web = web || t.kind == 's' && t.s == "http"
			}
			address, hasURL := n.get("url").str()
			commands, many := hookCommands(n)
			cut = cut || many
			for _, h := range commands {
				if full() {
					break
				}
				j := Job{Kind: JobHook, When: when}
				unsplit, short := c.fill(ctx, &j, h.command, lineOf(h.at))
				cut = cut || short
				out = append(out, jobLines(j, unsplit, len(j.Findings) > 0, true)...)
			}
			// An entry of type http is listed with its address, with a command
			// or without: an address can send data away. It is no shell text.
			listOne := func(shown string, at int, web bool) {
				if full() {
					return
				}
				j := Job{Kind: JobHook, When: when}
				cut = c.judge(ctx, &j, shown, docOpts{hookAddress: web}, lineOf(at)) || cut
				out = append(out, j)
			}
			switch {
			case web:
				urls := n.all("url")
				if len(urls) == 0 {
					listOne("http ", n.start, true)
				}
				for _, u := range urls {
					listOne("http "+u.s, u.start, true)
				}
			case len(commands) == 0 && (typ != "" || hasURL):
				shown, at := typ, n.start
				if typ == "" {
					shown = "http " + address
					if u := n.get("url"); u != nil {
						at = u.start
					}
				}
				listOne(shown, at, false)
			}
			for k, key := range n.keys {
				if v := n.vals[k]; key != "command" || v.kind != 's' && v.kind != 'a' {
					walk(v, depth+1)
				}
			}
		}
		walk(hooks.vals[i], 0)
	}
	return out, cut
}

// frontMatter reads the simple "name: value" lines at the head of a Markdown
// file, with the line of each. A block value is its first line.
func frontMatter(text string) (map[string]string, map[string]int) {
	values, at := map[string]string{}, map[string]int{}
	lines := strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return values, at
	}
	for i := 1; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], "\r ")
		if l == "---" {
			break
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok || k == "" || strings.ContainsAny(k, " \t") {
			continue
		}
		k, v = strings.ToLower(k), strings.TrimSpace(v)
		line := i + 1
		if v == "" || v[0] == '|' || v[0] == '>' {
			v = ""
			for n := i + 1; n < len(lines); n++ {
				t := strings.TrimSpace(lines[n])
				if t == "" {
					continue
				}
				if lines[n][0] == ' ' || lines[n][0] == '\t' {
					v, line = t, n+1
				}
				break
			}
		}
		if len(v) > 1 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		values[k], at[k] = v, line
	}
	return values, at
}

func (c *jobCheck) task(ctx context.Context, text string) (j Job, cut bool) {
	values, at := frontMatter(text)
	j = Job{Kind: JobTask, When: whenInAgent, StartsAgent: true}
	for _, k := range []string{"schedule", "cron", "cronexpression"} {
		if v := values[k]; v != "" {
			j.When = cronWhen(v)
			break
		}
	}
	// The description is prose, not a shell command: it is judged as text.
	command, line := values["description"], at["description"]
	if command != "" {
		cut = c.judge(ctx, &j, command, docOpts{}, line)
	}
	return j, cut
}

func sortJobs(js []Job) {
	sort.SliceStable(js, func(i, j int) bool {
		if js[i].Kind != js[j].Kind {
			return js[i].Kind < js[j].Kind
		}
		return js[i].Path < js[j].Path
	})
}

// markInFile marks the findings of a job that the list of its file already
// holds and counts, for the same line and rule.
func markInFile(jobs []Job, f File) {
	for i := range jobs {
		for k := range jobs[i].Findings {
			fd := &jobs[i].Findings[k]
			for _, have := range f.Findings {
				if have.RuleID == fd.RuleID && have.Line == fd.Line {
					fd.InFile = true
					break
				}
			}
		}
	}
}

// listed says whether a launchd job or a cron line is worth a line.
func listed(j *Job) bool { return j.StartsAgent || len(j.Findings) > 0 }

// keep applies the Keep of a launchd job or a cron line.
func (c *jobCheck) keep(j *Job, name string) {
	if h, ok := c.o.Ignore[name]; ok && h == j.SHA256 {
		j.Kept, j.Findings = true, nil
	}
}
