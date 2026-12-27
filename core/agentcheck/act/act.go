// Package act moves one file that the agent check flagged to the Trash. It is
// apart from agentcheck so that the check itself stays read only. It has one
// action and no other: it never deletes, renames or edits a file.
package act

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/trash"
)

// TTL is how long a plan may be run.
const TTL = 5 * time.Minute

// Action is the name of the move in the operations log.
const Action = "trash-agent-file"

const (
	ruleID  = "agent-files"
	session = "agents"
	// maxBytes is the most that is read to check the content.
	maxBytes = 64 << 20
)

// The states of a run.
const (
	StateTrashed   = "trashed"
	StateWouldMove = "would_move"
	StateRefused   = "refused"
	StateFailed    = "failed"
)

// The reasons of a refusal or a failure.
const (
	ReasonClaudeFolder  = "claude-folder"
	ReasonClaudeJSON    = "claude-json"
	ReasonSettings      = "settings-file"
	ReasonNoFinding     = "no-finding"
	ReasonKept          = "kept"
	ReasonUnreadable    = "unreadable"
	ReasonTooLarge      = "too-large"
	ReasonPartlyChecked = "partly-checked"
	ReasonProtected     = "protected"
	ReasonNotPlain      = "not-plain-file"
	ReasonLink          = "link"
	ReasonImported      = "imported"
	ReasonHardLink      = "hard-link"
	ReasonNotYours      = "not-yours"
	ReasonOtherVolume   = "other-volume"
	ReasonChanged       = "changed"
	ReasonExpired       = "expired"
	ReasonUsed          = "used"
	ReasonCancelled     = "cancelled"
	ReasonNoLog         = "no-log"
	ReasonTrashFailed   = "trash-failed"
	ReasonMovedOther    = "changed-during-trash"
	ReasonUnverified    = "unverified"
)

var sentences = map[string]string{
	ReasonClaudeFolder:  "Preen leaves this folder alone. Open the file and remove the line.",
	ReasonClaudeJSON:    "This file holds settings. Remove the line in it instead of the file.",
	ReasonSettings:      "This file holds settings. Remove the line in it instead of the file.",
	ReasonNoFinding:     "Nothing was found in this file, so Preen does not move it.",
	ReasonKept:          "You keep this file, so Preen does not move it.",
	ReasonUnreadable:    "Preen could not read this file, so it does not move it.",
	ReasonTooLarge:      "This file is too large to check, so Preen does not move it.",
	ReasonPartlyChecked: "Only part of this file was checked, so Preen does not move it.",
	ReasonProtected:     "Preen does not move files from this place.",
	ReasonNotPlain:      "This is not a plain file, so Preen does not move it.",
	ReasonLink:          "The path to this file goes through a link, so Preen does not move it.",
	ReasonImported:      "Another file loads this one with an @ line, so Preen does not move it.",
	ReasonHardLink:      "This file has more than one name, so Preen does not move it.",
	ReasonNotYours:      "This file belongs to another user, so Preen does not move it.",
	ReasonOtherVolume:   "This file is on another volume than its folder, so Preen does not move it.",
	ReasonChanged:       "This file changed since the check. Scan again.",
	ReasonExpired:       "This plan is too old. Plan the move again.",
	ReasonUsed:          "This plan was already run. Scan again.",
	ReasonCancelled:     "The request was cancelled. Nothing was moved.",
	ReasonNoLog:         "The operations log cannot be written, so nothing was moved.",
	ReasonTrashFailed:   "The file could not be moved to the Trash. Nothing was deleted.",
	ReasonMovedOther:    "What went to the Trash is not the file that was checked. Look in the Trash.",
	ReasonUnverified:    "The file was moved to the Trash. Preen could not look at it there.",
}

// Refusal says why a file is not moved.
type Refusal struct{ Reason, Detail string }

func (r *Refusal) Error() string { return r.Reason + ": " + r.Detail }

// Refuse is the refusal of a reason.
func Refuse(reason string) *Refusal { return &Refusal{Reason: reason, Detail: sentences[reason]} }

// Checker is the part of *paths.Checker that says what is protected.
type Checker interface {
	Check(path string) paths.Verdict
}

// Ticket is the plan to move one file. It runs once.
type Ticket struct {
	ID, Path, DisplayPath, Agent string
	Size                         int64
	Modified                     time.Time

	home, sha string
	seen      snapshot
	created   time.Time
	mu        sync.Mutex
	used      bool
}

// snapshot is what must not change between the plan and the move.
type snapshot struct {
	dev, ino, nlink uint64
	size            int64
	mtime, ctime    unix.Timespec
	btime           unix.Timespec
}

// Tests of this package replace these: no test can make a file of another user
// or mount a volume.
var (
	userID       = func() uint32 { return uint32(os.Getuid()) }
	parentDevice = func(parent fsx.Identity) uint64 { return parent.Dev }
	lstatTrashed = unix.Lstat
)

// Plan checks that f, as the last check of agent files listed it, may be moved.
// The error is a *Refusal. now starts the life of the plan.
func Plan(f agentcheck.File, home string, checker Checker, now time.Time) (*Ticket, error) {
	// The places and files that are never moved come first, so that their line
	// is the one the person reads.
	switch {
	case inClaude(f.Path, home):
		return nil, Refuse(ReasonClaudeFolder)
	case isClaudeJSON(f.Path, home):
		return nil, Refuse(ReasonClaudeJSON)
	}
	// A configuration file is never moved, also under the place of a hook or a rule.
	switch strings.ToLower(filepath.Ext(f.Path)) {
	case ".json", ".jsonc", ".toml":
		return nil, Refuse(ReasonSettings)
	}
	switch f.Kind {
	case "memory", "instructions", "hook", "prompt", "task":
	default: // settings, mcp and any kind this code does not know
		return nil, Refuse(ReasonSettings)
	}
	switch {
	case f.ImportedBy != "":
		return nil, Refuse(ReasonImported)
	case f.Ignored:
		return nil, Refuse(ReasonKept)
	case f.Unreadable:
		return nil, Refuse(ReasonUnreadable)
	case f.TooLarge:
		return nil, Refuse(ReasonTooLarge)
	case f.Incomplete:
		return nil, Refuse(ReasonPartlyChecked)
	case len(f.Findings) == 0:
		return nil, Refuse(ReasonNoFinding)
	}
	seen, sum, r := inspect(f.Path, checker)
	if r != nil {
		return nil, r
	}
	if f.SHA256 == "" || sum != f.SHA256 {
		return nil, Refuse(ReasonChanged)
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	return &Ticket{ID: hex.EncodeToString(id), Path: f.Path, DisplayPath: f.DisplayPath, Agent: f.Agent,
		Size: seen.size, Modified: time.Unix(seen.mtime.Unix()), home: home, sha: sum, seen: seen, created: now}, nil
}

// inClaude says whether p is ~/.claude or below it: by the path, by where it
// leads, in any letter case, and by file identity for other spellings.
func inClaude(p, home string) bool {
	forms, homes := []string{filepath.Clean(p)}, []string{filepath.Clean(home)}
	if to, err := filepath.EvalSymlinks(p); err == nil {
		forms = append(forms, to)
	}
	if to, err := filepath.EvalSymlinks(home); err == nil {
		homes = append(homes, to)
	}
	for _, h := range homes {
		dir := filepath.Join(h, ".claude")
		at, err := os.Stat(dir)
		for _, f := range forms {
			parts, want := strings.Split(f, "/"), strings.Split(dir, "/")
			if len(parts) >= len(want) && sameName(strings.Join(parts[:len(want)], "/"), dir) {
				return true
			}
			for d := f; err == nil; d = filepath.Dir(d) {
				if st, e := os.Stat(d); e == nil && os.SameFile(st, at) {
					return true
				}
				if d == filepath.Dir(d) {
					break
				}
			}
		}
	}
	return false
}

// sameName compares names as the Mac file system does: without letter case.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }

func isClaudeJSON(p, home string) bool {
	js := filepath.Join(home, ".claude.json")
	if sameName(filepath.Clean(p), js) {
		return true
	}
	a, err1 := os.Stat(p)
	b, err2 := os.Stat(js)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// inspect looks at the file without following any link and hashes it.
func inspect(p string, checker Checker) (snapshot, string, *Refusal) {
	none := func(reason string) (snapshot, string, *Refusal) { return snapshot{}, "", Refuse(reason) }
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return none(ReasonNotPlain)
	}
	dir, err := fsx.OpenRoot(filepath.Dir(p))
	switch {
	case errors.Is(err, fsx.ErrLink):
		return none(ReasonLink)
	case err != nil:
		return none(ReasonChanged)
	}
	defer dir.Close()
	name := filepath.Base(p)
	id, st, err := dir.Lstat(name)
	switch {
	case err != nil:
		return none(ReasonChanged)
	case id.Type == unix.S_IFLNK:
		return none(ReasonLink)
	case checker == nil || !checker.Check(p).Allowed:
		return none(ReasonProtected)
	case id.Type != unix.S_IFREG:
		return none(ReasonNotPlain)
	case st.Nlink > 1:
		return none(ReasonHardLink)
	case st.Uid != userID():
		return none(ReasonNotYours)
	}
	parent, err := dir.Identity()
	if err != nil {
		return none(ReasonChanged)
	}
	if id.Dev != parentDevice(parent) {
		return none(ReasonOtherVolume)
	}
	if st.Size > maxBytes {
		return none(ReasonTooLarge)
	}
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return none(ReasonUnreadable)
	}
	f := os.NewFile(uintptr(fd), "agent-file")
	defer f.Close()
	var open unix.Stat_t
	if err := unix.Fstat(fd, &open); err != nil || open.Ino != st.Ino || open.Dev != st.Dev {
		return none(ReasonChanged)
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxBytes+1)); err != nil {
		return none(ReasonUnreadable)
	}
	return snapshot{dev: id.Dev, ino: st.Ino, nlink: uint64(st.Nlink), size: st.Size,
		mtime: st.Mtim, ctime: st.Ctim, btime: st.Btim}, hex.EncodeToString(h.Sum(nil)), nil
}

// Deps are what a run needs. Every field is required.
type Deps struct {
	Mover trash.Mover
	Now   func() time.Time
	Log   func(records.Record) error
	// Checker gives a fresh checker: an old one may not see a new link.
	Checker func() (Checker, error)
}

// Result is how a run ended.
type Result struct {
	State, Reason, Detail string
	TrashedTo             string
	// LogError is set when the line after the run could not be written.
	LogError error
}

// Execute runs a plan. A dry run does every check, moves nothing and leaves the
// plan for the real run. A failed move leaves the file: there is no delete.
func Execute(ctx context.Context, t *Ticket, d Deps, dryRun bool) Result {
	end := func(state, reason string) Result {
		return Result{State: state, Reason: reason, Detail: sentences[reason]}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.used:
		return end(StateRefused, ReasonUsed)
	case d.Now().Sub(t.created) >= TTL:
		return end(StateRefused, ReasonExpired)
	case ctx.Err() != nil:
		return end(StateRefused, ReasonCancelled)
	}
	if !dryRun {
		t.used = true
	}
	line := func(state records.State, reason string) records.Record {
		return records.Record{Time: d.Now(), Session: session, Plan: t.ID, Item: t.ID, Rule: ruleID,
			Path: t.Path, State: state, Reason: reason, Bytes: t.Size, DryRun: dryRun, Action: Action}
	}
	// The line before the move, so that an engine that stops leaves a trace.
	if !dryRun {
		if err := d.Log(line(records.Asked, "")); err != nil {
			return end(StateRefused, ReasonNoLog)
		}
	}
	closing := func(res Result, rec records.Record) Result {
		res.LogError = d.Log(rec)
		return res
	}
	skip := func() Result {
		rec := line(records.Skipped, ReasonChanged)
		rec.Bytes = 0
		return closing(end(StateRefused, ReasonChanged), rec)
	}
	checker, err := d.Checker()
	if err != nil || inClaude(t.Path, t.home) || isClaudeJSON(t.Path, t.home) {
		return skip()
	}
	// The last look, with nothing slow between it and the move.
	now, sum, r := inspect(t.Path, checker)
	if r != nil || now != t.seen || sum != t.sha {
		return skip()
	}
	if dryRun {
		res := closing(end(StateWouldMove, ""), line(records.Trashed, ""))
		if res.LogError != nil {
			return end(StateRefused, ReasonNoLog)
		}
		return res
	}
	to, err := d.Mover.Move(t.Path)
	if err != nil {
		rec := line(records.Failed, ReasonTrashFailed)
		rec.Bytes, rec.Detail = 0, err.Error()
		return closing(end(StateFailed, ReasonTrashFailed), rec)
	}
	res := end(StateTrashed, "")
	rec := line(records.Trashed, "")
	var st unix.Stat_t
	switch err := lstatTrashed(to, &st); {
	case to != "" && (err == unix.EPERM || err == unix.EACCES):
		res = end(StateTrashed, ReasonUnverified)
		rec.Reason = ReasonUnverified
	case to == "" || err != nil || uint64(uint32(st.Dev)) != t.seen.dev || st.Ino != t.seen.ino || st.Btim != t.seen.btime ||
		st.Size != t.seen.size || st.Mtim != t.seen.mtime:
		res = end(StateFailed, ReasonMovedOther)
		rec.State, rec.Reason, rec.Bytes = records.Failed, ReasonMovedOther, 0
	}
	res.TrashedTo, rec.TrashedTo = to, to
	return closing(res, rec)
}
