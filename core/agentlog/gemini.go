package agentlog

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

const (
	geminiName   = "Gemini CLI"
	geminiPrefix = "gemini-cli"
	// maxRoot is the most read of the file that names the project folder.
	maxRoot = 4 << 10
)

// ErrHalfWritten says that a file which is written again as a whole was not
// complete. Nothing of it was taken: the next read takes it.
var ErrHalfWritten = errors.New("agentlog: the session file is not complete")

// gemini reads the session files of Gemini CLI:
// .gemini/tmp/<project>/chats/session-*.json, written again as a whole on each
// change, and session-*.jsonl.
type gemini struct{ files }

// NewGemini returns the reader for Gemini CLI.
func NewGemini() Reader { return &gemini{newFiles()} }

func (c *gemini) Agent() string { return geminiName }

func geminiSource(path string) (stem string, lines bool, parts []string, err error) {
	p, ok := splitPath(path)
	if !ok || len(p) != 5 || p[0] != ".gemini" || p[1] != "tmp" || p[3] != "chats" {
		return "", false, nil, ErrPath
	}
	stem, ok = strings.CutSuffix(p[4], ".json")
	if !ok {
		stem, lines = strings.CutSuffix(p[4], ".jsonl")
		ok = lines
	}
	if !ok || !strings.HasPrefix(stem, "session-") || !goodID(stem) {
		return "", false, nil, ErrPath
	}
	return stem, lines, p, nil
}

func (c *gemini) Discover(ctx context.Context, home string, since time.Time) (Found, error) {
	isSession := func(path string) bool { _, _, _, err := geminiSource(path); return err == nil }
	return discover(ctx, c.files, home, since, isSession, func(s *search, d *fsx.Dir) error {
		dot := s.enter(d, ".gemini", ".gemini")
		if dot == nil {
			return nil
		}
		defer dot.Close()
		tmp := s.enter(dot, "tmp", ".gemini/tmp")
		if tmp == nil {
			return nil
		}
		defer tmp.Close()
		return s.each(tmp, ".gemini/tmp", func(e fsx.Entry, path string, st *unix.Stat_t) {
			switch {
			case isDir(st):
				project := s.enter(tmp, e.Name, path)
				if project == nil {
					return
				}
				defer project.Close()
				chats := s.enter(project, "chats", path+"/chats")
				if chats == nil {
					return
				}
				defer chats.Close()
				_ = s.tree(chats, path+"/chats", 0)
			case isLink(st):
				s.found.Unreadable = append(s.found.Unreadable, path)
			}
		})
	})
}

// root is the project folder that .project_root names, empty without one. It is
// opened with the same care as a session file, and the folder it names is not.
func (c *gemini) root(home string, parts []string) string {
	f, _, err := c.open(home, []string{parts[0], parts[1], parts[2], ".project_root"})
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxRoot))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

type geminiMessage struct {
	ID        string          `json:"id"`
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Content   json.RawMessage `json:"content"`
	Thoughts  []struct {
		Subject     string `json:"subject"`
		Description string `json:"description"`
		Timestamp   string `json:"timestamp"`
	} `json:"thoughts"`
	ToolCalls []geminiCall    `json:"toolCalls"`
	Model     any             `json:"model"`
	Tokens    json.RawMessage `json:"tokens"`
}

type geminiCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Args      map[string]any  `json:"args"`
	Result    json.RawMessage `json:"result"`
	Status    string          `json:"status"`
	Timestamp string          `json:"timestamp"`
}

// given is what was returned of a file that repeats itself.
type given struct {
	list []Given
	has  map[uint64]bool
	mark int64
}

func newGiven(from Cursor) *given {
	g := &given{list: slices.Clone(from.Seen), has: map[uint64]bool{}, mark: from.Mark}
	for _, s := range g.list {
		g.has[s.Key] = true
	}
	return g
}

func givenKey(names ...string) uint64 {
	sum := sha256.Sum256([]byte(strings.Join(names, "\x00")))
	return binary.LittleEndian.Uint64(sum[:8])
}

// take says whether a part is new, and remembers it. When the oldest is
// forgotten, everything as old as it counts as given, so nothing comes twice.
func (g *given) take(key uint64, at time.Time) bool {
	var t int64
	if !at.IsZero() {
		t = at.UnixNano()
	}
	if g.has[key] || g.mark != 0 && t <= g.mark {
		return false
	}
	g.has[key] = true
	g.list = append(g.list, Given{Key: key, At: t})
	if len(g.list) > MaxSeen {
		delete(g.has, g.list[0].Key)
		g.mark = max(g.mark, g.list[0].At)
		g.list = g.list[1:]
	}
	return true
}

func (c *gemini) Read(ctx context.Context, home, path string, from Cursor, keep Keep) (Batch, error) {
	stem, lines, parts, err := geminiSource(path)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	f, st, err := c.open(home, parts)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	defer f.Close()
	dev, changed := uint64(uint32(st.Dev)), int64(st.Mtim.Sec)*1e9+int64(st.Mtim.Nsec)
	unchanged := from.Dev == dev && from.Ino == st.Ino && from.Size == st.Size && from.Changed == changed
	if unchanged && from.Offset >= st.Size && from.Within == 0 {
		return Batch{Cursor: from}, nil
	}
	start := from
	// A file of lines that only grew goes on where it stopped; a full batch
	// goes on in an unchanged file. Everything else is read from the start.
	if !unchanged && !(lines && from.Within == 0 && st.Size >= from.Size && same(f, &st, from)) {
		start.Offset, start.Within = 0, 0
	}
	start.Dev, start.Ino, start.Size, start.Changed = dev, st.Ino, st.Size, changed
	j := newJoin(ctx, start, home)
	state := &j.batch.Cursor
	state.setProject(c.root(home, parts))
	seen := newGiven(start)

	offset, within := start.Offset, start.Within
	full, values, broken := false, 0, false
	session := func(v []byte) {
		var h struct {
			SessionID string `json:"sessionId"`
		}
		if state.Session == "" && json.Unmarshal(v, &h) == nil && goodID(h.SessionID) {
			state.Session = h.SessionID
		}
	}
	// stop ends the taking when the batch is full. A file that is one value is
	// read to its end all the same, to know that it is complete.
	stop := func() bool {
		full = full || j.full()
		return full
	}
	s := &stream{lines: lines, head: session}
	s.c.lengths = keep == Everything
	s.message = func(item []byte, bad bool, after int64, list int) bool {
		if stop() {
			return !lines && start.Offset == 0
		}
		c.message(j, seen, item, bad, stem, keep)
		// The next read can go on here, inside the list.
		offset, within = after, list
		return true
	}
	s.value = func(v []byte, bad bool) bool {
		values++
		var h struct {
			Type string `json:"type"`
		}
		if bad || json.Unmarshal(v, &h) != nil {
			broken = true
			j.batch.Unreadable++
			return true
		}
		session(v)
		if lines && h.Type != "" {
			if stop() {
				return false
			}
			c.message(j, seen, v, false, stem, keep)
		}
		return true
	}
	s.end = func(after int64) {
		if !full {
			offset, within = after, 0
		}
	}
	if start.Within > 0 {
		s.inside(start.Within)
	}
	ran, whole, err := s.read(ctx, io.NewSectionReader(f, start.Offset, st.Size-start.Offset), start.Offset)
	if err != nil {
		if !lines {
			return Batch{Cursor: from}, err
		}
	} else if !lines && ran && (!whole || broken || values != 1 && start.Within == 0) {
		return Batch{Cursor: from}, ErrHalfWritten
	}
	if !lines && !full && err == nil {
		offset, within = st.Size, 0
	}
	state.Seen, state.Mark, state.Within = seen.list, seen.mark, within
	j.batch.More = full
	return j.result(offset), err
}

// message takes what is new of one message.
func (c *gemini) message(j *join, seen *given, raw []byte, bad bool, stem string, keep Keep) {
	var msg geminiMessage
	if bad || json.Unmarshal(raw, &msg) != nil {
		j.batch.Unreadable++
		return
	}
	switch msg.Type {
	case "user", "gemini":
	default:
		return // what the program says of itself, such as error and info
	}
	// The name that the first message got stays, so that no ID changes later.
	if j.batch.Cursor.Session == "" {
		j.batch.Cursor.Session = stem
	}
	w := j.batch.Cursor.state(geminiName, geminiPrefix, stem)
	at := when(msg.Timestamp)
	id := msg.ID
	if !goodID(id) {
		id = hashID(msg.Timestamp, msg.Type)
	}
	if msg.Type == "gemini" {
		geminiUsage(j, seen, w, msg, id, at)
	}
	if keep == Everything {
		kind := EntryRequest
		if msg.Type == "gemini" {
			kind = EntryAnswer
		}
		words := func(kind EntryKind, part string, i int, s string) {
			if kept, _, _ := uncut(s); strings.TrimSpace(kept) == "" || !seen.take(givenKey(w.session, part, id, strconv.Itoa(i)), at) {
				return
			}
			for _, e := range w.words(nil, kind, at, id+part, msg.Timestamp, i, s, geminiAsker) {
				j.add(e)
			}
		}
		for i, t := range msg.Thoughts[:min(len(msg.Thoughts), MaxBlocks)] {
			s := t.Description
			if t.Subject != "" {
				s = t.Subject + "\n" + t.Description
			}
			words(EntryThought, ".thought", i, s)
		}
		for i, s := range geminiContent(msg.Content) {
			words(kind, "", i, s)
		}
	}
	if len(msg.ToolCalls) > MaxBlocks {
		j.batch.Unreadable++
	}
	for _, call := range msg.ToolCalls[:min(len(msg.ToolCalls), MaxBlocks)] {
		if !goodID(call.ID) || call.Name == "" {
			j.batch.Unreadable++
			continue
		}
		// A call that was given comes again only while it is open, to be ended.
		open := j.openAt(call.ID) >= 0
		fresh := !open && seen.take(givenKey(w.session, "call", call.ID), at)
		if !open && !fresh {
			continue
		}
		if fresh {
			a, entries := w.geminiCall(call, at, keep)
			j.add(event{call: call.ID, action: &a, entries: entries})
		}
		e := event{call: call.ID, at: when(call.Timestamp)}
		switch call.Status {
		case "success":
			e.result = ResultDone
		case "error":
			e.result = ResultFailed
		case "cancelled":
			e.result, e.by = ResultRefused, RefusedByPerson
		default:
			continue
		}
		var t texts
		dropped := geminiResult(call.Result, &t)
		// The words with which Gemini CLI says that the file was not there.
		e.created = call.Name == "write_file" && strings.HasPrefix(t.all.String(), "Successfully created and wrote to new file")
		if keep == Everything {
			e.entries = w.output(call.ID, e.at, &t, dropped)
		}
		j.add(e)
	}
}

// geminiUsage takes what an answer took. The cached part is part of the input,
// and the thoughts are output.
func geminiUsage(j *join, seen *given, w who, msg geminiMessage, id string, at time.Time) {
	n, there, ok := numbers(usageObject(msg.Tokens), maxTokens, "input", "cached", "output", "thoughts")
	if !there {
		return
	}
	u := w.usage(id, msg.Model)
	u.End = at
	u.Input, u.CacheRead, u.Output = max(n[0]-n[1], 0), n[1], n[2]+n[3]
	// The file repeats itself: what was given comes again only when it changed.
	if !seen.take(givenKey(w.session, "usage", id, u.Model, fmt.Sprint(n, ok)), at) {
		return
	}
	if !ok {
		j.batch.Unreadable++
		return
	}
	j.use(u, false)
}

var geminiProgramWords = append([]string{"<session_context>", "<environment_context>"}, programWords...)

func geminiAsker(s string) Asker {
	if programStarts(s, geminiProgramWords) {
		return ByProgram
	}
	return ByPerson
}

// geminiContent gives the texts of a content: a string or a list of parts.
func geminiContent(raw json.RawMessage) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []string{s}
	}
	var parts []struct {
		Text   string `json:"text"`
		Inline any    `json:"inlineData"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var out []string
	for _, p := range parts[:min(len(parts), MaxBlocks)] {
		if p.Inline != nil {
			p.Text = "Other part"
		}
		out = append(out, p.Text)
	}
	return out
}

// geminiResult puts together the texts of what a call gave back.
func geminiResult(raw json.RawMessage, t *texts) (dropped bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if kept, n, cut := uncut(s); kept != "" {
			t.add(kept, n, cut)
		}
		return false
	}
	var parts []struct {
		Text     string `json:"text"`
		Response struct {
			Response map[string]any `json:"response"`
		} `json:"functionResponse"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return false
	}
	for _, p := range parts[:min(len(parts), MaxBlocks)] {
		for _, v := range []string{p.Text, rawField(p.Response.Response, "output"), rawField(p.Response.Response, "error")} {
			if kept, n, cut := uncut(v); kept != "" {
				t.add(kept, n, cut)
			}
		}
	}
	return len(parts) > MaxBlocks
}

// rawField is a string of an object as the line reader left it.
func rawField(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

var address = regexp.MustCompile(`https?://[^\s"'<>]+`)

func (w who) geminiCall(call geminiCall, at time.Time, keep Keep) (Action, []Entry) {
	a := w.action(call.ID, call.Name, at)
	in := call.Args
	path := field(in, "absolute_path", "file_path", "dir_path", "path")
	change := func(removed, added string) []Entry {
		a.aim(KindFileChange, path, true, "")
		if keep != Everything {
			return nil
		}
		return []Entry{w.change(a.ID, ":change", at, path, in, removed, added)}
	}
	switch call.Name {
	case "run_shell_command":
		line, n, cut := command(in["command"])
		return a, w.shellCall(&a, keep, line, n, cut, field(in, "description"))
	case "read_file", "list_directory":
		a.aim(KindFileRead, path, true, "")
	case "read_many_files":
		list, _ := in["paths"].([]any)
		var all []string
		for _, v := range list[:min(len(list), MaxBlocks)] {
			s, _ := v.(string)
			s, _, _ = uncut(s)
			all = append(all, s)
		}
		if len(all) > 0 {
			path = strings.Join(all, ", ")
		}
		a.aim(KindFileRead, path, true, "")
		a.unjudged.texts = all
	case "search_file_content", "grep_search", "glob":
		target := field(in, "pattern")
		if path != "" {
			target += " in " + path
		}
		a.aim(KindFileRead, target, false, "")
		if call.Name != "glob" {
			a.unjudged.texts = []string{field(in, "absolute_path", "file_path", "dir_path", "path")}
		}
	case "write_file":
		return a, change("", "content")
	case "replace":
		return a, change("old_string", "new_string")
	case "google_web_search":
		a.aim(KindWeb, field(in, "query"), false, "")
	case "web_fetch":
		// The prompt is the model's words; only its addresses are the target.
		target := field(in, "url")
		if target == "" {
			target = strings.Join(address.FindAllString(field(in, "prompt"), MaxBlocks), " ")
		}
		a.aim(KindWeb, target, false, "")
	default:
		server, tool, ok := strings.Cut(strings.TrimPrefix(call.Name, "mcp__"), "__")
		if !ok {
			if rest, mcp := strings.CutPrefix(call.Name, "mcp_"); mcp {
				server, tool, ok = strings.Cut(rest, "_")
			}
		}
		if ok {
			a.aim(KindToolServer, server+"/"+tool, false, "")
		}
	}
	return a, nil
}
