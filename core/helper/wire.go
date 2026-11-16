package helper

import (
	"encoding/json"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The messages the helper sends: events before the reply of a long request, and
// one reply for every request. Each carries the request's id when it had one.
// An event or a reply holds paths of the scan (so that the window can show
// them), sizes, states and words. It never holds file content.

type head struct {
	ID   string `json:"id,omitempty"`
	Type string `json:"type"`
}

type errorMsg struct {
	head
	Code    string `json:"code"`
	Message string `json:"message"`
}

type personBody struct {
	UID   uint32 `json:"uid"`
	Admin bool   `json:"admin"`
}

type helloMsg struct {
	head
	Protocol int        `json:"protocol"`
	Build    string     `json:"build"`
	Bundle   string     `json:"bundle"`
	Floor    string     `json:"floor"`
	Status   string     `json:"status"` // "ok" or "older-than-before"
	Person   personBody `json:"person"`
	Access   Access     `json:"access"`
}

type itemMsg struct {
	head
	Session   string `json:"session"`
	Item      string `json:"item"`
	Path      string `json:"path"`
	Rule      string `json:"rule"`
	Module    string `json:"module"`
	Group     string `json:"group"`
	Title     string `json:"title"`
	Risk      string `json:"risk"`
	Size      int64  `json:"size"`
	Nominal   int64  `json:"nominal_size"`
	Partial   bool   `json:"partial,omitempty"`
	Blocked   string `json:"blocked,omitempty"`
	BlockedBy string `json:"blocked_by,omitempty"`
	App       string `json:"app,omitempty"`
	AppName   string `json:"app_name,omitempty"`
	LastUsed  string `json:"last_used,omitempty"`
	Preselect bool   `json:"preselected"`
}

func itemOf(id string, it scanner.Item) itemMsg {
	m := itemMsg{head: head{ID: id, Type: "item"}, Session: it.Session, Item: it.ID, Path: it.Path, Rule: it.RuleID,
		Module: it.Module, Group: it.Group, Title: it.Title, Risk: string(it.Risk), Size: it.SizeOnDisk, Nominal: it.NominalSize,
		Partial: it.Partial, Blocked: it.Blocked, BlockedBy: it.BlockedBy, App: it.App, AppName: it.AppName,
		// No root item is preselected in this version (design 6.4).
		Preselect: false}
	if !it.LastUsed.IsZero() {
		m.LastUsed = it.LastUsed.UTC().Format(time.RFC3339)
	}
	return m
}

type groupMsg struct {
	head
	Session string `json:"session"`
	Group   string `json:"group"`
	Items   int    `json:"items"`
	Size    int64  `json:"size"`
	State   string `json:"state"`
}

type noteMsg struct {
	Rule   string `json:"rule"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
}

type scanDoneMsg struct {
	head
	Session string    `json:"session"`
	Items   int       `json:"items"`
	Bytes   int64     `json:"bytes"`
	Notes   []noteMsg `json:"notes"`
}

type restoreBody struct {
	Available  bool   `json:"available"`
	Entries    int    `json:"entries"`
	Bytes      int64  `json:"bytes"`
	Why        string `json:"why,omitempty"`
	Attributes bool   `json:"attributes"`
}

func restoreOf(f *plan.RestoreFacts) *restoreBody {
	if f == nil {
		return nil
	}
	return &restoreBody{Available: f.Available, Entries: f.Entries, Bytes: f.Bytes, Why: f.Why, Attributes: f.Attributes}
}

type acceptedBody struct {
	Item    string       `json:"item"`
	Path    string       `json:"path"`
	Title   string       `json:"title"`
	Size    int64        `json:"size"`
	Restore *restoreBody `json:"restore,omitempty"`
}

type refusedBody struct {
	Item   string `json:"item"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

type lineBody struct {
	Item    string       `json:"item"`
	Path    string       `json:"path"`
	State   string       `json:"state"`
	Reason  string       `json:"reason,omitempty"`
	Detail  string       `json:"detail,omitempty"`
	Bytes   int64        `json:"bytes"`
	DryRun  bool         `json:"dry_run"`
	To      string       `json:"trashed_to,omitempty"`
	Restore *restoreBody `json:"restore,omitempty"`
	// Record is the id of the move in root's log (what moves lists and restore
	// takes), set only for an item that was really moved.
	Record string `json:"record,omitempty"`
}

func lineOf(r executor.Result) lineBody {
	return lineBody{Item: r.ItemID, Path: r.Path, State: string(r.State), Reason: r.Reason, Detail: r.Detail, Bytes: r.Bytes,
		DryRun: r.DryRun, To: r.TrashedTo, Restore: restoreOf(r.Restore), Record: r.MoveID}
}

type resultMsg struct {
	head
	lineBody
}

type planReadyMsg struct {
	head
	Plan     string         `json:"plan"`
	Items    int            `json:"items"`
	Bytes    int64          `json:"bytes"`
	Digest   string         `json:"digest"`
	Expires  string         `json:"expires"`
	Accepted []acceptedBody `json:"accepted"`
	Refused  []refusedBody  `json:"refused"`
	Dry      []lineBody     `json:"dry"`
}

func planReadyOf(id string, rp *engine.RootPlan) planReadyMsg {
	m := planReadyMsg{head: head{ID: id, Type: "plan_ready"}, Items: rp.Items, Bytes: rp.Bytes, Digest: rp.Digest,
		Expires: rp.Expires.UTC().Format(time.RFC3339), Accepted: []acceptedBody{}, Refused: []refusedBody{}, Dry: []lineBody{}}
	if rp.Plan != nil {
		m.Plan = rp.Plan.ID
		for _, a := range rp.Plan.Accepted {
			m.Accepted = append(m.Accepted, acceptedBody{Item: a.Item.ID, Path: a.Item.Path, Title: a.Item.Title,
				Size: a.Item.SizeOnDisk, Restore: restoreOf(a.Restore)})
		}
		for _, r := range rp.Plan.Rejected {
			m.Refused = append(m.Refused, refusedBody{Item: r.ItemID, Path: r.Path, Reason: string(r.Reason), Detail: r.Detail})
		}
	}
	for _, r := range rp.Dry {
		m.Dry = append(m.Dry, lineOf(r))
	}
	return m
}

type runDoneMsg struct {
	head
	Plan         string `json:"plan"`
	DryRun       bool   `json:"dry_run"`
	Trashed      int    `json:"trashed"`
	Skipped      int    `json:"skipped"`
	Failed       int    `json:"failed"`
	TrashedBytes int64  `json:"trashed_bytes"`
	Changed      int    `json:"changed"`
	Cancelled    bool   `json:"cancelled,omitempty"`
}

type moveBody struct {
	Record     string `json:"record"`
	Time       string `json:"time"`
	Path       string `json:"path"`
	TrashedTo  string `json:"trashed_to,omitempty"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Entries    int    `json:"entries"`
	CanRestore bool   `json:"can_restore"`
	CanFinish  bool   `json:"can_finish"`
}

type movesMsg struct {
	head
	Moves []moveBody `json:"moves"`
}

func movesOf(id string, list []root.MoveInfo) movesMsg {
	m := movesMsg{head: head{ID: id, Type: "moves"}, Moves: []moveBody{}}
	for _, v := range list {
		m.Moves = append(m.Moves, moveBody{Record: v.ID, Time: v.Time.UTC().Format(time.RFC3339), Path: v.Path, TrashedTo: v.TrashedTo,
			Status: v.Status, Reason: v.Reason, Detail: v.Detail, Entries: v.Entries, CanRestore: v.CanRestore, CanFinish: v.CanFinish})
	}
	return m
}

type moveDoneMsg struct {
	head
	Record     string   `json:"record"`
	DryRun     bool     `json:"dry_run"`
	State      string   `json:"state"`
	Reason     string   `json:"reason,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	Path       string   `json:"path,omitempty"`
	TrashedTo  string   `json:"trashed_to,omitempty"`
	Entries    int      `json:"entries"`
	Restorable bool     `json:"restorable"`
	Left       int      `json:"left"`
	Steps      []string `json:"steps"`
}

// statsBody is the memory picture of one moment: the fields and names of
// package serve's, so that a relay can pass free_done through.
type statsBody struct {
	Installed  uint64 `json:"installed"`
	App        uint64 `json:"app"`
	Wired      uint64 `json:"wired"`
	Compressed uint64 `json:"compressed"`
	Cached     uint64 `json:"cached"`
	Free       uint64 `json:"free"`
	Used       uint64 `json:"used"`
	SwapUsed   uint64 `json:"swap_used"`
	SwapTotal  uint64 `json:"swap_total"`
	Pressure   string `json:"pressure"`
	PageSize   uint64 `json:"page_size"`
}

func statsPtr(s *memory.Stats) *statsBody {
	if s == nil {
		return nil
	}
	return &statsBody{Installed: s.Installed, App: s.App, Wired: s.Wired, Compressed: s.Compressed, Cached: s.Cached,
		Free: s.Free, Used: s.Used, SwapUsed: s.SwapUsed, SwapTotal: s.SwapTotal, Pressure: s.Pressure, PageSize: s.PageSize}
}

// freeDoneMsg ends a free. The fields are those of package serve's free_done
// (state, reason, detail, exit, before, after); the request's id is the head's
// id, which a relay sets as request_id. State is done, refused or failed; Exit
// is the exit status of the command, or -1 when it did not run.
type freeDoneMsg struct {
	head
	State  string     `json:"state"`
	Reason string     `json:"reason,omitempty"`
	Detail string     `json:"detail,omitempty"`
	Exit   int        `json:"exit"`
	Before *statsBody `json:"before,omitempty"`
	After  *statsBody `json:"after,omitempty"`
}

func freeDoneOf(id string, r memory.FreeResult) freeDoneMsg {
	return freeDoneMsg{head: head{ID: id, Type: "free_done"}, State: r.State, Reason: r.Reason, Detail: clip(r.Detail), Exit: r.Exit,
		Before: statsPtr(r.Before), After: statsPtr(r.After)}
}

func marshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		// Every message type is made of strings, numbers and lists: it cannot fail.
		b, _ = json.Marshal(errorMsg{head: head{Type: "error"}, Code: CodeFailed, Message: "the reply could not be made"})
	}
	return b
}
