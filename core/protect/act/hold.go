package act

// Holding the files a session of an AI agent made.
// Which files those are is judged by package agentlog/hold. This is the
// part that touches them: the same checks on a place, the same move and the
// same record as for a finding. It stops no program and switches nothing off.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/wallclock"
)

// Why a file of a session cannot be held.
const (
	ReasonGone       Reason = "gone"
	ReasonFolder     Reason = "folder"
	ReasonHardLink   Reason = "hard_link"
	ReasonNotFile    Reason = "not_a_file"
	ReasonSystem     Reason = "system"
	ReasonOutside    Reason = "outside_home"
	ReasonOtherOwner Reason = "other_owner"
	ReasonBadPath    Reason = "bad_path"
)

// Limits of a hold.
const (
	// MaxHold is the most files that are held at once.
	MaxHold = 500
	// MaxHoldHash is the largest file that is hashed; a larger one is known by
	// the rest of its identity.
	MaxHoldHash = 256 << 20

	originAgent = "agent"
	maxOrigin   = 512
)

var (
	// ErrUnknownFile says that an id is not one of the plan.
	ErrUnknownFile = errors.New("A file is not one of the list. Nothing was moved.")
	// ErrTooMany says that more than MaxHold files were picked.
	ErrTooMany = errors.New("At most 500 files are held at once. Nothing was moved.")
)

// Origin says where an entry of the quarantine came from when no scan found it.
type Origin struct {
	Kind    string `json:"kind"` // "agent"
	Agent   string `json:"agent"`
	Session string `json:"session"`
}

// HoldFile is one file of a hold plan: its place and what it was when it was
// looked at. No path of a caller of ExecuteHold ever gets in here.
type HoldFile struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	ParentID  Ident  `json:"parent_id"`
	ItemID    Ident  `json:"item_id"`
	CtimeSec  int64  `json:"ctime_sec"`
	CtimeNsec int64  `json:"ctime_nsec"`
	Mode      uint32 `json:"mode"`
	SHA256    string `json:"sha256,omitempty"`
	// Head are the first bytes, at most 4.
	Head []byte `json:"head,omitempty"`
}

// Birth and Modified are the times of the file.
func (f HoldFile) Birth() time.Time    { return time.Unix(f.ItemID.BirthSec, f.ItemID.BirthNsec) }
func (f HoldFile) Modified() time.Time { return time.Unix(f.ItemID.MtimeSec, f.ItemID.MtimeNsec) }

// HoldPlan is made from one list, expires and runs once.
type HoldPlan struct {
	ID      string     `json:"id"`
	Digest  string     `json:"digest"`
	Home    string     `json:"home"`
	Expires time.Time  `json:"expires"`
	Origin  Origin     `json:"origin"`
	Files   []HoldFile `json:"files"`
}

func holdDigest(p *HoldPlan) string {
	q := *p
	q.Digest = ""
	b, _ := json.Marshal(q)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// plainName says that a string can be shown and stored as it is.
func plainName(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Inspector looks at files for one list: the protected places are read once.
type Inspector struct {
	home string
	chk  *paths.Checker
}

// NewInspector makes one for the resolved home folder.
func NewInspector(home string) (*Inspector, error) {
	chk, err := paths.NewChecker()
	if err != nil {
		return nil, errors.New("Preen could not read its list of protected places.")
	}
	return &Inspector{home: home, chk: chk}, nil
}

// Inspect looks at the file at path without following a link anywhere and
// says whether it could be held. The reason is empty when it could. A
// protected or system place is refused before the disk is asked about the
// file itself. The identity is set as soon as the file could be read.
func (in *Inspector) Inspect(path string) (HoldFile, Reason, string) {
	home, chk := in.home, in.chk
	f := HoldFile{Path: path}
	no := func(r Reason, line string) (HoldFile, Reason, string) { return f, r, line }
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !plainName(path) || path == "/" {
		return no(ReasonBadPath, "Its path is not one Preen can use safely.")
	}
	if sealed(path) || hasDirPrefixFold(path, "/Library") || hasDirPrefixFold(path, "/Applications") {
		return no(ReasonSystem, "It is a place of the system.")
	}
	if r, line, _ := placeRefusal(path, home, chk); r != "" {
		if r == ReasonNeedsHelper {
			return no(ReasonOutside, "It is outside your home folder.")
		}
		return no(r, line)
	}
	parent, name := filepath.Dir(path), filepath.Base(path)
	pfd, err := openAbs(parent)
	if err != nil {
		switch {
		case errors.Is(err, errLink) || err == unix.ELOOP:
			return no(ReasonLink, "A folder above it is a link, so nothing was followed.")
		case err == unix.ENOENT || err == unix.ENOTDIR:
			return no(ReasonGone, "It is gone.")
		}
		return no(ReasonChanged, "Its folder cannot be opened.")
	}
	defer unix.Close(pfd)
	pst, err := fstat(pfd)
	if err != nil {
		return no(ReasonChanged, "Its folder cannot be read.")
	}
	st, err := statAt(pfd, name)
	if err == unix.ENOENT {
		return no(ReasonGone, "It is gone.")
	} else if err != nil {
		return no(ReasonChanged, "It cannot be read.")
	}
	f.ParentID, f.ItemID = identOf(&pst), identOf(&st)
	f.CtimeSec, f.CtimeNsec, f.Mode = int64(st.Ctim.Sec), int64(st.Ctim.Nsec), uint32(st.Mode)
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
	case unix.S_IFLNK:
		return no(ReasonLink, "It is a link.")
	case unix.S_IFDIR:
		return no(ReasonFolder, "It is a folder.")
	default:
		return no(ReasonNotFile, "It is not a plain file.")
	}
	me := personUID()
	switch qdev, ok := nearestDev(quarantineRootOf(home)); {
	case st.Nlink > 1:
		return no(ReasonHardLink, "The file has a second name (a hard link).")
	case st.Uid != me || pst.Uid != me:
		return no(ReasonOtherOwner, "Another user or root owns it.")
	case !ok || !sameVolume(f.ItemID.Dev, qdev):
		return no(ReasonOtherVolume, "It is on another volume than the quarantine.")
	}
	f.Head = headAt(pfd, name)
	return f, "", ""
}

// headAt reads at most the first 4 bytes of a file, following no link.
func headAt(dfd int, name string) []byte {
	fd, err := openAny(dfd, name)
	if err != nil {
		return nil
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	b := make([]byte, 4)
	n, _ := io.ReadFull(file, b)
	return b[:n]
}

// BuildHoldPlan makes the plan of files that Inspect found holdable, and
// hashes them. A file that changed or cannot be read since is left out, and
// its id is given back.
func BuildHoldPlan(ctx context.Context, home string, origin Origin, files []HoldFile) (*HoldPlan, []string, error) {
	id, err := randomID()
	if err != nil {
		return nil, nil, err
	}
	p := &HoldPlan{ID: id, Home: home, Expires: now().Add(PlanLife), Origin: origin}
	p.Origin.Kind = originAgent
	var dropped []string
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if f.ItemID.Size <= MaxHoldHash {
			dfd, err := openAbs(filepath.Dir(f.Path))
			if err == nil {
				f.SHA256, err = hashAt(dfd, filepath.Base(f.Path), f.ItemID)
				unix.Close(dfd)
			}
			if err != nil {
				dropped = append(dropped, f.ID)
				continue
			}
		}
		p.Files = append(p.Files, f)
	}
	p.Digest = holdDigest(p)
	return p, dropped, nil
}

// ExecuteHold moves the files of the ids into the quarantine, each into an
// entry of its own. Without Apply nothing changes. An id that is not of the
// plan runs nothing. A failed move leaves the file where it is.
func ExecuteHold(ctx context.Context, p *HoldPlan, ids []string, o RunOptions) ([]Result, error) {
	if p == nil || holdDigest(p) != p.Digest {
		return nil, ErrDigest
	}
	if wallclock.Age(now(), p.Expires) > 0 {
		return nil, ErrExpired
	}
	byID := map[string]*HoldFile{}
	for i := range p.Files {
		byID[p.Files[i].ID] = &p.Files[i]
	}
	var picked []*HoldFile
	seen := map[string]bool{}
	for _, id := range ids {
		f := byID[id]
		if f == nil {
			return nil, ErrUnknownFile
		}
		if !seen[id] {
			seen[id] = true
			picked = append(picked, f)
		}
	}
	if len(picked) > MaxHold {
		return nil, ErrTooMany
	}
	if o.Apply {
		if o.Log == nil {
			return nil, errors.New("There is no run log, so nothing was run.")
		}
		usedMu.Lock()
		if used[p.ID] {
			usedMu.Unlock()
			return nil, ErrUsed
		}
		used[p.ID] = true
		usedMu.Unlock()
	}
	run := &Plan{ID: p.ID, Home: p.Home}
	var out []Result
	var moved, failed int
	for _, f := range picked {
		r := Result{FindingID: f.ID, Path: f.Path, Choice: Quarantine}
		it := &Item{FindingID: f.ID, Path: f.Path, Target: f.Path, Parent: filepath.Dir(f.Path), Name: filepath.Base(f.Path),
			ParentID: f.ParentID, ItemID: f.ItemID, SHA256: f.SHA256, Size: f.ItemID.Size,
			RuleID: "agent-session", Group: originAgent, Choice: Quarantine, Origin: &p.Origin}
		switch {
		case ctx.Err() != nil:
			r.State, r.Line = StateRefused, "Stopped before this one."
		default:
			r = holdOne(run, it, f, o, r)
		}
		switch {
		case r.State == StateDone:
			moved++
		case r.State != StateDryRun:
			failed++
		}
		out = append(out, r)
	}
	if o.Apply {
		_ = o.Log.AppendRun(records.Run{Time: now().UTC(), Session: p.ID, Plan: p.ID, Quarantined: moved, Failed: failed})
	}
	return out, nil
}

func holdOne(run *Plan, it *Item, f *HoldFile, o RunOptions, r Result) Result {
	stop := func(state string, reason Reason, line string) Result {
		r.State, r.Reason, r.Line = state, reason, line
		_ = logStep(o, run, it, records.Skipped, "refuse", "", string(reason), line, 0)
		return r
	}
	// Every rule of the list again, and the file must be the one listed. Its
	// content is compared by the move itself, right before the rename.
	in, err := NewInspector(run.Home)
	if err != nil {
		return stop(StateRefused, ReasonProtected, err.Error())
	}
	cur, reason, line := in.Inspect(f.Path)
	if reason != "" {
		return stop(StateRefused, reason, line)
	}
	if !sameObject(cur.ParentID, f.ParentID) || !sameFile(cur.ItemID, f.ItemID) ||
		cur.CtimeSec != f.CtimeSec || cur.CtimeNsec != f.CtimeNsec || cur.Mode != f.Mode {
		return stop(StateRefused, ReasonChanged, "It changed since the list was made.")
	}
	if !o.Apply {
		r.State, r.Line = StateDryRun, "Dry run. Nothing was changed."
		return r
	}
	id, warns, reason, line, _ := moveToQuarantine(run, it, o, true, false)
	if id == "" || reason == ReasonStranded {
		r.Quarantine = id
		return stop(StateFailed, reason, line)
	}
	r.State, r.Reason, r.Quarantine = StateDone, reason, id
	execLeft, others := splitExecWarn(warns)
	r.Line = joinLine(append([]string{movedLine("Moved it to the quarantine.", execLeft)}, others...), "")
	_ = logStep(o, run, it, records.Quarantined, string(Quarantine), "", "quarantined", "entry "+id, it.Size)
	return r
}

// checkOrigin checks the origin of a record: it is not trusted either.
func checkOrigin(rec Record) error {
	o := rec.Origin
	if o == nil {
		return nil
	}
	ok := func(s string) bool { return s != "" && len(s) <= maxOrigin && plainName(s) }
	if o.Kind != originAgent || !ok(o.Agent) || !ok(o.Session) || len(rec.Parts) != 1 || rec.Parts[0].Slot != slotItem {
		return errors.New("the record names an origin Preen does not know")
	}
	return nil
}
