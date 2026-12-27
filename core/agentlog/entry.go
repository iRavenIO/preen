package agentlog

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// EntryKind is what sort of entry it is.
type EntryKind string

// The kinds of entry.
const (
	EntryRequest EntryKind = "request"
	EntryAnswer  EntryKind = "answer"
	EntryThought EntryKind = "thought"
	EntryOutput  EntryKind = "output"
	EntryChange  EntryKind = "change"
	EntryCommand EntryKind = "command"
)

// Asker is who wrote a request.
type Asker string

// Who can ask: the person, the agent that started a helper, or the program of
// the agent itself.
const (
	ByPerson  Asker = "person"
	ByAgent   Asker = "agent"
	ByProgram Asker = "program"
)

// Entry is one part of the full record beside the actions. Its texts are
// masked, keep their line ends and tabs, and are free of other control and
// bidi characters.
type Entry struct {
	// ID is the same however often the file is read.
	ID            string    `json:"id"`
	Agent         string    `json:"agent"`
	Session       string    `json:"session"`
	ParentSession string    `json:"parent_session,omitempty"`
	Time          time.Time `json:"time,omitzero"`
	Kind          EntryKind `json:"kind"`
	// Action is the ID of the action it belongs to; empty for words.
	Action string `json:"action,omitempty"`
	// By is set for a request.
	By   Asker  `json:"by,omitempty"`
	Text string `json:"text,omitempty"`
	// Length is the bytes of the whole text, or of Removed and Added together,
	// as the file has them, before any cut.
	Length int64 `json:"length"`
	Cut    bool  `json:"cut,omitempty"`
	Masked bool  `json:"masked,omitempty"`
	// Path, Removed and Added are set for a change.
	Path    string `json:"path,omitempty"`
	Removed string `json:"removed,omitempty"`
	Added   string `json:"added,omitempty"`
}

// size is about what an entry holds in memory.
func (e Entry) size() int {
	return 256 + len(e.Text) + len(e.Path) + len(e.Removed) + len(e.Added)
}

// who is the session that actions and entries belong to.
type who struct {
	agent, prefix   string
	session, parent string
	version         string
	project         string // masked already
	folder          string // as the file has it, for the rules
	projectMasked   bool
}

func (w who) actionID(call string) string { return w.prefix + ":" + w.session + ":" + call }

// action is a call that is still open and has no target yet.
func (w who) action(call, tool string, at time.Time) Action {
	return Action{ID: w.actionID(call), Agent: w.agent, Version: w.version, Session: w.session,
		ParentSession: w.parent, Project: w.project, Masked: w.projectMasked, Tool: name(tool),
		Kind: KindOther, Start: at, Result: ResultOpen,
		unjudged: unjudged{folder: cmp.Or(w.folder, w.project)}}
}

// aim sets what an action was on. path says that the target is one.
func (a *Action) aim(kind Kind, target string, path bool, detail string) {
	var m1, m2 bool
	a.Kind = kind
	if path && (kind == KindFileRead || kind == KindFileChange) {
		a.unjudged.texts = []string{target}
	}
	a.Target, m1 = masked(target, path, MaxTarget)
	a.Detail, m2 = masked(detail, false, MaxDetail)
	a.Masked = a.Masked || m1 || m2
}

func (w who) entry(kind EntryKind, at time.Time) Entry {
	return Entry{Agent: w.agent, Session: w.session, ParentSession: w.parent, Kind: kind, Time: at}
}

// fill sets the text of an entry. length is that of the whole text.
func (e *Entry) fill(s string, length int64, cut bool) {
	e.Text, e.Cut, e.Masked = shown(s, cut)
	e.Length = length
}

// words adds the entry of a request, an answer or a thought: part i of a line.
// by is set for a request. id is that of the line; without a good one, the
// words and their time are it. A text that is empty gives nothing.
func (w who) words(events []event, kind EntryKind, at time.Time, id, stamp string, i int, raw string, by func(string) Asker) []event {
	s, length, cut := uncut(raw)
	if strings.TrimSpace(s) == "" {
		return events
	}
	e := w.entry(kind, at)
	if kind == EntryRequest {
		e.By = by(s)
	}
	if !goodID(id) {
		sum := sha256.Sum256([]byte(stamp + "\x00" + string(kind) + "\x00" + s))
		id = "h" + hex.EncodeToString(sum[:12])
	}
	e.ID = w.prefix + ":" + w.session + ":" + id + ":" + strconv.Itoa(i)
	e.fill(s, length, cut)
	return append(events, event{entries: []Entry{e}})
}

// whole gives one string of the input of a call with its whole length.
func whole(m map[string]any, k string) (string, int64, bool) {
	s, _ := m[k].(string)
	return uncut(s)
}

// commandEntry gives the whole command, only when the target of its action
// leaves something out or is cut.
func (w who) commandEntry(action string, at time.Time, command string, length int64, cut bool) []Entry {
	if !cut && withoutHereDocs(command) == command {
		if all, _ := masked(command, false, math.MaxInt); len(all) <= MaxTarget {
			return nil
		}
	}
	e := w.entry(EntryCommand, at)
	e.Action, e.ID = action, action+":command"
	e.fill(command, length, cut)
	return []Entry{e}
}

// change is what a file change put into one file and took out of it. removed
// and added are names in m.
func (w who) change(action, suffix string, at time.Time, path string, m map[string]any, removed, added string) Entry {
	e := w.entry(EntryChange, at)
	e.Action, e.ID = action, action+suffix
	var m1, m2, m3, c1, c2 bool
	e.Path, m1 = masked(path, true, MaxTarget)
	old, n1, cut1 := whole(m, removed)
	new, n2, cut2 := whole(m, added)
	e.Removed, c1, m2 = shown(old, cut1)
	e.Added, c2, m3 = shown(new, cut2)
	e.Length, e.Cut, e.Masked = n1+n2, c1 || c2, m1 || m2 || m3
	return e
}

// texts puts the parts of what a call gave back into one. Nothing is added
// after a part that the line reader cut, so that no text seems to follow it
// directly; its length is still counted.
type texts struct {
	all    strings.Builder
	parts  int
	length int64
	cut    bool
}

func (t *texts) add(s string, length int64, cut bool) {
	first := t.parts == 0
	t.parts++
	if !first {
		t.length++
	}
	t.length += length
	if t.cut {
		return
	}
	if !first {
		t.all.WriteByte('\n')
	}
	t.all.WriteString(s)
	t.cut = cut
}

// output is the entry of what a call gave back; dropped says that parts were
// left out.
func (w who) output(call string, at time.Time, t *texts, dropped bool) []Entry {
	if t.length == 0 {
		return nil
	}
	e := w.entry(EntryOutput, at)
	e.Action = w.actionID(call)
	e.ID = e.Action + ":output"
	e.fill(t.all.String(), t.length, t.cut)
	e.Cut = e.Cut || dropped
	return []Entry{e}
}

// The starts of the words that the program of the agent writes in the place of
// the person.
var programWords = []string{
	"<command-name>", "<command-message>", "<local-command-", "<bash-input>", "<bash-stdout>",
	"<system-reminder>", "<task-notification>", "[Request interrupted by user",
}

func asker(rec record, src source, text string) Asker {
	if rec.Meta == true || rec.CompactSummary == true || rec.TranscriptOnly == true || rec.SourceToolUse != nil {
		return ByProgram
	}
	for _, p := range programWords {
		if strings.HasPrefix(text, p) {
			return ByProgram
		}
	}
	if src.parent != "" || rec.Sidechain == true {
		return ByAgent
	}
	return ByPerson
}

// said adds the entry of a request, an answer or a thought: block i of a line.
// An empty one, and one that is no string, gives none.
func said(events []event, rec record, src source, at time.Time, i int, kind EntryKind, raw json.RawMessage) []event {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return events
	}
	// The line has its own ID.
	id, _ := rec.UUID.(string)
	return claudeSession(rec, src).words(events, kind, at, id, rec.Timestamp, i, s,
		func(s string) Asker { return asker(rec, src, s) })
}

// callEntries gives what a call holds beside its action: the changes of a file
// tool, and a command of which the target shows not all.
func callEntries(rec record, src source, b block, action string, at time.Time) []Entry {
	in, str := input(b.Input)
	w := claudeSession(rec, src)
	change := func(suffix string, m map[string]any, removed, added string) Entry {
		path := str("file_path")
		if path == "" {
			path = str("notebook_path")
		}
		return w.change(action, suffix, at, path, m, removed, added)
	}
	switch b.Name {
	case "Bash":
		command, length, cut := whole(in, "command")
		return w.commandEntry(action, at, command, length, cut)
	case "Write":
		return []Entry{change(":change", in, "", "content")}
	case "NotebookEdit":
		return []Entry{change(":change", in, "", "new_source")}
	case "Edit":
		edits, ok := in["edits"].([]any)
		if !ok {
			return []Entry{change(":change", in, "old_string", "new_string")}
		}
		var out []Entry
		for i, v := range edits[:min(len(edits), MaxBlocks)] {
			m, _ := v.(map[string]any)
			out = append(out, change(":change:"+strconv.Itoa(i), m, "old_string", "new_string"))
		}
		return out
	}
	return nil
}

// part is one part of the content of a result.
type part struct {
	Type   string          `json:"type"`
	Text   string          `json:"text"`
	Source json.RawMessage `json:"source"`
}

// partLine names a part that is not text. Its bytes are not kept.
func partLine(kind string, source json.RawMessage) string {
	what := "Other part"
	switch kind {
	case "image":
		what = "Picture"
	case "document":
		what = "Document"
	}
	var s struct {
		Type string `json:"type"`
		Data string `json:"data"`
	}
	if json.Unmarshal(source, &s) != nil || s.Data == "" {
		return what
	}
	kept, n, _ := uncut(s.Data)
	if s.Type == "base64" {
		n = n * 3 / 4
		if strings.HasSuffix(kept, "=") {
			n -= int64(len(kept) - len(strings.TrimRight(kept, "=")))
		}
	}
	return what + ", " + strconv.FormatInt(max((n+500)/1000, 1), 10) + " KB"
}

// outputEntries gives what a call gave back, as one text.
func outputEntries(rec record, src source, b block, at time.Time) []Entry {
	var parts []part
	var text string
	switch {
	case json.Unmarshal(b.Content, &text) == nil:
		parts = []part{{Type: "text", Text: text}}
	case json.Unmarshal(b.Content, &parts) != nil:
		return nil
	}
	dropped := len(parts) > MaxBlocks
	parts = parts[:min(len(parts), MaxBlocks)]
	var t texts
	for _, p := range parts {
		s, n, c := p.Text, int64(0), false
		if p.Type == "text" {
			s, n, c = uncut(s)
		} else {
			s = partLine(p.Type, p.Source)
			n = int64(len(s))
		}
		t.add(s, n, c)
	}
	return claudeSession(rec, src).output(b.ToolUseID, at, &t, dropped)
}
