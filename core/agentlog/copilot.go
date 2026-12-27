package agentlog

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

const (
	copilotName   = "Copilot CLI"
	copilotPrefix = "copilot-cli"
)

// copilot reads the session files of Copilot CLI:
// .copilot/session-state/<id>.jsonl and, in later versions,
// .copilot/session-state/<id>/events.jsonl.
type copilot struct{ files }

// NewCopilot returns the reader for Copilot CLI.
func NewCopilot() Reader { return &copilot{newFiles()} }

func (c *copilot) Agent() string { return copilotName }

func copilotSource(path string) (stem string, parts []string, err error) {
	p, ok := splitPath(path)
	if !ok || len(p) < 3 || len(p) > 4 || p[0] != ".copilot" || p[1] != "session-state" {
		return "", nil, ErrPath
	}
	if len(p) == 3 {
		if stem, ok = strings.CutSuffix(p[2], ".jsonl"); !ok {
			return "", nil, ErrPath
		}
	} else if stem = p[2]; p[3] != "events.jsonl" {
		return "", nil, ErrPath
	}
	if !goodID(stem) {
		return "", nil, ErrPath
	}
	return stem, p, nil
}

func (c *copilot) Discover(ctx context.Context, home string, since time.Time) (Found, error) {
	isSession := func(path string) bool { _, _, err := copilotSource(path); return err == nil }
	return discover(ctx, c.files, home, since, isSession, func(s *search, d *fsx.Dir) error {
		dot := s.enter(d, ".copilot", ".copilot")
		if dot == nil {
			return nil
		}
		defer dot.Close()
		const folder = ".copilot/session-state"
		state := s.enter(dot, "session-state", folder)
		if state == nil {
			return nil
		}
		defer state.Close()
		return s.each(state, folder, func(e fsx.Entry, path string, st *unix.Stat_t) {
			switch {
			case isDir(st):
				sub := s.enter(state, e.Name, path)
				if sub == nil {
					return
				}
				defer sub.Close()
				if _, events, err := sub.Lstat("events.jsonl"); err == nil {
					s.file(path+"/events.jsonl", &events)
				}
			case isLink(st):
				s.found.Unreadable = append(s.found.Unreadable, path)
			default:
				s.file(path, st)
			}
		})
	})
}

func (c *copilot) Read(ctx context.Context, home, path string, from Cursor, keep Keep) (Batch, error) {
	stem, parts, err := copilotSource(path)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	return c.follow(ctx, home, parts, from, keep, func(text []byte, state *Cursor) ([]event, int) {
		return copilotLine(text, stem, state, keep)
	})
}

type copilotRecord struct {
	Type      string          `json:"type"`
	ID        any             `json:"id"`
	Timestamp string          `json:"timestamp"`
	Data      json.RawMessage `json:"data"`
}

// copilotCall is a call as it starts, or as the model asks for it.
type copilotCall struct {
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Name       string `json:"name"`
	Arguments  any    `json:"arguments"`
	Server     any    `json:"mcpServerName"`
	ServerTool any    `json:"mcpToolName"`
}

type copilotData struct {
	copilotCall
	SessionID any   `json:"sessionId"`
	Version   any   `json:"copilotVersion"`
	Context   any   `json:"context"`
	Content   any   `json:"content"`
	Source    any   `json:"source"`
	Requests  []any `json:"toolRequests"`
	Success   any   `json:"success"`
	Result    any   `json:"result"`
	Error     any   `json:"error"`
}

func copilotLine(line []byte, stem string, state *Cursor, keep Keep) ([]event, int) {
	if len(strings.TrimSpace(string(line))) == 0 {
		return nil, 0
	}
	var rec copilotRecord
	if json.Unmarshal(line, &rec) != nil {
		return nil, 1
	}
	switch rec.Type {
	case "session.start", "user.message", "assistant.message", "tool.execution_start", "tool.execution_complete":
	default:
		return nil, 0
	}
	var d copilotData
	if json.Unmarshal(rec.Data, &d) != nil {
		return nil, 1
	}
	if rec.Type == "session.start" {
		if id, _ := d.SessionID.(string); goodID(id) && state.Session == "" {
			state.Session = id
		}
		v, _ := d.Version.(string)
		state.Version = name(v)
		around, _ := d.Context.(map[string]any)
		cwd, _ := around["cwd"].(string)
		state.setProject(cwd)
		return nil, 0
	}

	w := state.state(copilotName, copilotPrefix, stem)
	at := when(rec.Timestamp)
	id, _ := rec.ID.(string)
	said := func(events []event, kind EntryKind) []event {
		s, _ := d.Content.(string)
		if keep != Everything {
			return events
		}
		return w.words(events, kind, at, id, rec.Timestamp, 0, s, func(s string) Asker {
			if source, _ := d.Source.(string); source != "" && source != "user" || programStarts(s, programWords) {
				return ByProgram
			}
			return ByPerson
		})
	}
	switch rec.Type {
	case "user.message":
		return said(nil, EntryRequest), 0
	case "assistant.message":
		events, unreadable := said(nil, EntryAnswer), 0
		for _, v := range d.Requests[:min(len(d.Requests), MaxBlocks)] {
			var call copilotCall
			raw, err := json.Marshal(v)
			if err != nil || json.Unmarshal(raw, &call) != nil || !goodID(call.ToolCallID) || call.Name == "" {
				unreadable++
				continue
			}
			call.ToolName = call.Name
			events = append(events, w.copilotEvent(call, at, keep))
		}
		return events, unreadable
	case "tool.execution_start":
		if !goodID(d.ToolCallID) || d.ToolName == "" {
			return nil, 1
		}
		return []event{w.copilotEvent(d.copilotCall, at, keep)}, 0
	}
	if !goodID(d.ToolCallID) {
		return nil, 1
	}
	e := event{call: d.ToolCallID, result: ResultDone, at: at}
	failure, _ := d.Error.(map[string]any)
	if d.Success == false {
		switch code, _ := failure["code"].(string); code {
		case "rejected":
			e.result, e.by = ResultRefused, RefusedByPerson
		case "denied":
			e.result, e.by = ResultRefused, RefusedByRule
		default:
			e.result = ResultFailed
		}
	}
	if keep == Everything {
		var t texts
		result, _ := d.Result.(map[string]any)
		if s, n, cut := whole(result, "content"); s != "" {
			t.add(s, n, cut)
		}
		message, _ := d.Error.(string)
		if message == "" {
			message, _ = failure["message"].(string)
		}
		if s, n, cut := uncut(message); s != "" {
			t.add(s, n, cut)
		}
		e.entries = w.output(d.ToolCallID, at, &t, false)
	}
	return []event{e}, 0
}

func (w who) copilotEvent(call copilotCall, at time.Time, keep Keep) event {
	a := w.action(call.ToolCallID, call.ToolName, at)
	e := event{call: call.ToolCallID, action: &a}
	in, _ := call.Arguments.(map[string]any)
	free, isText := call.Arguments.(string)
	var length int64
	var cut bool
	if isText {
		in, length, cut = object(free)
	}
	server, _ := call.Server.(string)
	tool, _ := call.ServerTool.(string)
	change := func(removed, added string) {
		a.aim(KindFileChange, field(in, "path"), true, "")
		if keep == Everything {
			e.entries = []Entry{w.change(a.ID, ":change", at, field(in, "path"), in, removed, added)}
		}
	}
	switch n := call.ToolName; {
	case server != "" && tool != "":
		a.aim(KindToolServer, server+"/"+tool, false, "")
	case n == "bash" || n == "powershell":
		line, size, short := command(in["command"])
		e.entries = w.shellCall(&a, keep, line, max(size, length), short || cut, field(in, "description"))
	case n == "apply_patch":
		patch, size, short := uncut(free)
		if in != nil {
			patch, size, short = whole(in, "input")
		}
		e.entries = w.patchCall(&a, keep, patch, size, short)
	case n == "view" || n == "str_replace_editor" && field(in, "command") == "view":
		a.aim(KindFileRead, field(in, "path"), true, "")
	case n == "create" || n == "str_replace_editor" && field(in, "command") == "create":
		change("", "file_text")
		if a.Target != "" {
			a.Created = []string{a.Target}
		}
	case n == "edit" || n == "str_replace_editor":
		change("old_str", "new_str")
	case n == "grep" || n == "rg" || n == "glob":
		target := field(in, "pattern")
		if p := field(in, "path"); p != "" {
			target += " in " + p
		}
		a.aim(KindFileRead, target, false, "")
		a.unjudged.texts = []string{field(in, "path")}
	case n == "web_fetch":
		a.aim(KindWeb, field(in, "url"), false, "")
	case n == "web_search":
		a.aim(KindWeb, field(in, "query"), false, "")
	case n == "task":
		a.aim(KindHelperAgent, field(in, "agent_type"), false, field(in, "description"))
	case n == "ask_user":
		a.Kind = KindQuestion
	case n == "skill":
		a.aim(KindOther, field(in, "skill"), false, "")
	}
	return e
}
