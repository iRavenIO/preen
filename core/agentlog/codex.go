package agentlog

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

const (
	codexName   = "Codex"
	codexPrefix = "codex"
)

// codex reads the session files of Codex: .codex/sessions/<year>/<month>/<day>/
// rollout-*.jsonl and .codex/archived_sessions/rollout-*.jsonl. A file moves
// from the first to the second, so no ID comes from its path.
type codex struct{ files }

// NewCodex returns the reader for Codex.
func NewCodex() Reader { return &codex{newFiles()} }

func (c *codex) Agent() string { return codexName }

func codexSource(path string) (stem string, parts []string, err error) {
	p, ok := splitPath(path)
	if !ok || len(p) < 3 || p[0] != ".codex" ||
		!(len(p) == 6 && p[1] == "sessions" || len(p) == 3 && p[1] == "archived_sessions") {
		return "", nil, ErrPath
	}
	stem, ok = strings.CutSuffix(p[len(p)-1], ".jsonl")
	if !ok || !strings.HasPrefix(stem, "rollout-") || !goodID(stem) {
		return "", nil, ErrPath
	}
	return stem, p, nil
}

func (c *codex) Discover(ctx context.Context, home string, since time.Time) (Found, error) {
	isSession := func(path string) bool { _, _, err := codexSource(path); return err == nil }
	return discover(ctx, c.files, home, since, isSession, func(s *search, d *fsx.Dir) error {
		dot := s.enter(d, ".codex", ".codex")
		if dot == nil {
			return nil
		}
		defer dot.Close()
		for _, folder := range []struct {
			name  string
			depth int
		}{{"sessions", 3}, {"archived_sessions", 0}} {
			path := ".codex/" + folder.name
			sub := s.enter(dot, folder.name, path)
			if sub == nil {
				continue
			}
			err := s.tree(sub, path, folder.depth)
			sub.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// tree lists the session files that are depth folders below d.
func (s *search) tree(d *fsx.Dir, rel string, depth int) error {
	return s.each(d, rel, func(e fsx.Entry, path string, st *unix.Stat_t) {
		switch {
		case isDir(st) && depth > 0:
			if sub := s.enter(d, e.Name, path); sub != nil {
				defer sub.Close()
				_ = s.tree(sub, path, depth-1) // the context is asked again by each
			}
		case isDir(st):
		case isLink(st):
			s.found.Unreadable = append(s.found.Unreadable, path)
		case depth == 0:
			s.file(path, st)
		}
	})
}

func (c *codex) Read(ctx context.Context, home, path string, from Cursor, keep Keep) (Batch, error) {
	stem, parts, err := codexSource(path)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	return c.follow(ctx, home, parts, from, keep, func(text []byte, state *Cursor) ([]event, int) {
		return codexLine(text, stem, state, keep)
	})
}

type codexRecord struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// codexItem is what is read of a payload. encrypted_content has no field here,
// so it is never decoded.
type codexItem struct {
	Type      string          `json:"type"`
	ID        any             `json:"id"`
	SessionID any             `json:"session_id"`
	Cwd       any             `json:"cwd"`
	Version   any             `json:"cli_version"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Summary   json.RawMessage `json:"summary"`
	Name      string          `json:"name"`
	Namespace any             `json:"namespace"`
	Arguments any             `json:"arguments"`
	Input     any             `json:"input"`
	CallID    string          `json:"call_id"`
	Output    json.RawMessage `json:"output"`
	Status    any             `json:"status"`
	Action    map[string]any  `json:"action"`
	Model     any             `json:"model"`
}

type codexPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// The starts of the messages that Codex writes in the place of the person.
var codexProgramWords = []string{"<environment_context>", "<user_instructions>", "# AGENTS.md"}

func codexLine(line []byte, stem string, state *Cursor, keep Keep) ([]event, int) {
	if len(strings.TrimSpace(string(line))) == 0 {
		return nil, 0
	}
	var rec codexRecord
	if json.Unmarshal(line, &rec) != nil {
		return nil, 1
	}
	switch rec.Type {
	case "session_meta", "turn_context", "response_item":
	case "compacted":
		return codexCompacted(stem, state), 0
	case "event_msg":
		var p struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(rec.Payload, &p) == nil && p.Type == "context_compacted" {
			return codexCompacted(stem, state), 0
		}
		// The rest of it repeats the items in another form.
		return codexTokens(rec, stem, state)
	default:
		return nil, 0
	}
	var p codexItem
	if json.Unmarshal(rec.Payload, &p) != nil {
		return nil, 1
	}
	cwd, _ := p.Cwd.(string)
	switch rec.Type {
	case "session_meta":
		// A forked session repeats the line of the one it came from: the first
		// one names this file.
		if state.Session != "" {
			return nil, 0
		}
		for _, v := range []any{p.ID, p.SessionID} {
			if id, _ := v.(string); goodID(id) {
				state.Session = id
				break
			}
		}
		v, _ := p.Version.(string)
		state.Version = name(v)
		state.setProject(cwd)
		return nil, 0
	case "turn_context":
		state.setProject(cwd)
		if model, ok := p.Model.(string); ok {
			state.Model = who{}.usage("", model).Model
		}
		return nil, 0
	}

	w := state.state(codexName, codexPrefix, stem)
	at := when(rec.Timestamp)
	switch p.Type {
	case "message":
		if keep != Everything {
			return nil, 0
		}
		return w.codexMessage(p, at, rec.Timestamp)
	case "reasoning":
		if keep != Everything {
			return nil, 0
		}
		var parts []codexPart
		if len(p.Summary) > 0 && json.Unmarshal(p.Summary, &parts) != nil {
			return nil, 1
		}
		var events []event
		for i, part := range parts[:min(len(parts), MaxBlocks)] {
			events = w.words(events, EntryThought, at, "", rec.Timestamp, i, part.Text, nil)
		}
		return events, 0
	case "function_call", "custom_tool_call", "local_shell_call":
		if !goodID(p.CallID) || p.Name == "" && p.Type != "local_shell_call" {
			return nil, 1
		}
		a, entries := w.codexCall(p, at, keep)
		return []event{{call: p.CallID, action: &a, entries: entries}}, 0
	case "function_call_output", "custom_tool_call_output":
		if !goodID(p.CallID) {
			return nil, 1
		}
		e := event{call: p.CallID, at: at}
		var t texts
		var dropped bool
		e.result, dropped = codexOutput(p.Output, &t)
		if keep == Everything {
			e.entries = w.output(p.CallID, at, &t, dropped)
		}
		return []event{e}, 0
	case "web_search_call":
		// The search has no result line: it says itself how it ended.
		query := field(p.Action, "query", "url")
		call, _ := p.ID.(string)
		if !goodID(call) {
			call = hashID(rec.Timestamp, query)
		}
		a := w.action(call, "web_search", at)
		a.aim(KindWeb, query, false, "")
		events := []event{{call: call, action: &a}}
		switch s, _ := p.Status.(string); s {
		case "", "completed":
			events = append(events, event{call: call, result: ResultDone, at: at})
		case "failed":
			events = append(events, event{call: call, result: ResultFailed, at: at})
		}
		return events, 0
	}
	return nil, 0
}

// maxTotal is the most a running sum of a session can be.
const maxTotal = 1 << 50

// codexCompacted marks the next call of the session. Codex can say it twice.
func codexCompacted(stem string, state *Cursor) []event {
	return []event{{compacted: state.state(codexName, codexPrefix, stem).session}}
}

// codexTokens reads an event with the running sum of a session. A call is what
// the sum grew by, so an event written again counts nothing. A sum that got
// smaller starts anew, with the call the event names. The cached part is part of
// the input, and the reasoning part of the output.
func codexTokens(rec codexRecord, stem string, state *Cursor) ([]event, int) {
	var p struct {
		Type string `json:"type"`
		Info struct {
			Total  map[string]any `json:"total_token_usage"`
			Last   map[string]any `json:"last_token_usage"`
			Window any            `json:"model_context_window"`
		} `json:"info"`
	}
	if json.Unmarshal(rec.Payload, &p) != nil || p.Type != "token_count" {
		return nil, 0
	}
	n, there, ok := numbers(p.Info.Total, maxTotal, "input_tokens", "cached_input_tokens", "output_tokens", "total_tokens")
	if !there {
		return nil, 0 // info can be null
	}
	if !ok {
		return nil, 1
	}
	last := state.Total
	smaller := len(last) != len(n)
	for i := 0; !smaller && i < len(n); i++ {
		smaller = n[i] < last[i]
	}
	d := slices.Clone(n)
	if !smaller {
		for i := range d {
			d[i] -= last[i]
		}
	} else if one, there, ok := numbers(p.Info.Last, maxTokens, "input_tokens", "cached_input_tokens", "output_tokens", "total_tokens"); there && ok {
		// A resumed session can begin with the sum of the one before it.
		for i := range d {
			d[i] = min(d[i], one[i])
		}
	}
	state.Total = n
	input, cached, output := max(d[0]-d[1], 0), d[1], d[2]
	switch {
	case input == 0 && cached == 0 && output == 0:
		return nil, 0
	case input > maxTokens || cached > maxTokens || output > maxTokens:
		return nil, 1
	}
	u := state.state(codexName, codexPrefix, stem).usage(
		hashID(rec.Timestamp, fmt.Sprint(n)), state.Model)
	u.End = when(rec.Timestamp)
	u.Input, u.CacheRead, u.Output = input, cached, output
	if w, _, ok := numbers(map[string]any{"w": p.Info.Window}, maxTokens, "w"); ok {
		u.Window = w[0]
	}
	return []event{{usage: &u}}, 0
}

func (w who) codexMessage(p codexItem, at time.Time, stamp string) ([]event, int) {
	var parts []codexPart
	if json.Unmarshal(p.Content, &parts) != nil {
		return nil, 1
	}
	kind := EntryRequest
	switch p.Role {
	case "assistant":
		kind = EntryAnswer
	case "user", "developer":
	default:
		return nil, 0
	}
	by := func(s string) Asker {
		if p.Role == "developer" || programStarts(s, codexProgramWords) {
			return ByProgram
		}
		return ByPerson
	}
	id, _ := p.ID.(string)
	var events []event
	for i, part := range parts[:min(len(parts), MaxBlocks)] {
		s := part.Text
		if part.Type == "input_image" {
			s = "Picture"
		}
		events = w.words(events, kind, at, id, stamp, i, s, by)
	}
	return events, 0
}

var codexShells = map[string]bool{"shell": true, "shell_command": true, "exec_command": true,
	"local_shell": true, "container.exec": true}

func (w who) codexCall(p codexItem, at time.Time, keep Keep) (Action, []Entry) {
	tool := p.Name
	if p.Type == "local_shell_call" {
		tool = "local_shell"
	}
	a := w.action(p.CallID, tool, at)
	// The arguments are JSON in a string; the input of a custom tool is free text.
	args, _ := p.Arguments.(string)
	in, length, cut := object(args)
	free, _ := p.Input.(string)
	if p.Type == "local_shell_call" {
		in = p.Action
	}
	namespace, _ := p.Namespace.(string)
	rest, isMCP := strings.CutPrefix(p.Name, "mcp__")
	switch {
	case namespace != "":
		server := strings.TrimSuffix(strings.TrimPrefix(namespace, "mcp__"), "__")
		a.aim(KindToolServer, server+"/"+p.Name, false, "")
	case isMCP && strings.Contains(rest, "__"):
		server, t, _ := strings.Cut(rest, "__")
		a.aim(KindToolServer, server+"/"+t, false, "")
	case tool == "apply_patch":
		patch, n, c := uncut(free)
		if p.Type == "function_call" {
			patch, n, c = whole(in, "input")
			if patch == "" {
				patch, n, c = whole(in, "patch")
			}
			c = c || cut
		}
		return a, w.patchCall(&a, keep, patch, n, c)
	case codexShells[tool]:
		given := in["command"]
		if given == nil {
			given = in["cmd"]
		}
		if list, ok := given.([]any); ok && len(list) == 2 && list[0] == "apply_patch" {
			patch, _ := list[1].(string)
			patch, n, c := uncut(patch)
			return a, w.patchCall(&a, keep, patch, n, c || cut)
		}
		line, n, c := command(given)
		if cut {
			c, n = true, max(n, length)
		}
		detail := ""
		if dir := field(in, "workdir", "working_directory"); dir != "" {
			if shortDir, _ := masked(dir, true, MaxTarget); shortDir != w.project {
				detail = "in " + dir
			}
		}
		entries := w.shellCall(&a, keep, line, n, c, detail)
		a.unjudged.texts, a.unjudged.dir = []string{judged(given, line)}, field(in, "workdir", "working_directory")
		// A shell with its script is judged by the script.
		if l, ok := given.([]any); ok && len(l) == 3 {
			if flag, _ := l[1].(string); flag == "-c" || flag == "-lc" {
				a.unjudged.texts = []string{line}
			}
		}
		return a, entries
	case tool == "view_image":
		a.aim(KindFileRead, field(in, "path"), true, "")
	}
	return a, nil
}

// codexOutput reads what a call gave back. A call failed only when a field says
// so: success of the output object, or metadata.exit_code of the JSON that a
// command tool wraps its output in. Words are never read for it.
func codexOutput(raw json.RawMessage, t *texts) (Result, bool) {
	res := ResultDone
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var parts []codexPart
		if json.Unmarshal(raw, &parts) == nil {
			return res, addParts(t, parts)
		}
		var o struct {
			Content  json.RawMessage `json:"content"`
			Success  any             `json:"success"`
			Metadata map[string]any  `json:"metadata"`
			Output   any             `json:"output"`
		}
		if json.Unmarshal(raw, &o) != nil {
			return res, false
		}
		if o.Success == false || exitedBadly(o.Metadata) {
			res = ResultFailed
		}
		if json.Unmarshal(o.Content, &parts) == nil {
			return res, addParts(t, parts)
		}
		if json.Unmarshal(o.Content, &s) != nil {
			s, _ = o.Output.(string)
		}
	}
	if m, length, cut := object(s); m != nil {
		if out, ok := m["output"].(string); ok {
			if meta, _ := m["metadata"].(map[string]any); exitedBadly(meta) {
				res = ResultFailed
			}
			kept, n, short := uncut(out)
			if cut {
				n, short = length, true
			}
			t.add(kept, n, short)
			return res, false
		}
	}
	kept, n, cut := uncut(s)
	t.add(kept, n, cut)
	return res, false
}

func addParts(t *texts, parts []codexPart) (dropped bool) {
	for _, p := range parts[:min(len(parts), MaxBlocks)] {
		kept, n, cut := uncut(p.Text)
		if p.Type == "input_image" {
			kept, n = "Picture", int64(len("Picture"))
		}
		t.add(kept, n, cut)
	}
	return len(parts) > MaxBlocks
}

func exitedBadly(metadata map[string]any) bool {
	code, ok := metadata["exit_code"].(float64)
	return ok && code != 0
}
