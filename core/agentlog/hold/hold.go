// Package hold says which files a session of an AI agent made, and holds the
// picked ones in Preen's quarantine. It judges
// by the agent log and the disk. The checks on a place, the move and the
// record are those of package protect/act: there is no second mover.
package hold

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/protect/act"
)

// The states of a file.
const (
	StateMade    = "made"    // the agent's log says that it created the file
	StatePerhaps = "perhaps" // born while a command that writes it ran
	StateBefore  = "before"  // it was there before
	StateChanged = "changed" // changed after the session's last write to it
	StateGone    = "gone"
)

// The kinds of a file: the first three can start.
const (
	KindProgram = "program"
	KindScript  = "script"
	KindStartup = "startup"
	KindOther   = "other"
)

// Reasons of this package. The others are those of package act.
const (
	ReasonMasked       = "masked"
	ReasonNoFolder     = "no_folder"
	ReasonBefore       = StateBefore
	ReasonChanged      = StateChanged
	ReasonOtherSession = "other_session"
)

const (
	// MaxFiles is the most files that are listed.
	MaxFiles = store.MaxFiles

	// How far the clock of a file may stand from that of the log.
	beforeCommand = time.Second
	beforeCreate  = 2 * time.Second
	afterEnd      = 2 * time.Second

	// mask is what a masked or cut path holds.
	mask = "…"
)

var (
	ErrOff     = errors.New("The agent log is off, so nothing was moved.")
	ErrCleared = errors.New("The agent log was cleared since the list was made, so nothing was moved.")
)

// File is one file that the session wrote.
type File struct {
	ID    string    `json:"id"`
	Path  string    `json:"path"`
	Name  string    `json:"name"`
	Size  int64     `json:"size"`
	State string    `json:"state"`
	Kind  string    `json:"kind"`
	Can   bool      `json:"can"`
	Tick  bool      `json:"ticked"`
	Why   string    `json:"reason,omitempty"`
	Made  time.Time `json:"made,omitzero"`
	// Origin is "seen" when the monitor saw a followed program create it.
	Origin string `json:"origin,omitempty"`
}

// Plan is one list of a session. It expires and can be run once.
type Plan struct {
	ID      string
	Agent   string
	Session string
	Expires time.Time
	Running bool
	Files   []File
	// Cut says that there are more files than are listed.
	Cut bool

	st   *store.Store
	gen  int64
	held *act.HoldPlan
}

// write is one write of the session to a path.
type write struct {
	start, end       time.Time
	command, created bool
}

type found struct {
	path, bad string
	writes    []write
	// seen is when a followed program was seen to create it.
	seen time.Time
	// deleted says that a followed program was seen to delete it.
	deleted bool
}

// key compares paths as the disk of a Mac does: without regard to case.
func key(p string) string { return strings.ToLower(p) }

// place gives the full path of a path of the log that was written in the
// folder dir, or why there is none.
func place(raw, dir, home string) (string, string) {
	if strings.Contains(raw, mask) {
		return raw, ReasonMasked
	}
	if rest, ok := strings.CutPrefix(raw, "~/"); ok {
		raw = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(raw) {
		if !filepath.IsAbs(dir) || strings.Contains(dir, mask) {
			return raw, ReasonNoFolder
		}
		raw = filepath.Join(dir, raw)
	}
	return filepath.Clean(raw), ""
}

// fileTargets are the paths of a file action.
func fileTargets(a agentlog.Action) []string {
	out := slices.Clone(a.Created)
	switch {
	case a.Target == "":
	case strings.Contains(a.Tool, "patch"):
		out = append(out, strings.Split(a.Target, ", ")...)
	default:
		out = append(out, a.Target)
	}
	return out
}

// List gives the files that the session and its helpers wrote, each with its
// state read from the disk now. running says that a process of the session
// lives, so that an action without a result still goes on.
func List(ctx context.Context, st *store.Store, k store.SessionKey, home string, running bool) (*Plan, error) {
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, errors.New("The home folder could not be resolved.")
	}
	gen, err := st.Generation()
	if err != nil {
		return nil, err
	}
	did, tree, err := st.Done(ctx, k)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	files := map[string]*found{}
	note := func(raw, dir string, w write) {
		p, bad := place(raw, dir, home)
		id := key(p) + "\x00" + bad
		f := files[id]
		if f == nil {
			f = &found{path: p, bad: bad}
			files[id] = f
		}
		f.writes = append(f.writes, w)
	}
	for _, d := range did {
		if d.Result == agentlog.ResultRefused {
			continue
		}
		w := write{start: d.Start, end: d.End}
		if w.end.IsZero() {
			w.end = d.Start
			if d.Result == agentlog.ResultOpen && running {
				w.end = now
			}
		}
		switch d.Kind {
		case agentlog.KindCommand:
			w.command = true
			written, _ := look.Files(cmp.Or(d.Command, d.Target), known(d.Project), home)
			for _, p := range written {
				note(p, d.Project, w)
			}
		case agentlog.KindFileChange:
			if d.Result == agentlog.ResultFailed {
				continue
			}
			created := map[string]bool{}
			if d.Result == agentlog.ResultDone {
				for _, c := range d.Created {
					p, _ := place(c, d.Project, home)
					created[key(p)] = true
				}
			}
			all := d.Changed
			if len(all) == 0 {
				all = fileTargets(d.Action)
			}
			done := map[string]bool{}
			for _, raw := range append(slices.Clone(d.Created), all...) {
				p, _ := place(raw, d.Project, home)
				if done[key(p)] {
					continue
				}
				done[key(p)] = true
				one := w
				one.created = created[key(p)]
				note(raw, d.Project, one)
			}
		}
	}
	// Only files that the log already names: what was seen proves, it adds none.
	made, deleted, err := st.SeenCreated(ctx, k)
	if err != nil {
		return nil, err
	}
	for raw, at := range made {
		p, bad := place(raw, "", home)
		if f := files[key(p)+"\x00"+bad]; f != nil {
			f.seen = at
		}
	}
	for _, raw := range deleted {
		p, bad := place(raw, "", home)
		if f := files[key(p)+"\x00"+bad]; f != nil {
			f.deleted = true
		}
	}
	mentioned, stood, others, err := elsewhere(ctx, st, k, tree, home)
	if err != nil {
		return nil, err
	}
	in, err := act.NewInspector(home)
	if err != nil {
		return nil, err
	}
	p := &Plan{Agent: k.Agent, Session: k.Session, Running: running, st: st, gen: gen}
	all := make([]*found, 0, len(files))
	for _, f := range files {
		all = append(all, f)
	}
	slices.SortFunc(all, func(a, b *found) int { return strings.Compare(a.path, b.path) })
	var holdable []act.HoldFile
	for _, f := range all {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v, disk, ok := judge(in, f, mentioned, stood, others)
		if !ok {
			continue
		}
		if len(p.Files) >= MaxFiles {
			p.Cut = true
			break
		}
		p.Files = append(p.Files, v)
		if v.Can {
			disk.ID = v.ID
			holdable = append(holdable, disk)
		}
	}
	held, dropped, err := act.BuildHoldPlan(ctx, home, act.Origin{Agent: k.Agent, Session: k.Session}, holdable)
	if err != nil {
		return nil, err
	}
	p.held, p.ID, p.Expires = held, held.ID, held.Expires
	ticked := 0
	for i := range p.Files {
		v := &p.Files[i]
		if slices.Contains(dropped, v.ID) {
			v.Can, v.Why = false, ReasonChanged
		}
		if v.Can && v.State == StateMade && v.Kind != KindOther && ticked < act.MaxHold {
			v.Tick = true
			ticked++
		}
	}
	return p, nil
}

// known is a folder of the log, empty when it is masked.
func known(dir string) string {
	if strings.Contains(dir, mask) {
		return ""
	}
	return dir
}

// elsewhere reads the whole log once: when each path was first named by any
// session, when first by a call that did not fail, and which paths a session outside this one wrote.
func elsewhere(ctx context.Context, st *store.Store, k store.SessionKey, tree []string, home string) (map[string]time.Time, map[string]time.Time, map[string]bool, error) {
	first, stood, others := map[string]time.Time{}, map[string]time.Time{}, map[string]bool{}
	err := st.EachFileAction(ctx, func(a agentlog.Action) {
		own := a.Agent == k.Agent && slices.Contains(tree, a.Session)
		name := func(raw string) (string, bool) {
			p, bad := place(raw, a.Project, home)
			if bad != "" {
				return "", false
			}
			q := key(p)
			if have, ok := first[q]; !ok || a.Start.Before(have) {
				first[q] = a.Start
			}
			if a.Result != agentlog.ResultRefused && a.Result != agentlog.ResultFailed {
				if have, ok := stood[q]; !ok || a.Start.Before(have) {
					stood[q] = a.Start
				}
			}
			return q, true
		}
		wrote := func(raw string) {
			if q, ok := name(raw); ok && !own && a.Result != agentlog.ResultRefused && a.Result != agentlog.ResultFailed {
				others[q] = true
			}
		}
		switch a.Kind {
		case agentlog.KindCommand:
			written, named := look.Files(a.Target, known(a.Project), home)
			for _, p := range named {
				name(p)
			}
			for _, p := range written {
				wrote(p)
			}
		case agentlog.KindFileRead:
			name(a.Target)
		case agentlog.KindFileChange:
			for _, p := range fileTargets(a) {
				wrote(p)
			}
		}
	})
	return first, stood, others, err
}

// judge gives the state of one path. ok is false for a path that is no file to
// speak of: a folder that a command wrote into.
func judge(in *act.Inspector, f *found, first, stood map[string]time.Time, others map[string]bool) (File, act.HoldFile, bool) {
	sum := sha256.Sum256([]byte(f.path + "\x00" + f.bad))
	v := File{ID: hex.EncodeToString(sum[:8]), Path: f.path, Name: filepath.Base(f.path), State: StateBefore, Kind: KindOther}
	var created *write
	var last time.Time
	onlyCommand := true
	for i := range f.writes {
		w := &f.writes[i]
		if w.created && (created == nil || w.start.Before(created.start)) {
			created = w
		}
		if w.end.After(last) {
			last = w.end
		}
		onlyCommand = onlyCommand && w.command
	}
	if created != nil {
		v.State = StateMade
	}
	if f.bad != "" {
		v.State, v.Why = StateBefore, f.bad
		return v, act.HoldFile{}, true
	}
	disk, reason, _ := in.Inspect(f.path)
	switch reason {
	case "":
	case act.ReasonGone:
		// A command names places it may never have written, as a copy into a
		// folder does: one that is not there is not listed.
		v.State, v.Why = StateGone, string(reason)
		return v, disk, !onlyCommand
	case act.ReasonFolder:
		v.Why = string(reason)
		return v, disk, !onlyCommand
	default:
		v.Why = string(reason)
		if disk.ItemID.Ino != 0 {
			v.Size = disk.ItemID.Size
		}
		return v, disk, true
	}
	v.Size = disk.ItemID.Size
	v.Kind = kindOf(f.path, disk)
	birth := disk.Birth()
	switch {
	case created != nil:
		if created.start.IsZero() || birth.Before(created.start.Add(-beforeCreate)) {
			v.State = StateBefore
		}
	default:
		for _, w := range f.writes {
			if !w.command || w.start.IsZero() || birth.Before(w.start.Add(-beforeCommand)) || birth.After(w.end.Add(afterEnd)) {
				continue
			}
			if at, ok := first[key(f.path)]; ok && at.Before(w.start) {
				continue
			}
			v.State = StatePerhaps
		}
	}
	if v.State != StateMade && !f.seen.IsZero() && !birth.Before(f.seen.Add(-beforeCreate)) && !birth.After(f.seen.Add(afterEnd)) {
		v.State, v.Origin = StateMade, "seen"
		// A create is also seen when a file that was there is removed and
		// written again. It may then be the person's: not ticked.
		if at, ok := stood[key(f.path)]; f.deleted || ok && at.Before(birth.Add(-beforeCreate)) {
			v.State, v.Origin = StatePerhaps, ""
		}
	}
	// A file that was put in the place of the session's one keeps an old time of
	// change, so the time it was born is looked at too.
	end := last.Add(afterEnd)
	// A file the log made was born in one of the writes of the session. One born
	// between them was put there by someone else.
	replaced := v.State == StateMade && v.Origin != "seen" && created != nil && !created.start.IsZero() &&
		!slices.ContainsFunc(f.writes, func(w write) bool {
			return !birth.Before(w.start.Add(-beforeCreate)) && !birth.After(w.end.Add(afterEnd))
		})
	switch {
	case replaced || disk.Modified().After(end) || birth.After(end):
		v.State, v.Why = StateChanged, ReasonChanged
	case others[key(f.path)]:
		v.State, v.Why = StateChanged, ReasonOtherSession
	case v.State == StateBefore:
		v.Why = ReasonBefore
	default:
		v.Can, v.Made = true, birth
	}
	return v, disk, true
}

// kindOf says whether a file can start, by its first bytes, its mode and its
// place.
func kindOf(path string, f act.HoldFile) string {
	if filepath.Base(filepath.Dir(path)) == "LaunchAgents" && strings.EqualFold(filepath.Ext(path), ".plist") {
		return KindStartup
	}
	switch hex.EncodeToString(f.Head) {
	case "feedface", "feedfacf", "cefaedfe", "cffaedfe", "cafebabe", "bebafeca":
		return KindProgram
	}
	if strings.HasPrefix(string(f.Head), "#!") || f.Mode&0o111 != 0 {
		return KindScript
	}
	return KindOther
}

// Options say how a hold runs. Without Apply nothing changes.
type Options struct {
	Apply bool
	Log   act.Logger
}

// Moved is one file that is in the quarantine now, or would be.
type Moved struct {
	ID         string `json:"id"`
	Path       string `json:"path"`
	Quarantine string `json:"quarantine_id,omitempty"`
	Line       string `json:"line,omitempty"`
}

// Failed is one file that stays where it is, but for a stranded one.
type Failed struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
	Line   string `json:"line,omitempty"`
}

// Result is what became of the picked files.
type Result struct {
	DryRun bool     `json:"dry_run"`
	Moved  []Moved  `json:"moved"`
	Failed []Failed `json:"failed"`
	// LoadedMaybe says that a startup item was held: a program it started
	// keeps running until the next login.
	LoadedMaybe bool `json:"loaded_maybe"`
}

// Hold moves the files of the ids into the quarantine. Nothing is stopped and
// no launch agent is unloaded. An id that the list does not hold runs nothing.
func Hold(ctx context.Context, p *Plan, ids []string, o Options) (Result, error) {
	res := Result{DryRun: !o.Apply, Moved: []Moved{}, Failed: []Failed{}}
	if set, err := p.st.Setting(); err != nil {
		return res, err
	} else if !set.On {
		return res, ErrOff
	}
	if gen, err := p.st.Generation(); err != nil {
		return res, err
	} else if gen != p.gen {
		return res, ErrCleared
	}
	byID := map[string]File{}
	for _, f := range p.Files {
		byID[f.ID] = f
	}
	var run []string
	seen := map[string]bool{}
	for _, id := range ids {
		f, ok := byID[id]
		if !ok {
			return res, act.ErrUnknownFile
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if f.Can {
			run = append(run, id)
		} else {
			res.Failed = append(res.Failed, Failed{ID: id, Reason: f.Why})
		}
	}
	if len(seen) > act.MaxHold {
		return res, act.ErrTooMany
	}
	done, err := act.ExecuteHold(ctx, p.held, run, act.RunOptions{Apply: o.Apply, Log: o.Log})
	if err != nil {
		return res, err
	}
	for _, r := range done {
		if r.State != act.StateDone && r.State != act.StateDryRun {
			res.Failed = append(res.Failed, Failed{ID: r.FindingID, Reason: string(r.Reason), Line: r.Line})
			continue
		}
		res.Moved = append(res.Moved, Moved{ID: r.FindingID, Path: r.Path, Quarantine: r.Quarantine, Line: r.Line})
		res.LoadedMaybe = res.LoadedMaybe || byID[r.FindingID].Kind == KindStartup
	}
	return res, nil
}
