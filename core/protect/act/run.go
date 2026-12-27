package act

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/wallclock"
)

// Logger is Preen's run log. records.Store is one.
type Logger interface {
	Append(records.Record) error
	AppendRun(records.Run) error
	AppendStartup(records.StartupRecord) error
}

// RunOptions say how to run a plan.
type RunOptions struct {
	// Apply runs it for real. Without it nothing changes.
	Apply bool
	// ConfirmedCount is the number the person typed for a permanent delete.
	// Nil means none was typed.
	ConfirmedCount *int
	Log            Logger
}

// Result states.
const (
	StateDone    = "done"
	StateRefused = "refused"
	StateFailed  = "failed"
	StateDryRun  = "dry-run"
)

// Result is what became of one finding.
type Result struct {
	FindingID  string   `json:"finding_id"`
	Path       string   `json:"path"`
	Choice     Choice   `json:"choice"`
	State      string   `json:"state"`
	Reason     Reason   `json:"reason,omitempty"`
	Line       string   `json:"line"`
	Steps      []string `json:"steps,omitempty"`
	Quarantine string   `json:"quarantine_id,omitempty"`
	Bytes      int64    `json:"bytes,omitempty"`
}

// Execute runs a plan. The order per finding is: stop its programs, switch
// off what starts it, then move or delete. A step that fails ends that
// finding there. A failed quarantine is never followed by a delete.
func Execute(ctx context.Context, p *Plan, o RunOptions) ([]Result, error) {
	if p == nil || digestOf(p) != p.Digest {
		return nil, ErrDigest
	}
	if wallclock.Age(now(), p.Expires) > 0 {
		return nil, ErrExpired
	}
	n, _ := p.DeleteCount()
	if o.Apply && n > 0 {
		if isRoot() {
			return nil, ErrAsRoot
		}
		if o.ConfirmedCount == nil {
			return nil, ErrNoCount
		}
		if *o.ConfirmedCount != n {
			return nil, ErrBadCount
		}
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
	var out []Result
	var nDel, nSkip, nQuar, nFail int
	var freed int64
	for i := range p.Items {
		it := &p.Items[i]
		if ctx.Err() != nil {
			out = append(out, Result{FindingID: it.FindingID, Path: it.Path, Choice: it.Choice, State: StateRefused, Line: "Stopped before this one."})
			continue
		}
		r := runItem(ctx, p, it, o)
		switch {
		case r.State == StateDone && r.Choice == Delete:
			nDel++
			freed += r.Bytes
		case r.State == StateDone && r.Choice == Quarantine:
			nQuar++
		case r.State == StateDone:
			nSkip++
		case r.State == StateFailed:
			nFail++
		}
		out = append(out, r)
	}
	if o.Apply {
		rm := ""
		if p.Delete {
			rm = "delete-permanently"
		}
		_ = o.Log.AppendRun(records.Run{Time: now().UTC(), Session: p.ID, Plan: p.ID, Deleted: nDel, Skipped: nSkip, Quarantined: nQuar, Failed: nFail,
			FreedBytes: freed, Removal: rm})
	}
	return out, nil
}

func logStep(o RunOptions, p *Plan, it *Item, st records.State, action, path, reason, detail string, size int64) error {
	if !o.Apply {
		return nil
	}
	if path == "" {
		path = pathOr(it)
	}
	return o.Log.Append(records.Record{Time: now().UTC(), Session: p.ID, Plan: p.ID, Item: it.FindingID,
		Rule: "protect:" + it.RuleID, Path: path, State: st, Reason: reason, Detail: detail, Bytes: size, Action: action})
}

func pathOr(it *Item) string {
	if it.Target != "" {
		return it.Target
	}
	if it.Path != "" {
		return it.Path
	}
	return "(no file) " + it.Key
}

func refused(it *Item, r Reason, line string) Result {
	return Result{FindingID: it.FindingID, Path: it.Path, Choice: it.Choice, State: StateRefused, Reason: r, Line: line}
}

// runItem runs one finding and writes a line for a refusal.
func runItem(ctx context.Context, p *Plan, it *Item, o RunOptions) Result {
	r := runOne(ctx, p, it, o)
	if r.State == StateRefused {
		_ = logStep(o, p, it, records.Skipped, "refuse", "", string(r.Reason), r.Line, 0)
	}
	return r
}

func runOne(ctx context.Context, p *Plan, it *Item, o RunOptions) Result {
	res := Result{FindingID: it.FindingID, Path: it.Path, Choice: it.Choice}
	if it.Refused != "" {
		res.State, res.Reason, res.Line = StateRefused, it.Refused, it.Line
		return res
	}
	if it.Choice == Keep {
		return runKeep(p, it, o)
	}
	if it.Choice != Quarantine && it.Choice != Delete {
		return refused(it, ReasonChanged, "Unknown choice.")
	}
	// Look at the target again before anything is switched off or stopped.
	pfd, r, line := verifyTarget(it)
	if r != "" {
		return refused(it, r, line)
	}
	unix.Close(pfd)
	if it.Choice == Delete {
		if err := removable(ctx, it); err != nil {
			return refused(it, ReasonNotRemovable, notRemovableLine)
		}
	}
	if it.Browser != "" {
		if r, line := browserLine(&ext{it.Browser, it.BrowserName}, "remove it"); r != "" {
			return refused(it, r, line)
		}
	}

	if !o.Apply {
		// A dry run says what the real run would do: as root it refuses a delete.
		if it.Choice == Delete && isRoot() {
			return refused(it, ReasonRoot, rootDelLine)
		}
		res.State = StateDryRun
		if it.Agent != "" {
			res.Steps = append(res.Steps, "Would switch off the launch agent.")
		}
		if len(it.Procs) > 0 {
			res.Steps = append(res.Steps, fmt.Sprintf("Would stop %d running program(s).", len(it.Procs)))
		}
		if it.Choice == Quarantine {
			res.Steps = append(res.Steps, "Would move it to the quarantine.")
		} else {
			res.Steps = append(res.Steps, "Would delete it permanently.")
			if it.Agent != "" && it.Agent != it.Target {
				res.Steps = append(res.Steps, "Would move the launch agent's plist to the quarantine.")
			}
		}
		if it.Note != "" {
			res.Steps = append(res.Steps, it.Note)
		}
		res.Line = "Dry run. Nothing was changed."
		return res
	}

	fail := func(reason Reason, line string) Result {
		res.State, res.Reason = StateFailed, reason
		res.Line = joinLine(res.Steps, line)
		_ = logStep(o, p, it, records.Failed, string(it.Choice), "", string(reason), res.Line, it.Size)
		return res
	}
	// Order: turn off what starts it (launchd would start a KeepAlive job
	// again after a stop), stop its programs, then move or delete.
	if it.Agent != "" {
		if r, line := recheckAgent(it); r != "" {
			return fail(r, line)
		}
		ok, detail := turnOffAgent(ctx, o.Log, it.Agent, false)
		if !ok {
			return fail(ReasonTurnOffFailed, "The launch agent could not be switched off. "+detail)
		}
		res.Steps = append(res.Steps, "Switched off the launch agent.")
		_ = logStep(o, p, it, records.Skipped, "turn-off", it.Agent, "turned-off", "", 0)
	}
	if len(it.Procs) > 0 {
		if reason, line := stopProcs(ctx, it); reason != "" {
			return fail(reason, line)
		}
		res.Steps = append(res.Steps, "Stopped the running program.")
		for _, pr := range it.Procs {
			_ = logStep(o, p, it, records.Skipped, "stop", pr.Path, "stopped", fmt.Sprintf("pid %d", pr.PID), 0)
		}
	}
	if it.Note != "" {
		res.Steps = append(res.Steps, it.Note)
	}
	if it.Choice == Quarantine {
		id, warns, reason, line, plistLeft := moveToQuarantine(p, it, o, true, it.Agent != "" && it.Agent != it.Target)
		if reason == ReasonStranded && !plistLeft {
			res.Quarantine = id
			return fail(ReasonStranded, line)
		}
		if reason != "" && id == "" {
			// The item is where it was. Say that the job stays switched off.
			if it.Agent != "" {
				line = joinLine([]string{line}, agentStaysOff)
			}
			return fail(reason, line)
		}
		res.Quarantine = id
		res.State = StateDone
		execLeft, others := splitExecWarn(warns)
		res.Steps = append(res.Steps, movedLine("Moved it to the quarantine.", execLeft))
		res.Steps = append(res.Steps, others...)
		if plistLeft {
			res.Reason = reason
			res.Steps = append(res.Steps, plistLeftLine(it.Agent, line))
		} else if execLeft {
			res.Reason = reason
		}
		res.Line = joinLine(res.Steps, "")
		_ = logStep(o, p, it, records.Quarantined, string(Quarantine), "", "quarantined", "entry "+id, it.Size)
		return res
	}
	// Delete permanently. The "asked" line comes first; no line, no delete.
	if err := logStep(o, p, it, records.Asked, string(Delete), "", "", "", it.Size); err != nil {
		return fail(ReasonDeleteFailed, "The run log could not be written, so nothing was deleted.")
	}
	freed, reason, line := deletePermanently(ctx, it)
	if reason != "" {
		return fail(reason, line)
	}
	res.State, res.Bytes = StateDone, freed
	res.Steps = append(res.Steps, "Deleted it permanently.")
	_ = logStep(o, p, it, records.Deleted, string(Delete), "", "", "", freed)
	if it.Agent != "" && it.Agent != it.Target {
		// A startup plist is never deleted: it gets a quarantine entry of its own.
		id, warns, reason, line, _ := moveToQuarantine(p, it, o, false, true)
		if reason == ReasonStranded {
			res.Quarantine = id
			res.Reason = ReasonStranded
			res.Steps = append(res.Steps, "The launch agent's plist was not moved. "+line)
			_ = logStep(o, p, it, records.Failed, "quarantine-agent", it.Agent, string(ReasonStranded), line, 0)
		} else if id == "" {
			res.Reason = reason
			res.Steps = append(res.Steps, "The launch agent's plist stays where it is. "+line)
		} else {
			res.Steps = append(res.Steps, "Moved the launch agent's plist to the quarantine.")
			res.Steps = append(res.Steps, warns...)
			res.Quarantine = id
			_ = logStep(o, p, it, records.Quarantined, "quarantine-agent", it.Agent, "quarantined", "entry "+id, 0)
		}
	}
	res.Line = joinLine(res.Steps, "")
	return res
}

// splitExecWarn takes the execute-bit warning out of warns.
func splitExecWarn(warns []string) (bool, []string) {
	var others []string
	found := false
	for _, w := range warns {
		if w == execBitWarn {
			found = true
			continue
		}
		others = append(others, w)
	}
	return found, others
}

// movedLine is the line of an item that is in the quarantine. base ends with a
// full stop.
func movedLine(base string, execLeft bool) string {
	if !execLeft {
		return base
	}
	return strings.TrimSuffix(base, ".") + ", but its execute permission could not be removed."
}

// plistLeftLine says what is true when the item is in the quarantine but the
// launch agent's plist is not: the plist is named, and it starts nothing.
func plistLeftLine(plist, why string) string {
	s := "The launch agent's plist " + plist + " stays where it is. It is switched off and no longer starts anything."
	if why != "" {
		s += " " + why
	}
	return s
}

func joinLine(steps []string, last string) string {
	s := strings.Join(steps, " ")
	if last != "" {
		if s != "" {
			s += " "
		}
		s += last
	}
	return s
}

// verifyTarget opens the target's folder and checks both identities. The
// caller closes the returned folder handle.
func verifyTarget(it *Item) (int, Reason, string) {
	pfd, err := openAbs(it.Parent)
	if err != nil {
		if errors.Is(err, errLink) {
			return -1, ReasonLink, "A folder above it is now a link, so nothing was followed."
		}
		return -1, ReasonChanged, "Its folder is gone or cannot be opened."
	}
	pst, err := fstat(pfd)
	if err != nil || !sameObject(identOf(&pst), it.ParentID) {
		unix.Close(pfd)
		return -1, ReasonChanged, "Its folder was replaced since the plan was made."
	}
	st, err := statAt(pfd, it.Name)
	if err != nil {
		unix.Close(pfd)
		return -1, ReasonChanged, "It is gone."
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		unix.Close(pfd)
		return -1, ReasonLink, "It is now a link, so Preen did not follow it."
	}
	if !sameFile(identOf(&st), it.ItemID) {
		unix.Close(pfd)
		return -1, ReasonChanged, "It changed since the plan was made."
	}
	if it.SHA256 != "" {
		h, err := hashAt(pfd, it.Name, it.ItemID)
		if err != nil || h != it.SHA256 {
			unix.Close(pfd)
			return -1, ReasonChanged, "Its content changed since the plan was made."
		}
	}
	if r, line := verifyInner(it); r != "" {
		unix.Close(pfd)
		return -1, r, line
	}
	return pfd, "", ""
}

// verifyInner looks at the flagged part of a target again, by handle, with the
// function the plan used, and compares it with the plan: its content when the
// scan had a hash, else its identity. An item with no such part has nothing to
// check.
func verifyInner(it *Item) (Reason, string) {
	if it.InnerPath == "" {
		return "", ""
	}
	if !hasDirPrefix(it.InnerPath, it.Target) {
		return ReasonChanged, "Its content changed since the plan was made."
	}
	var h string
	var id Ident
	var r Reason
	var line string
	if it.InnerSHA256 == "" {
		id, r, line = innerIdent(it.InnerPath)
	} else {
		h, id, r, line = hashInner(it.InnerPath)
	}
	if r != "" {
		return r, line
	}
	if !sameFile(id, it.InnerID) || h != it.InnerSHA256 {
		return ReasonChanged, "Its content changed since the plan was made."
	}
	return "", ""
}

// statInner describes what is at path by handle, following no link. The caller
// closes the folder it returns when there is no reason.
func statInner(path string) (int, Ident, Reason, string) {
	dfd, err := openAbs(filepath.Dir(path))
	if err != nil {
		if errors.Is(err, errLink) {
			return -1, Ident{}, ReasonLink, "A folder above it is now a link, so nothing was followed."
		}
		return -1, Ident{}, ReasonChanged, "Its folder is gone or cannot be opened."
	}
	st, err := statAt(dfd, filepath.Base(path))
	if err != nil {
		unix.Close(dfd)
		return -1, Ident{}, ReasonChanged, "It is gone."
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		unix.Close(dfd)
		return -1, Ident{}, ReasonLink, "It is now a link, so Preen did not follow it."
	}
	return dfd, identOf(&st), "", ""
}

// innerIdent gives the identity of the object at path.
func innerIdent(path string) (Ident, Reason, string) {
	dfd, id, r, line := statInner(path)
	if r == "" {
		unix.Close(dfd)
	}
	return id, r, line
}

// hashInner hashes the regular file at path by handle, following no link, and
// gives the identity it hashed.
func hashInner(path string) (string, Ident, Reason, string) {
	dfd, id, r, line := statInner(path)
	if r != "" {
		return "", Ident{}, r, line
	}
	defer unix.Close(dfd)
	if id.Type != unix.S_IFREG {
		return "", Ident{}, ReasonChanged, "It changed since the plan was made."
	}
	h, err := hashAt(dfd, filepath.Base(path), id)
	if err != nil {
		return "", Ident{}, ReasonChanged, "Its content changed since the plan was made."
	}
	return h, id, "", ""
}

func recheckAgent(it *Item) (Reason, string) {
	afd, err := openAbs(filepath.Dir(it.Agent))
	if err != nil {
		return ReasonChanged, "The launch agents folder cannot be opened."
	}
	defer unix.Close(afd)
	pst, err := fstat(afd)
	if err != nil || !sameObject(identOf(&pst), it.AgentParent) {
		return ReasonChanged, "The launch agents folder was replaced."
	}
	st, err := statAt(afd, filepath.Base(it.Agent))
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || !sameFile(identOf(&st), it.AgentID) {
		return ReasonChanged, "The launch agent changed since the plan was made."
	}
	return "", ""
}

func runKeep(p *Plan, it *Item, o RunOptions) Result {
	res := Result{FindingID: it.FindingID, Path: it.Path, Choice: Keep}
	if !o.Apply {
		res.State, res.Line = StateDryRun, "Dry run. It would go on the list of findings you keep."
		return res
	}
	e := ignore.Entry{Key: it.Key}
	if it.FindingSHA256 != "" {
		e = ignore.Entry{SHA256: it.FindingSHA256, Path: it.Path}
	}
	st, err := ignore.OpenAt(p.Home)
	if err == nil {
		err = st.Add(e)
	}
	if err != nil {
		line := "It could not be put on the list: " + err.Error()
		if errors.Is(err, ignore.ErrBadEntry) {
			line = "Preen cannot keep it: its path is too long or holds a character the list cannot store."
		}
		res.State, res.Reason, res.Line = StateFailed, ReasonChanged, line
		_ = logStep(o, p, it, records.Failed, string(Keep), "", "keep-failed", err.Error(), 0)
		return res
	}
	res.State, res.Line = StateDone, "Kept. It is not raised again."
	_ = logStep(o, p, it, records.Skipped, string(Keep), "", "kept", "", 0)
	return res
}

// deletePermanently removes the target through its folder handle with the
// identity of the plan. It follows no link and leaves nothing half done
// unreported.
func deletePermanently(ctx context.Context, it *Item) (int64, Reason, string) {
	pfd, r, line := verifyTarget(it)
	if r != "" {
		return 0, r, line
	}
	unix.Close(pfd)
	d, err := fsx.OpenRoot(it.Parent)
	if err != nil {
		return 0, ReasonChanged, "Its folder cannot be opened."
	}
	defer d.Close()
	want := fsx.Identity{Dev: it.ItemID.Dev, Ino: it.ItemID.Ino, Type: it.ItemID.Type, Birth: time.Unix(it.ItemID.BirthSec, it.ItemID.BirthNsec)}
	pid, err := d.Identity()
	if err != nil || pid.Dev != it.ParentID.Dev || pid.Ino != it.ParentID.Ino {
		return 0, ReasonChanged, "Its folder was replaced since the plan was made."
	}
	stats, err := d.RemoveItem(ctx, it.Name, want, nil)
	switch {
	case err == nil:
		return stats.Freed, "", ""
	case errors.Is(err, fsx.ErrChanged), errors.Is(err, fsx.ErrGone):
		return 0, ReasonChanged, "It changed since the plan was made, so nothing was deleted."
	}
	return 0, ReasonDeleteFailed, "It was not fully deleted: " + err.Error()
}
