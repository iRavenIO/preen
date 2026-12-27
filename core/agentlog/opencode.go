package agentlog

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	opencodeName   = "opencode"
	opencodePrefix = "opencode"
	// opencodeDB is the database below the home folder. The path of a session
	// is this, "#" and the session.
	opencodeDB = ".local/share/opencode/opencode.db"
	// readTime is about how long one read transaction is held.
	readTime = 150 * time.Millisecond

	// The two sets of tables a session can be read from, in Cursor.Within.
	fromOld = 1
	fromNew = 2
)

// opencode reads the database of opencode. It is live: every read is a short
// transaction of a connection that cannot write.
type opencode struct{ files }

// NewOpencode returns the reader for opencode.
func NewOpencode() Reader { return &opencode{newFiles()} }

func (c *opencode) Agent() string { return opencodeName }

func opencodeSource(path string) (session string, err error) {
	id, ok := strings.CutPrefix(path, opencodeDB+"#")
	if !ok || !goodID(id) {
		return "", ErrPath
	}
	return id, nil
}

// look checks that the database is reached through no link, and that it and
// what stands beside it are plain files of the person. It opens none of them:
// closing a second descriptor would drop the locks SQLite holds.
func (c *opencode) look(home string) (path string, st unix.Stat_t, err error) {
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", st, err
	}
	d, err := openHome(resolved)
	if err != nil {
		return "", st, err
	}
	defer func() { d.Close() }()
	parts := strings.Split(opencodeDB, "/")
	for _, name := range parts[:len(parts)-1] {
		_, s, err := d.Lstat(name)
		if err != nil {
			return "", st, err
		}
		if !isDir(&s) {
			return "", st, ErrNotPlain
		}
		next, err := d.OpenDir(name)
		if err != nil {
			return "", st, ErrNotPlain
		}
		d.Close()
		d = next
	}
	last := parts[len(parts)-1]
	if _, st, err = d.Lstat(last); err != nil {
		return "", st, err
	}
	if !c.plainFile(&st) {
		return "", st, ErrNotPlain
	}
	for _, tail := range []string{"-wal", "-shm", "-journal"} {
		_, s, err := d.Lstat(last + tail)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", st, err
		}
		if !c.plainFile(&s) {
			return "", st, ErrNotPlain
		}
	}
	return filepath.Join(resolved, opencodeDB), st, nil
}

// schema says which sets of tables the database has.
type schema struct{ old, new bool }

// database is one open database, looked at before and after the open.
func (c *opencode) database(home string) (*sqlDB, unix.Stat_t, error) {
	path, before, err := c.look(home)
	if err != nil {
		return nil, before, err
	}
	d, err := openSQL(path)
	if err != nil {
		return nil, before, err
	}
	_, after, err := c.look(home)
	if err == nil && (before.Dev != after.Dev || before.Ino != after.Ino || d.moved()) {
		err = ErrNotPlain
	}
	if err != nil {
		d.close()
		return nil, before, err
	}
	return d, before, nil
}

// tables checks the columns that are read. A set of which a part is there
// must be there whole.
func (d *sqlDB) tables() (schema, error) {
	// has says whether the table is there, and whether it has the columns.
	has := func(id stmtID, want ...string) (there, all bool, err error) {
		var cols []string
		err = d.run(id, func(v []column) { cols = append(cols, v[1].Text) })
		all = !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(cols, w) })
		return len(cols) > 0, all, err
	}
	type table struct{ there, all bool }
	var t [5]table
	for i, q := range []struct {
		id   stmtID
		want []string
	}{
		{stmtColumnsSessionNew, []string{"id", "parent_id", "directory", "version", "time_updated"}},
		{stmtColumnsMessageNew, []string{"id", "session_id", "type", "time_created", "data"}},
		{stmtColumnsSessionOld, []string{"id", "parent_id", "directory", "version", "time_updated"}},
		{stmtColumnsMessageOld, []string{"id", "data"}},
		{stmtColumnsPart, []string{"id", "message_id", "session_id", "time_created", "data"}},
	} {
		there, all, err := has(q.id, q.want...)
		if err != nil {
			return schema{}, err
		}
		t[i] = table{there, all}
	}
	var s schema
	if t[0].there || t[1].there {
		if !t[0].all || !t[1].all {
			return s, ErrSchema
		}
		s.new = true
	}
	if t[3].there || t[4].there {
		if !t[2].all || !t[3].all || !t[4].all {
			return s, ErrSchema
		}
		s.old = true
	}
	if !s.old && !s.new {
		return s, ErrSchema
	}
	return s, nil
}

func (c *opencode) Discover(ctx context.Context, home string, since time.Time) (Found, error) {
	d, _, err := c.database(home)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Found{}, ctx.Err()
	case errors.Is(err, ErrNotPlain):
		return Found{Unreadable: []string{opencodeDB}}, ctx.Err()
	case err != nil:
		return Found{}, err
	}
	defer d.close()
	s, err := d.tables()
	if err != nil {
		return Found{}, err
	}
	from := int64(0)
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	changed := map[string]int64{}
	for _, q := range []struct {
		id stmtID
		in bool
	}{{stmtChangedNew, s.new}, {stmtChangedOld, s.old}} {
		if !q.in {
			continue
		}
		if err := ctx.Err(); err != nil {
			return Found{}, err
		}
		err := d.run(q.id, func(v []column) {
			if goodID(v[0].Text) {
				changed[v[0].Text] = max(changed[v[0].Text], v[1].Int)
			}
		}, from)
		if err != nil {
			return Found{}, err
		}
	}
	var found Found
	for id, at := range changed {
		found.Files = append(found.Files, File{Path: opencodeDB + "#" + id, ModTime: time.UnixMilli(at)})
	}
	slices.SortFunc(found.Files, func(a, b File) int {
		if n := b.ModTime.Compare(a.ModTime); n != 0 {
			return n
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(found.Files) > MaxFiles {
		found.Files, found.Cut = found.Files[:MaxFiles], true
	}
	return found, ctx.Err()
}

func (c *opencode) Read(ctx context.Context, home, path string, from Cursor, keep Keep) (Batch, error) {
	id, err := opencodeSource(path)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	d, st, err := c.database(home)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	defer d.close()
	if err := d.run(stmtBegin, nil); err != nil {
		return Batch{Cursor: from}, err
	}
	// Closing ends the transaction too, when something fails before this.
	defer func() { _ = d.run(stmtCommit, nil) }()
	b, err := c.read(ctx, d, home, st, id, from, keep)
	if err != nil && ctx.Err() == nil {
		return Batch{Cursor: from}, err // nothing of a failed read is given
	}
	return b, err
}

// reading is one Read of one session.
type reading struct {
	d    *sqlDB
	w    who
	keep Keep
	j    *join

	// helper says that another session started this one.
	helper bool
	seen   map[uint64]int64
	// floor is where the next read starts: the time of the first message that
	// is not complete, else of the last one. held says that it was found.
	floor int64
	held  bool
	// mark is the time up to which the other set of tables was given.
	mark int64
}

func (c *opencode) read(ctx context.Context, d *sqlDB, home string, st unix.Stat_t, id string, from Cursor, keep Keep) (Batch, error) {
	s, err := d.tables()
	if err != nil {
		return Batch{Cursor: from}, err
	}
	in := 0
	if s.new {
		if err := d.run(stmtHasNew, func([]column) { in = fromNew }, id); err != nil {
			return Batch{Cursor: from}, err
		}
	}
	if in == 0 && s.old {
		in = fromOld
	}
	dev, ino := uint64(uint32(st.Dev)), st.Ino
	if from.Dev != dev || from.Ino != ino {
		from = Cursor{Dev: dev, Ino: ino}
	}
	r := &reading{d: d, keep: keep, w: who{agent: opencodeName, prefix: opencodePrefix, session: id}}
	known := false
	session := func(q stmtID) error {
		return d.run(q, func(v []column) {
			known = true
			if p := v[0].Text; goodID(p) {
				r.w.parent, r.helper = p, true
			}
			r.w.project, r.w.projectMasked = masked(v[1].Text, true, MaxTarget)
			r.w.folder, _, _ = uncut(v[1].Text)
			r.w.version = name(v[2].Text)
		}, id)
	}
	switch in {
	case fromNew:
		err = session(stmtSessionNew)
	case fromOld:
		err = session(stmtSessionOld)
	}
	if err != nil || !known {
		return Batch{Cursor: from}, err // gone: what was given stays
	}
	// A session that moved to the new tables is read there from the start, and
	// what was given from the old ones is not given again.
	if from.Within != 0 && from.Within != in {
		from.Offset, from.Seen = 0, nil
	} else if from.Within == 0 {
		from.Mark = 0
	}
	from.Within = in
	from.Session, from.Version, from.Project, from.ProjectMasked = id, r.w.version, r.w.project, r.w.projectMasked
	r.j = newJoin(ctx, from, home)
	r.floor = from.Offset
	if in == fromNew {
		r.mark = from.Mark
	}
	r.seen = make(map[uint64]int64, len(from.Seen))
	for _, g := range from.Seen {
		r.seen[g.Key] = g.At
	}
	if in == fromNew {
		err = r.messages(ctx, id)
	} else {
		err = r.parts(ctx, id)
	}
	b := r.j.result(r.floor)
	b.Cursor.Seen = nil
	for k, at := range r.seen {
		if at >= r.floor {
			b.Cursor.Seen = append(b.Cursor.Seen, Given{Key: k, At: at})
		}
	}
	slices.SortFunc(b.Cursor.Seen, func(a, b Given) int {
		if a.At != b.At {
			return int(min(max(a.At-b.At, -1), 1))
		}
		return int(min(max(int64(a.Key>>1)-int64(b.Key>>1), -1), 1))
	})
	if n := len(b.Cursor.Seen); n > MaxSeen {
		b.Cursor.Seen = b.Cursor.Seen[n-MaxSeen:]
	}
	return b, err
}

// row is one row of a list of messages or parts.
type row struct {
	rowid     int64
	id, extra string // extra is the type of a message, the message of a part
	at        int64
}

// each walks the rows of a list statement until the batch is full, or the
// transaction was held long enough and something came of it.
func (r *reading) each(ctx context.Context, q stmtID, session string, do func(row) error) error {
	start, began := time.Now(), r.floor
	at, after := r.floor, ""
	for {
		var page []row
		err := r.d.run(q, func(v []column) {
			page = append(page, row{v[0].Int, v[1].Text, v[2].Text, v[3].Int})
		}, session, at, after)
		if err != nil {
			return err
		}
		for _, m := range page {
			if err := ctx.Err(); err != nil {
				return err
			}
			moved := r.floor != began || len(r.j.added)+len(r.j.updates)+len(r.j.entries) > 0
			if r.j.full() || moved && time.Since(start) > readTime {
				r.j.batch.More = true
				return nil
			}
			if len(m.id) > 1024 {
				return ErrSchema
			}
			if err := do(m); err != nil {
				return err
			}
			at, after = m.at, m.id
		}
		if len(page) < 64 {
			return nil
		}
	}
}

// passed moves the floor over one message.
func (r *reading) passed(at int64, complete bool) {
	if !r.held {
		r.floor, r.held = at, !complete
	}
}

func seenKey(kind, id string) uint64 {
	sum := sha256.Sum256([]byte(kind + "\x00" + id))
	return binary.LittleEndian.Uint64(sum[:8])
}

// first says whether this was not given before, and notes it.
func (r *reading) first(kind, id string, at int64) bool {
	k := seenKey(kind, id)
	if _, ok := r.seen[k]; ok {
		return false
	}
	r.seen[k] = at
	return true
}

// give passes on what of the events of one message is new. The words of a
// message that is not complete still grow, so they wait.
func (r *reading) give(events []event, at int64, complete bool) {
	for _, e := range events {
		// Of a message the other tables held, only the end of an open call counts.
		if r.mark > 0 && at <= r.mark && (e.call == "" || e.action != nil || r.j.openAt(e.call) < 0) {
			continue
		}
		switch {
		case e.call == "":
			if !complete {
				continue
			}
			e.entries = slices.DeleteFunc(e.entries, func(x Entry) bool { return !r.first("e", x.ID, at) })
		case e.action != nil:
			if !r.first("a", e.call, at) {
				continue
			}
		default:
			if !r.first("r", e.call, at) {
				continue
			}
		}
		r.j.add(e)
	}
}

// decode reads the data of one row through the cutter. of names the list whose
// items come one at a time to item; what stands around them is returned.
func (r *reading) decode(table string, rowid int64, of string, item func(map[string]any)) (map[string]any, error) {
	var top map[string]any
	n := 0
	s := &stream{of: of, c: cutter{lengths: r.keep == Everything}}
	s.head = func([]byte) {}
	s.message = func(b []byte, bad bool, _ int64, _ int) bool {
		var m map[string]any
		if n++; n > MaxBlocks || bad || json.Unmarshal(b, &m) != nil {
			r.j.batch.Unreadable++
		} else {
			item(m)
		}
		return true
	}
	s.value = func(v []byte, bad bool) bool {
		if !bad {
			_ = json.Unmarshal(v, &top)
		}
		return true
	}
	var offset int64
	ok, err := r.d.data(table, rowid, func(p []byte) {
		s.feed(p, offset)
		offset += int64(len(p))
	})
	if err != nil {
		return nil, err
	}
	if !ok || top == nil {
		r.j.batch.Unreadable++
		return nil, nil
	}
	return top, nil
}

// asMap is v when it is an object, else nothing.
func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// millis is a time in milliseconds, zero when there is none.
func millis(v any) time.Time {
	n, ok := v.(float64)
	if !ok || n <= 0 || n > 1<<50 {
		return time.Time{}
	}
	return time.UnixMilli(int64(n)).UTC()
}

// usage takes what an answer of the model took. opencode writes zeros until it
// knows the numbers, so a call with none above zero waits. Its output does not
// hold the reasoning, and its input not the cache.
func (r *reading) usage(id string, data map[string]any, at int64) {
	if r.mark > 0 && at <= r.mark {
		return // the other tables gave it
	}
	tokens := asMap(data["tokens"])
	n, _, ok := numbers(tokens, maxTokens, "input", "output", "reasoning")
	c, _, okCache := numbers(asMap(tokens["cache"]), maxTokens, "read", "write")
	if !ok || !okCache {
		r.j.batch.Unreadable++
		return
	}
	if n[0]+n[1]+n[2]+c[0]+c[1] == 0 {
		return
	}
	model := asMap(data["model"])["id"]
	if model == nil {
		model = data["modelID"]
	}
	u := r.w.usage(id, model)
	times := asMap(data["time"])
	u.Start, u.End = millis(times["created"]), millis(times["completed"])
	if u.Start.IsZero() {
		u.Start = time.UnixMilli(at).UTC()
	}
	u.Input, u.Output, u.CacheRead, u.CacheWrite = n[0], n[1]+n[2], c[0], c[1]
	r.j.use(u, false)
}

// text adds the words of one part.
func (r *reading) text(events []event, kind EntryKind, at time.Time, id string, i int, v any, by Asker) []event {
	s, _ := v.(string)
	if r.keep != Everything {
		return events
	}
	if !goodID(id) {
		id = hashID(id)
	}
	return r.w.words(events, kind, at, id, "", i, s, func(string) Asker { return by })
}

func (r *reading) messages(ctx context.Context, session string) error {
	return r.each(ctx, stmtListNew, session, func(m row) error {
		switch m.extra {
		case "user", "synthetic", "assistant":
		default:
			r.passed(m.at, true)
			return nil
		}
		var events []event
		open := false
		i := 0
		// The time of the message, for a part that names none.
		at := time.UnixMilli(m.at).UTC()
		top, err := r.decode(tableMessageNew, m.rowid, `"content"`, func(p map[string]any) {
			n := i
			i++
			if m.extra != "assistant" {
				return
			}
			switch field(p, "type") {
			case "text", "reasoning":
				kind := EntryAnswer
				if p["type"] == "reasoning" {
					kind = EntryThought
				}
				t := millis(asMap(p["time"])["created"])
				if t.IsZero() {
					t = at
				}
				events = r.text(events, kind, t, m.id, n, p["text"], "")
			case "tool":
				var still bool
				events, still = r.tool(events, p, field(p, "id"), field(p, "name"), asMap(p["time"]), "created", "completed")
				open = open || still
			}
		})
		if err != nil {
			return err
		}
		complete := true
		switch m.extra {
		case "assistant":
			if top != nil {
				r.usage(m.id, top, m.at)
				done := !millis(asMap(top["time"])["completed"]).IsZero() || top["error"] != nil
				if complete = done && !open; !complete {
					later := false
					if err := r.d.run(stmtLaterNew, func([]column) { later = true }, session, m.at); err != nil {
						return err
					}
					complete = later
				}
			}
		default:
			by := ByPerson
			switch {
			case m.extra == "synthetic":
				by = ByProgram
			case r.helper:
				by = ByAgent
			}
			events = r.text(events, EntryRequest, at, m.id, 0, top["text"], by)
		}
		r.give(events, m.at, complete)
		r.passed(m.at, complete)
		return nil
	})
}

// old is the message of a part of the old tables.
type old struct {
	id       string
	role     string
	complete bool
	data     map[string]any
}

func (r *reading) message(id string) (old, error) {
	m := old{id: id}
	rowid, found := int64(0), false
	if err := r.d.run(stmtMessageOld, func(v []column) { rowid, found = v[0].Int, true }, id); err != nil || !found {
		return m, err
	}
	top, err := r.decode(tableMessageOld, rowid, `"content"`, func(map[string]any) {})
	m.role, m.data = field(top, "role"), top
	m.complete = m.role != "assistant" || !millis(asMap(top["time"])["completed"]).IsZero() || top["error"] != nil
	return m, err
}

// followed says whether a later message of the model has parts: then this one
// is over, complete or not.
func (r *reading) followed(session, id string, at int64) (bool, error) {
	var ids []string
	err := r.d.run(stmtLaterOld, func(v []column) {
		if len(ids) == 0 || ids[len(ids)-1] != v[0].Text {
			ids = append(ids, v[0].Text)
		}
	}, session, at, id)
	for _, other := range ids {
		m, e := r.message(other)
		if e != nil || m.role == "assistant" {
			return e == nil, e
		}
	}
	return false, err
}

func (r *reading) parts(ctx context.Context, session string) error {
	var m old
	return r.each(ctx, stmtListOld, session, func(p row) error {
		if m.id != p.extra {
			var err error
			if m, err = r.message(p.extra); err != nil {
				return err
			}
			if m.role == "assistant" {
				r.usage(m.id, m.data, p.at)
			}
		}
		data, err := r.decode(tablePart, p.rowid, `"content"`, func(map[string]any) {})
		if err != nil {
			return err
		}
		var events []event
		times := asMap(data["time"])
		at := millis(times["start"])
		if at.IsZero() {
			at = time.UnixMilli(p.at).UTC()
		}
		complete := m.complete
		switch field(data, "type") {
		case "text", "reasoning":
			complete = complete || !millis(times["end"]).IsZero()
			kind, by := EntryAnswer, Asker("")
			switch {
			case data["type"] == "reasoning":
				kind = EntryThought
			case m.role == "user":
				kind, by = EntryRequest, ByPerson
				switch {
				case data["synthetic"] == true:
					by = ByProgram
				case r.helper:
					by = ByAgent
				}
			}
			events = r.text(events, kind, at, p.id, 0, data["text"], by)
		case "tool":
			state := asMap(data["state"])
			var open bool
			events, open = r.tool(events, data, field(data, "callID"), field(data, "tool"), asMap(state["time"]), "start", "end")
			complete = !open
		}
		if !complete {
			later, err := r.followed(session, p.extra, p.at)
			if err != nil {
				return err
			}
			complete = later
		}
		r.give(events, p.at, complete)
		r.passed(p.at, complete)
		r.j.batch.Cursor.Mark = max(r.j.batch.Cursor.Mark, p.at)
		return nil
	})
}

// The fixed words with which opencode starts the error of a call that was not
// allowed.
const (
	opencodeRejected = "The user rejected permission to use this specific tool call"
	opencodeDenied   = "The user has specified a rule which prevents you from using this specific tool call"
)

// tool gives the call and, when it ended, the result of one tool part. open
// says that the part can still change.
func (r *reading) tool(events []event, part map[string]any, call, tool string, times map[string]any, start, end string) ([]event, bool) {
	state := asMap(part["state"])
	status := field(state, "status")
	in, _ := state["input"].(map[string]any)
	// An input that is still being written is not taken.
	if status == "pending" || status == "streaming" || in == nil {
		return events, status != "completed" && status != "error"
	}
	if call == "" || tool == "" {
		r.j.batch.Unreadable++
		return events, false
	}
	if !goodID(call) {
		call = hashID(call)
	}
	at := millis(times[start])
	a := r.w.action(call, tool, at)
	e := event{call: call, action: &a, entries: r.aim(&a, tool, in)}
	events = append(events, e)

	res := event{call: call, result: ResultDone, at: millis(times[end])}
	var t texts
	dropped := false
	switch status {
	case "completed":
		if there, ok := asMap(state["metadata"])["exists"].(bool); ok && tool == "write" {
			res.created = !there
		}
		if code, ok := asMap(state["metadata"])["exit"].(float64); ok && code != 0 {
			res.result = ResultFailed
		}
	case "error":
		res.result = ResultFailed
		message := field(asMap(state["error"]), "message")
		if message == "" {
			message, _, _ = whole(state, "error")
		}
		switch {
		case strings.HasPrefix(message, opencodeRejected):
			res.result, res.by = ResultRefused, RefusedByPerson
		case strings.HasPrefix(message, opencodeDenied):
			res.result, res.by = ResultRefused, RefusedByRule
		}
	default:
		return events, true
	}
	if r.keep == Everything {
		content, _ := state["content"].([]any)
		dropped = len(content) > MaxBlocks
		for _, v := range content[:min(len(content), MaxBlocks)] {
			c := asMap(v)
			if c["type"] == "text" {
				t.add(whole(c, "text"))
			} else {
				kind, _ := c["type"].(string)
				line := partLine(kind, nil)
				t.add(line, int64(len(line)), false)
			}
		}
		if s, n, cut := whole(state, "output"); n > 0 {
			t.add(s, n, cut)
		}
		if s, n, cut := whole(asMap(state["error"]), "message"); n > 0 {
			t.add(s, n, cut)
		} else if s, n, cut := whole(state, "error"); n > 0 {
			t.add(s, n, cut)
		}
		res.entries = r.w.output(call, res.at, &t, dropped)
	}
	return append(events, res), false
}

// aim says what a call was on, and gives the entries of its input.
func (r *reading) aim(a *Action, tool string, in map[string]any) []Entry {
	str := func(keys ...string) string { return field(in, keys...) }
	path := "filePath"
	if str(path) == "" {
		path = "path"
	}
	change := func(removed, added string) []Entry {
		a.aim(KindFileChange, str(path), true, "")
		if r.keep != Everything {
			return nil
		}
		return []Entry{r.w.change(a.ID, ":change", a.Start, str(path), in, removed, added)}
	}
	switch tool {
	case "bash":
		command, length, cut := whole(in, "command")
		detail := str("description")
		if dir := str("workdir"); detail == "" && dir != "" {
			detail = "in " + dir
		}
		a.unjudged.dir = str("workdir")
		return r.w.shellCall(a, r.keep, command, length, cut, detail)
	case "read":
		a.aim(KindFileRead, str(path), true, "")
	case "write":
		return change("", "content")
	case "edit":
		return change("oldString", "newString")
	case "patch", "apply_patch":
		key := "patchText"
		if str(key) == "" {
			key = "patch"
		}
		text, length, cut := whole(in, key)
		return r.w.patchCall(a, r.keep, text, length, cut)
	case "grep", "glob", "list":
		target := str("pattern")
		if p := str("path"); p != "" {
			target = strings.TrimSpace(target + " in " + p)
		}
		a.aim(KindFileRead, target, false, "")
		if tool == "grep" {
			a.unjudged.texts = []string{str("path")}
		}
	case "webfetch":
		a.aim(KindWeb, str("url"), false, "")
	case "websearch":
		a.aim(KindWeb, str("query"), false, "")
	case "task":
		a.aim(KindHelperAgent, str("subagent_type"), false, str("description"))
	case "question":
		a.aim(KindQuestion, "", false, "") // the question is the model's words
	case "skill":
		a.aim(KindOther, str("name", "skill"), false, "")
	default:
		// A tool server's tool is named server_tool, as a plain tool can be.
		a.aim(KindOther, "", false, "")
	}
	return nil
}
