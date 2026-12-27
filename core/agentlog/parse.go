package agentlog

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

// record is what is read of one line of a Claude Code session file. Nothing
// else of the line is decoded.
type record struct {
	Type       string `json:"type"`
	Subtype    any    `json:"subtype"`
	SessionID  string `json:"sessionId"`
	Cwd        string `json:"cwd"`
	Version    string `json:"version"`
	Timestamp  string `json:"timestamp"`
	DenialKind any    `json:"toolDenialKind"`
	// The fields below are only looked at for entries. Their type is free, so
	// that an odd one does not make the line unreadable.
	UUID           any `json:"uuid"`
	Meta           any `json:"isMeta"`
	CompactSummary any `json:"isCompactSummary"`
	TranscriptOnly any `json:"isVisibleInTranscriptOnly"`
	Sidechain      any `json:"isSidechain"`
	SourceToolUse  any `json:"sourceToolUseID"`
	// ToolUseResult is looked at for its type only, which says that a file
	// was made new.
	ToolUseResult json.RawMessage `json:"toolUseResult"`
	Message       struct {
		Content json.RawMessage `json:"content"`
		ID      any             `json:"id"`
		Model   any             `json:"model"`
		Usage   json.RawMessage `json:"usage"`
	} `json:"message"`
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   any             `json:"is_error"`
	// Content is looked at for the fixed words of a refusal, and for the
	// entry of an output. It never goes into an Action.
	Content json.RawMessage `json:"content"`
	// Text, Thinking and Source are only for entries.
	Text     json.RawMessage `json:"text"`
	Thinking json.RawMessage `json:"thinking"`
	Source   json.RawMessage `json:"source"`
}

// event is a call, the result of one, or words, which have no call.
type event struct {
	call    string
	action  *Action // set for a call
	result  Result
	by      Refuser
	at      time.Time
	entries []Entry
	usage   *Usage // set for a call of the model
	aside   bool   // a call of a sidechain in the file of the session itself
	// compacted is the session whose context the line says was compacted.
	compacted string
	created   bool // the result says that the file was made new
}

// refuser says who a toolDenialKind names. An unknown one names nobody.
func refuser(kind string) Refuser {
	switch kind {
	case "user-rejected":
		return RefusedByPerson
	case "permission-rule", "automode-blocked":
		return RefusedByRule
	}
	return ""
}

// The fixed words with which Claude Code starts the result of a call that the
// person refused. They count only at the start of an error result: the output
// of a failed command starts with "Exit code", so it cannot pass for one.
var refusals = []string{
	"The user doesn't want to proceed with this tool use.",
	"The user doesn't want to take this action right now.",
}

func refused(content json.RawMessage) bool {
	var text string
	if json.Unmarshal(content, &text) != nil {
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(content, &parts) != nil || len(parts) == 0 {
			return false
		}
		text = parts[0].Text
	}
	for _, r := range refusals {
		if strings.HasPrefix(text, r) {
			return true
		}
	}
	return false
}

// goodID says whether an id from a file may be part of an Action ID.
func goodID(s string) bool {
	if s == "" || len(s) > maxID {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// source is what the path of a file says about its session.
type source struct {
	stem   string // the file name without .jsonl
	parent string // the session folder, for a helper agent
}

// parseLine gives the calls and results of one line, and how many parts of it
// could not be read. Lines of other types give nothing.
func parseLine(text []byte, src source, keep Keep) (events []event, unreadable int) {
	if len(bytes.TrimSpace(text)) == 0 {
		return nil, 0
	}
	var rec record
	if err := json.Unmarshal(text, &rec); err != nil {
		return nil, 1
	}
	// A sidechain line in the file of the session itself speaks of a helper.
	aside := rec.Sidechain == true && src.parent == ""
	if rec.Type == "system" && rec.Subtype == "compact_boundary" && !aside {
		session, _ := sessions(rec, src)
		return []event{{compacted: session}}, 0
	}
	if rec.Type != "assistant" && rec.Type != "user" {
		return nil, 0
	}
	at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
	if err != nil {
		at = time.Time{}
	}
	if rec.Type == "assistant" {
		events, unreadable = claudeUsage(rec, src, at)
		for i := range events {
			events[i].aside = aside
		}
	}
	// A content that is a string is the words of whoever asked.
	if len(rec.Message.Content) == 0 || rec.Message.Content[0] != '[' {
		if keep != Everything || rec.Type != "user" {
			return events, unreadable
		}
		return said(nil, rec, src, at, 0, EntryRequest, rec.Message.Content), 0
	}
	var raws []json.RawMessage
	if json.Unmarshal(rec.Message.Content, &raws) != nil {
		return events, unreadable + 1
	}
	if len(raws) > MaxBlocks {
		raws, unreadable = raws[:MaxBlocks], unreadable+1
	}
	for i, raw := range raws {
		var b block
		if json.Unmarshal(raw, &b) != nil {
			unreadable++
			continue
		}
		switch {
		case rec.Type == "assistant" && b.Type == "tool_use":
			if !goodID(b.ID) || b.Name == "" {
				unreadable++
				continue
			}
			a := newAction(rec, src, b)
			a.Start = at
			e := event{call: b.ID, action: &a}
			if keep == Everything {
				e.entries = callEntries(rec, src, b, a.ID, at)
			}
			events = append(events, e)
		case rec.Type == "user" && b.Type == "tool_result":
			if !goodID(b.ToolUseID) {
				unreadable++
				continue
			}
			res := ResultDone
			var by Refuser
			isError := b.IsError == true
			kind, _ := rec.DenialKind.(string)
			switch {
			case kind != "":
				res, by = ResultRefused, refuser(kind)
			case isError && refused(b.Content):
				res, by = ResultRefused, RefusedByPerson
			case isError:
				res = ResultFailed
			}
			e := event{call: b.ToolUseID, result: res, by: by, at: at}
			e.created = len(raws) == 1 && claudeCreated(rec.ToolUseResult)
			if keep == Everything {
				e.entries = outputEntries(rec, src, b, at)
			}
			events = append(events, e)
		case keep != Everything:
		case rec.Type == "assistant" && b.Type == "text":
			events = said(events, rec, src, at, i, EntryAnswer, b.Text)
		case rec.Type == "assistant" && b.Type == "thinking":
			events = said(events, rec, src, at, i, EntryThought, b.Thinking)
		case rec.Type == "user" && b.Type == "text":
			events = said(events, rec, src, at, i, EntryRequest, b.Text)
		case rec.Type == "user" && (b.Type == "image" || b.Type == "document"):
			line, _ := json.Marshal(partLine(b.Type, b.Source))
			events = said(events, rec, src, at, i, EntryRequest, line)
		}
	}
	return events, unreadable
}

// claudeCreated says whether the result of a Write is that of a new file.
func claudeCreated(raw json.RawMessage) bool {
	var r struct {
		Type any `json:"type"`
	}
	return json.Unmarshal(raw, &r) == nil && r.Type == "create"
}

// claudeUsage gives the call of the model an answer was, when it says what it
// took. Every line of one answer repeats it, under the id of the message. A
// "<synthetic>" one is the program's own words and no call.
func claudeUsage(rec record, src source, at time.Time) ([]event, int) {
	m := usageObject(rec.Message.Usage)
	model, _ := rec.Message.Model.(string)
	n, there, ok := numbers(m, maxTokens,
		"input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "output_tokens")
	id, _ := rec.Message.ID.(string)
	switch {
	case !there || model == "<synthetic>":
		return nil, 0
	case !ok || id == "":
		return nil, 1
	}
	u := claudeSession(rec, src).usage(id, rec.Message.Model)
	u.End = at // when the call began is not said
	u.Input, u.CacheRead, u.CacheWrite, u.Output = n[0], n[1], n[2], n[3]
	if parts, _ := m["cache_creation"].(map[string]any); parts != nil {
		if hour, _, ok := numbers(parts, maxTokens, "ephemeral_1h_input_tokens"); ok {
			u.CacheWriteHour = min(hour[0], u.CacheWrite)
		}
	}
	return []event{{usage: &u}}, 0
}

// sessions says which session a line belongs to, and which started it.
func sessions(rec record, src source) (session, parent string) {
	session = src.stem
	if src.parent != "" {
		parent = src.parent
		if goodID(rec.SessionID) {
			parent = rec.SessionID
		}
	} else if goodID(rec.SessionID) {
		session = rec.SessionID
	}
	return session, parent
}

// claudeSession is the session a line belongs to, with its version and project.
func claudeSession(rec record, src source) who {
	w := who{agent: claudeName, prefix: claudePrefix, version: name(rec.Version)}
	w.session, w.parent = sessions(rec, src)
	cwd, _, _ := uncut(rec.Cwd)
	w.folder = cwd
	w.project, w.projectMasked = masked(cwd, true, MaxTarget)
	return w
}

// input gives the strings of the input of a call, without their lengths.
func input(raw json.RawMessage) (map[string]any, func(string) string) {
	var in map[string]any
	_ = json.Unmarshal(raw, &in) // an input that is no object names nothing
	return in, func(k string) string {
		s, _ := in[k].(string)
		s, _, _ = uncut(s)
		return s
	}
}

func newAction(rec record, src source, b block) Action {
	a := claudeSession(rec, src).action(b.ID, b.Name, time.Time{})

	_, str := input(b.Input)
	kind := KindOther
	var target, detail string
	path := false
	switch b.Name {
	case "Bash":
		kind, target, detail = KindCommand, withoutHereDocs(str("command")), str("description")
	case "Read", "Write", "Edit", "NotebookEdit":
		kind = KindFileChange
		if b.Name == "Read" {
			kind = KindFileRead
		}
		target, path = str("file_path"), true
		if target == "" {
			target = str("notebook_path")
		}
	case "Grep", "Glob":
		kind, target = KindFileRead, str("pattern")
		if p := str("path"); p != "" {
			target += " in " + p
		}
	case "WebFetch":
		kind, target = KindWeb, str("url")
	case "WebSearch":
		kind, target = KindWeb, str("query")
	case "Agent", "Task":
		kind, target, detail = KindHelperAgent, str("subagent_type"), str("description")
	case "AskUserQuestion":
		kind = KindQuestion // the question is the model's words
	case "Skill":
		target = str("skill")
	default:
		if rest, ok := strings.CutPrefix(b.Name, "mcp__"); ok {
			if server, tool, ok := strings.Cut(rest, "__"); ok {
				kind, target = KindToolServer, server+"/"+tool
			}
		}
	}
	a.aim(kind, target, path, detail)
	switch b.Name {
	case "Bash":
		a.unjudged.texts = []string{str("command")}
	case "Grep":
		a.unjudged.texts = []string{str("path")}
	}
	return a
}
