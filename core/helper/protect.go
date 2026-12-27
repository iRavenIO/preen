package helper

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
)

// The Protection ops. They follow scan, plan and execute:
// a scan and a run hold the helper's one job slot, every id is the peer's own,
// and a real run needs the digest of the plan the client was shown.

type protectProgressMsg struct {
	head
	Place    string `json:"place"`
	Files    int    `json:"files"`
	Read     int    `json:"read"`
	Bytes    int64  `json:"bytes"`
	Findings int    `json:"findings"`
}

type protectFindingMsg struct {
	head
	Finding scan.Finding `json:"finding"`
}

type protectScanDoneMsg struct {
	head
	Session string       `json:"session"`
	Verdict scan.Verdict `json:"verdict"`
	Counts  scan.Counts  `json:"counts"`
	// DataVersion is the version field of the malware data file the scan used (0
	// when none was used). Ignored counts the findings dropped because the
	// person kept them.
	DataVersion int64 `json:"data_version"`
	Ignored     int   `json:"ignored"`
}

type protectPlanItem struct {
	ID      string   `json:"id"`
	Target  string   `json:"target"`
	Size    int64    `json:"size"`
	Bundle  bool     `json:"bundle"`
	Stops   []string `json:"stops"`
	TurnOff string   `json:"turn_off"`
	Refused bool     `json:"refused"`
	Reason  string   `json:"reason"`
	Line    string   `json:"line"`
}

type protectPlanMsg struct {
	head
	Plan    string            `json:"plan"`
	Digest  string            `json:"digest"`
	Expires time.Time         `json:"expires"`
	Items   []protectPlanItem `json:"items"`
}

type protectResultMsg struct {
	head
	act.Result
}

type protectExecuteDoneMsg struct {
	head
	Plan    string `json:"plan"`
	DryRun  bool   `json:"dry_run"`
	Done    int    `json:"done"`
	Refused int    `json:"refused"`
	Failed  int    `json:"failed"`
}

// progressEvery is the least time between two protect_progress events.
const progressEvery = 250 * time.Millisecond

func (h *Handler) protectScan(c *Conn, p root.Person, req Request, send func([]byte)) []byte {
	// The keep list is data of the request, already checked by Decode.
	var keep scan.Ignorer
	if len(req.Keep) > 0 {
		m, kerr := ignore.NewDigestMatcher(req.Keep)
		if kerr != nil {
			return errReply(req.ID, CodeBadRequest, "the keep list is not well formed")
		}
		keep = m
	}
	return h.protectSession(c, p, req.ID, send, func(ctx context.Context, progress func(scan.Progress)) (string, scan.Result, error) {
		return h.cfg.Engine.ProtectScan(ctx, p, keep, progress)
	})
}

// monitorSession scans the one file of a listed finding, so that it is planned
// and moved like any other. The path is the helper's own, never the caller's.
func (h *Handler) monitorSession(c *Conn, p root.Person, req Request, send func([]byte)) []byte {
	if h.cfg.Monitor == nil {
		return errReply(req.ID, CodeUnsupported, "this helper has no monitor service")
	}
	// The path of a moved file holds nothing of it, or another file.
	if h.cfg.Monitor.held.isMoved(req.Finding) {
		return errReply(req.ID, CodeChanged, errChanged.Error())
	}
	path, ok := h.cfg.Monitor.held.pathOf(req.Finding)
	if !ok {
		return errReply(req.ID, CodeUnknownFinding, errUnknownFinding.Error())
	}
	return h.protectSession(c, p, req.ID, send, func(ctx context.Context, _ func(scan.Progress)) (string, scan.Result, error) {
		return h.cfg.Engine.ProtectFile(ctx, p, path)
	})
}

// protectSession runs one scan in the job slot and sends its result: the
// messages, the limits and the owner of the session are the same for every kind.
func (h *Handler) protectSession(c *Conn, p root.Person, id string, send func([]byte), run func(context.Context, func(scan.Progress)) (string, scan.Result, error)) []byte {
	if !h.room(p.UID()) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	j, ctx, e := h.begin(c, OpProtectScan, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	ctx, stop := context.WithTimeout(ctx, h.cfg.ScanTimeout)
	defer stop()
	var last time.Time
	session, res, err := run(ctx, func(pr scan.Progress) {
		if now := h.now(); last.IsZero() || now.Sub(last) >= progressEvery {
			last = now
			send(marshal(protectProgressMsg{head: head{ID: id, Type: "protect_progress"}, Place: pr.Place, Files: pr.Counts.Files,
				Read: pr.Counts.Read, Bytes: pr.Counts.Bytes, Findings: pr.Findings}))
		}
	})
	// The limit of time keeps what was found; only a person's cancel drops it.
	outOfTime := err == nil && errors.Is(ctx.Err(), context.DeadlineExceeded)
	switch {
	case err != nil:
		return errOf(id, mapErr(err, CodeUnknownSession))
	case !outOfTime && (ctx.Err() != nil || res.Cancelled):
		return errReply(id, CodeCancelled, "the scan was cancelled or took too long")
	case len(res.Findings) > h.cfg.MaxScanItems:
		return errReply(id, CodeTooLarge, "the scan found more than the helper sends")
	}
	if !h.own(session, ownedID{uid: p.UID(), protect: true}) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	// A scan that was not whole never says clean, and does not say "found" as if it were whole.
	if outOfTime {
		res.Verdict = scan.VerdictIncomplete
	}
	for _, f := range res.Findings {
		send(marshal(protectFindingMsg{head: head{ID: id, Type: "protect_finding"}, Finding: f}))
	}
	return marshal(protectScanDoneMsg{head: head{ID: id, Type: "protect_scan_done"}, Session: session, Verdict: res.Verdict, Counts: res.Counts,
		DataVersion: res.DataVersion, Ignored: res.Ignored})
}

func (h *Handler) protectPlan(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if _, ok := h.protectOwnedBy(req.Session, p.UID(), false); !ok {
		return errReply(id, CodeUnknownSession, "no such scan for this person")
	}
	if !h.room(p.UID()) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	j, ctx, e := h.begin(c, OpProtectPlan, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	pl, err := h.cfg.Engine.ProtectPlan(ctx, p, req.Session, req.Items)
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownSession))
	}
	if !h.own(pl.ID, ownedID{uid: p.UID(), digest: pl.Digest, plan: true, protect: true}) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	return marshal(protectPlanOf(id, pl))
}

func protectPlanOf(id string, pl *act.Plan) protectPlanMsg {
	m := protectPlanMsg{head: head{ID: id, Type: "protect_plan"}, Plan: pl.ID, Digest: pl.Digest, Expires: pl.Expires.UTC(),
		Items: []protectPlanItem{}}
	for _, it := range pl.Items {
		pi := protectPlanItem{ID: it.FindingID, Target: it.Target, Size: it.Size, Bundle: it.IsAppBundle(), Stops: []string{},
			Refused: it.Refused != "", Reason: string(it.Refused), Line: it.Line}
		for _, pr := range it.Procs {
			pi.Stops = append(pi.Stops, pr.Path)
		}
		if it.Agent != "" {
			pi.TurnOff = it.Agent
		}
		if pi.Line == "" {
			pi.Line = it.Note
		}
		m.Items = append(m.Items, pi)
	}
	return m
}

func (h *Handler) protectExecute(c *Conn, p root.Person, req Request, send func([]byte)) []byte {
	id := req.ID
	o, ok := h.protectOwnedBy(req.Plan, p.UID(), true)
	if !ok {
		if h.expiredFor(req.Plan, p.UID()) {
			return errReply(id, CodePlanExpired, "the plan is past its time: scan again")
		}
		return errReply(id, CodeUnknownPlan, "no such plan for this person")
	}
	if !req.DryRun && (req.Confirm == "" || req.Confirm != o.digest) {
		// Nothing runs, and the plan is not spent by the try.
		return errReply(id, CodeConfirmMismatch, "the confirmation is not the digest of this plan")
	}
	j, ctx, e := h.begin(c, OpProtectExecute, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	h.setJob(j, func(j *job) { j.plan = req.Plan })
	results, err := h.cfg.Engine.ProtectExecute(ctx, p, req.Plan, req.DryRun, req.Confirm)
	if !errors.Is(err, engine.ErrBusy) && !errors.Is(err, root.ErrBusy) && !errors.Is(err, engine.ErrRootConfirmMismatch) {
		// The engine spends a plan once it takes it.
		h.forget(req.Plan)
	}
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownPlan))
	}
	done := protectExecuteDoneMsg{head: head{ID: id, Type: "protect_execute_done"}, Plan: req.Plan, DryRun: req.DryRun}
	for _, r := range results {
		send(marshal(protectResultMsg{head: head{ID: id, Type: "protect_result"}, Result: r}))
		switch r.State {
		case act.StateDone, act.StateDryRun:
			done.Done++
		case act.StateRefused:
			done.Refused++
		default:
			done.Failed++
		}
	}
	return marshal(done)
}

// quarantineIDRE is the id of a quarantine entry: 16 hex digits and nothing else.
var quarantineIDRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

type protectQuarantineEntry struct {
	ID      string `json:"id"`
	Time    string `json:"time,omitempty"`
	Family  string `json:"family,omitempty"`
	Group   string `json:"group,omitempty"`
	Path    string `json:"path,omitempty"`
	Size    int64  `json:"size"`
	Damaged string `json:"damaged,omitempty"`
	Note    string `json:"note,omitempty"`
	Root    bool   `json:"root"`
}

type protectQuarantineMsg struct {
	head
	Entries []protectQuarantineEntry `json:"entries"`
	// More is how many entries are left out.
	More int `json:"more,omitempty"`
}

type protectRestoreDoneMsg struct {
	head
	Record   string   `json:"record"`
	DryRun   bool     `json:"dry_run"`
	Done     bool     `json:"done"`
	Reason   string   `json:"reason,omitempty"`
	Line     string   `json:"line"`
	Restored []string `json:"restored"`
	Left     []string `json:"left"`
}

// maxQuarantineEntries is the most entries one list sends.
const maxQuarantineEntries = 10000

// protectQuarantine answers the list of the helper's quarantine. It reads one
// folder that the helper names itself, and it holds no job slot.
func (h *Handler) protectQuarantine(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	es, err := h.cfg.Engine.ProtectQuarantine(c.ctx, p)
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownMove))
	}
	m := protectQuarantineMsg{head: head{ID: id, Type: "protect_quarantine"}, Entries: []protectQuarantineEntry{}}
	for i, e := range es {
		if len(m.Entries) >= maxQuarantineEntries {
			m.More = len(es) - i
			break
		}
		m.Entries = append(m.Entries, protectQuarantineEntry{ID: e.ID, Time: e.Time, Family: e.Family, Group: e.Group, Path: e.Path,
			Size: e.Size, Damaged: e.Damaged, Note: e.Note, Root: true})
	}
	return marshal(m)
}

// protectRestore puts one entry of the helper's quarantine back. The request
// names the entry by its id only; a path never gets as far as the engine. It
// takes the helper's one job slot, so it is refused while a scan or a run goes
// on, and a scan or run is refused while it goes on.
func (h *Handler) protectRestore(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if !quarantineIDRE.MatchString(req.Record) {
		return errReply(id, CodeBadRequest, "record is the id of a quarantine entry")
	}
	j, ctx, e := h.begin(c, OpProtectRestore, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	r, err := h.cfg.Engine.ProtectRestore(ctx, p, req.Record, req.DryRun)
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownMove))
	}
	m := protectRestoreDoneMsg{head: head{ID: id, Type: "protect_restore_done"}, Record: req.Record, DryRun: req.DryRun, Done: r.Done,
		Reason: r.Reason, Line: r.Line, Restored: r.Restored, Left: r.Left}
	if m.Restored == nil {
		m.Restored = []string{}
	}
	if m.Left == nil {
		m.Left = []string{}
	}
	return marshal(m)
}
