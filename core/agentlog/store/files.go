package store

// What one session says about files, how full its context was and which
// helpers it had. Nothing here touches a file that is named: it can have
// changed since, and reading it would need access to every project.

import (
	"cmp"
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

const (
	// MaxFiles is the most files of one session that are given.
	MaxFiles = 5000
	// MaxPoints is the most points of the context of one session.
	MaxPoints = 2000
	// MaxHelperList is the most helpers that are listed.
	MaxHelperList = 200
)

// File is what a session and its helpers did to one path.
type File struct {
	// Path is relative to the project of the session when it lies inside it,
	// else it is whole and Outside is set.
	Path    string `json:"path"`
	Outside bool   `json:"outside,omitempty"`
	Reads   int    `json:"reads"`
	Changes int    `json:"changes"`
	Failed  int    `json:"failed,omitempty"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	// AtLeast says that a change was cut or its texts are not kept.
	AtLeast bool      `json:"at_least,omitempty"`
	First   time.Time `json:"first,omitzero"`
	Last    time.Time `json:"last,omitzero"`
	High    int       `json:"high,omitempty"`
	Marked  int       `json:"marked,omitempty"`
	// ByProgram names a program of the session that the monitor saw change the
	// file. State is FileSeenByMac when no action of the log names it: changed
	// by a program, not in the agent's log. Counted says that Path is a folder
	// whose files are only counted.
	ByProgram string `json:"by_program,omitempty"`
	State     string `json:"state,omitempty"`
	Counted   bool   `json:"counted,omitempty"`
}

// FileSeenByMac is the State of a file that only the monitor knows of.
const FileSeenByMac = "seen_by_mac"

// Files are the files of a session, those inside the project first.
type Files struct {
	Files []File
	// Cut says that there are more files than are given.
	Cut        bool
	HelpersCut bool
}

// changedLines counts what is left of two blocks after the equal lines at
// their start and end.
func changedLines(removed, added string) (int32, int32) {
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	a, b := split(removed), split(added)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return int32(len(a)), int32(len(b))
}

// onePath is a path as two actions on one file share it.
func (x *index) onePath(name, dir int32) string {
	if name == 0 {
		return ""
	}
	p := x.names[name-1]
	// A path under ~ is whole already.
	if dir != 0 && !filepath.IsAbs(p) && p != "~" && !strings.HasPrefix(p, "~/") {
		return filepath.Join(x.names[dir-1], p)
	}
	return filepath.Clean(p)
}

// touched is one file of one action, with the lines its changes name for it.
type touched struct {
	path           string
	removed, added int
	cut, changed   bool
}

// filesOf appends the files of an action to out, each once. Changes that name
// paths say what was touched, in place of the target.
func (o *opened) filesOf(i int32, out []touched) []touched {
	x := o.x
	v := &x.items[i]
	if v.typ != lineAction[0] {
		return out
	}
	if k := agentlog.Kind(stepKinds[v.kind]); k != agentlog.KindFileRead && k != agentlog.KindFileChange {
		return out
	}
	add := func(t touched) {
		if t.path == "" {
			return
		}
		for n := range out {
			if have := &out[n]; have.path == t.path {
				have.removed += t.removed
				have.added += t.added
				have.cut = have.cut || t.cut
				return
			}
		}
		out = append(out, t)
	}
	changes := false
	for _, j := range o.w.of[v.id] {
		e := &x.items[j]
		if e.kind != kindChange {
			continue
		}
		changes = true
		add(touched{path: x.onePath(cmp.Or(e.name, v.name), v.dir), removed: int(e.removed), added: int(e.added),
			cut: e.flags&flagCut != 0, changed: true})
	}
	if !changes {
		add(touched{path: x.onePath(v.name, v.dir)})
	}
	return out
}

// onFile says whether the action is on exactly that path.
func (o *opened) onFile(i int32, path string) bool {
	var room [1]touched
	return slices.ContainsFunc(o.filesOf(i, room[:0]), func(t touched) bool { return t.path == path })
}

// Files gives what the session and its helpers read and changed.
func (s *Store) Files(ctx context.Context, k SessionKey, span Span) (Files, error) {
	o, err := s.open(ctx, k)
	if err != nil {
		return Files{}, err
	}
	defer o.close()
	x, w := o.x, o.w
	found := map[string]*File{}
	var room []touched
	for n, i := range w.steps {
		if n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return Files{}, err
			}
		}
		if !span.zero() && !span.holds(w.key[i]) {
			continue
		}
		v := &x.items[i]
		room = o.filesOf(i, room[:0])
		for _, t := range room {
			f := found[t.path]
			if f == nil {
				f = &File{Path: t.path}
				found[t.path] = f
			}
			change := agentlog.Kind(stepKinds[v.kind]) == agentlog.KindFileChange
			if change {
				f.Changes++
			} else {
				f.Reads++
			}
			switch result := agentlog.Result(stepResults[v.result]); result {
			case agentlog.ResultFailed, agentlog.ResultRefused:
				f.Failed++
			case agentlog.ResultOpen:
			default:
				if change {
					f.Removed += t.removed
					f.Added += t.added
					f.AtLeast = f.AtLeast || t.cut || !t.changed
				}
			}
			for _, at := range []int64{v.start, v.end} {
				if at == 0 {
					continue
				}
				// The time of an action is that of its start.
				when := clock(at)
				if f.First.IsZero() || when.Before(f.First) {
					f.First = when
				}
				if when.After(f.Last) {
					f.Last = when
				}
				break
			}
			if v.flags&flagHigh != 0 {
				f.High++
			}
			if v.flags&flagMarked != 0 {
				f.Marked++
			}
		}
	}
	if err := s.byPrograms(ctx, k, span, found); err != nil {
		return Files{}, err
	}
	project := o.project()
	inside := ""
	if project != "" {
		inside = strings.TrimSuffix(filepath.Clean(project), "/") + "/"
	}
	out := Files{Files: make([]File, 0, len(found)), HelpersCut: x.helpersCut}
	for path, f := range found {
		if rest, ok := strings.CutPrefix(path, inside); ok && inside != "" && rest != "" {
			f.Path = rest
		} else {
			f.Outside = true
		}
		out.Files = append(out.Files, *f)
	}
	order := func(a, b File) int {
		if a.Outside != b.Outside {
			if a.Outside {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Path, b.Path)
	}
	if len(out.Files) > MaxFiles {
		slices.SortFunc(out.Files, func(a, b File) int {
			return cmp.Or(cmp.Compare(b.Changes, a.Changes), cmp.Compare(b.Reads, a.Reads), order(a, b))
		})
		out.Files, out.Cut = out.Files[:MaxFiles], true
	}
	slices.SortFunc(out.Files, order)
	return out, ctx.Err()
}

// byPrograms adds what the programs of the session changed, as the monitor saw
// it.
func (s *Store) byPrograms(ctx context.Context, k SessionKey, span Span, found map[string]*File) error {
	d, segs, err := s.reading()
	if d == nil {
		return err
	}
	defer d.Close()
	f, err := s.facts(ctx, d, segs, k.Agent)
	if err != nil || len(f.files) == 0 {
		return err
	}
	got, err := s.Programs(ctx, k, span, nil)
	if err != nil {
		return err
	}
	names := make(map[string]string, len(got.Programs))
	for _, p := range got.Programs {
		names[p.ID] = p.Name
	}
	for _, id := range slices.Sorted(maps.Keys(f.files)) {
		l := f.files[id]
		name, ok := names[l.Program]
		if !ok {
			continue
		}
		v := found[l.Path]
		if v == nil {
			v = &File{Path: l.Path, State: FileSeenByMac, Counted: l.Folder}
			found[l.Path] = v
		}
		v.ByProgram = name
		if v.State != FileSeenByMac {
			continue
		}
		v.Changes += l.Count
		if v.First.IsZero() || l.First.Before(v.First) {
			v.First = l.First
		}
		if l.Last.After(v.Last) {
			v.Last = l.Last
		}
	}
	return nil
}

// Point is one call of the model and how full its context was.
type Point struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time,omitzero"`
	Used int64     `json:"used"`
	// Window and Model stand on the first point and where they change.
	Window    int64  `json:"window,omitempty"`
	Model     string `json:"model,omitempty"`
	Compacted bool   `json:"compacted,omitempty"`
}

// Context is how full the context was over the calls of a session.
type Context struct {
	// Calls is how many there were before thinning.
	Calls    int
	Points   []Point
	Recorded bool
}

func (x *index) used(i int32) int64 {
	u := &x.uses[x.items[i].use]
	return u.input + u.cacheRead + u.cacheWrite
}

// thin keeps at most most of the calls: the first, the last, those after a
// compaction, the newest of them first, and the fullest of equal parts.
func (x *index) thin(calls []int32, most int) []int32 {
	if len(calls) <= most {
		return calls
	}
	keep := make([]bool, len(calls))
	keep[0], keep[len(calls)-1] = true, true
	kept := 2
	for n := len(calls) - 2; n > 0 && kept < most; n-- {
		if x.items[calls[n]].flags&flagCompacted != 0 {
			keep[n] = true
			kept++
		}
	}
	for g, buckets := 0, most-kept; g < buckets; g++ {
		from, to := g*len(calls)/buckets, (g+1)*len(calls)/buckets
		full := from
		for n := from + 1; n < to; n++ {
			if x.used(calls[n]) > x.used(calls[full]) {
				full = n
			}
		}
		keep[full] = true
	}
	var out []int32
	for n, i := range calls {
		if keep[n] {
			out = append(out, i)
		}
	}
	return out
}

// Context gives how full the context was at the calls of the session itself.
// A helper has a context of its own.
func (s *Store) Context(ctx context.Context, k SessionKey, span Span) (Context, error) {
	o, err := s.open(ctx, k)
	if err != nil {
		return Context{}, err
	}
	defer o.close()
	x, w := o.x, o.w
	var calls []int32
	for _, i := range w.calls {
		if x.items[i].sess == 0 && (span.zero() || span.holds(w.key[i])) {
			calls = append(calls, i)
		}
	}
	out := Context{Calls: len(calls), Recorded: len(calls) > 0, Points: []Point{}}
	var model string
	var window int64
	for n, i := range x.thin(calls, MaxPoints) {
		if n%256 == 0 {
			if err := ctx.Err(); err != nil {
				return Context{}, err
			}
		}
		v := &x.items[i]
		u := &x.uses[v.use]
		p := Point{ID: o.name(i), Time: clock(cmp.Or(v.start, v.end)), Used: x.used(i),
			Compacted: v.flags&flagCompacted != 0}
		if m := x.models[u.model]; n == 0 || m != model {
			p.Model, model = m, m
		}
		if n == 0 || u.window != window {
			p.Window, window = u.window, u.window
		}
		out.Points = append(out.Points, p)
	}
	return out, ctx.Err()
}

// Helper is one helper of a session, inside the span.
type Helper struct {
	Session string    `json:"session"`
	Title   string    `json:"title"`
	State   string    `json:"state"`
	Start   time.Time `json:"start,omitzero"`
	End     time.Time `json:"end,omitzero"`
	Actions int       `json:"actions"`
	Failed  int       `json:"failed"`
	Marked  int       `json:"marked"`
	// Model is the one with the most tokens.
	Model  string `json:"model,omitempty"`
	Tokens Tokens `json:"tokens"`
}

// helperList makes the list of the helpers that have something in the span.
func (o *opened) helperList(sums map[int32]*summed, ext []extent, busy []bool) []Helper {
	x := o.x
	order := make([]int32, 0, len(sums))
	for j := range sums {
		order = append(order, j)
	}
	slices.SortFunc(order, func(a, b int32) int {
		return cmp.Or(cmp.Compare(ext[b].first, ext[a].first), strings.Compare(x.tree[a], x.tree[b]))
	})
	order = order[:min(len(order), MaxHelperList)]
	// The first thing a helper was asked names it.
	asked := map[int32]int32{}
	for _, i := range o.w.steps {
		if v := &x.items[i]; v.sess > 0 && v.typ == lineEntry[0] && v.link == 0 && v.kind == 0 {
			if _, ok := asked[v.sess]; !ok {
				asked[v.sess] = i
			}
		}
	}
	var out []Helper
	for _, j := range order {
		f := sums[j].done()
		h := Helper{Session: x.tree[j], State: StateEnded, Start: clock(ext[j].first), End: clock(ext[j].last),
			Actions: f.Actions, Failed: f.Results[agentlog.ResultFailed], Marked: f.Marked, Tokens: f.Tokens}
		if busy[j] {
			h.State = StateWorking
		}
		var most int64 = -1
		for _, m := range f.Models {
			if m.Total() > most {
				h.Model, most = m.Model, m.Total()
			}
		}
		if i, ok := asked[j]; ok {
			if e, ok := o.entry(i); ok {
				h.Title = titleLine(e.Text)
			}
		}
		out = append(out, h)
	}
	return out
}
