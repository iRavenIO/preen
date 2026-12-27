package helper

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/launchd"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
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
	// Capabilities name the parts of the protocol past the first version that
	// this helper answers: "protect" for the Protection ops, "firewall" for the
	// fw ops, "monitor" for the monitor_ ops and "data" for the data_ ops.
	Capabilities []string `json:"capabilities"`
}

// monitorHelloMsg tells the monitor who the helper is and which programs are
// Preen's own, so that the monitor lets Preen itself open held files.
type monitorHelloMsg struct {
	head
	Protocol    int      `json:"protocol"`
	Build       string   `json:"build"`
	Team        string   `json:"team"`
	Identifiers []string `json:"identifiers"`
}

// monitorVerdictMsg answers monitor_check. Family is there only for malware and
// unwanted.
type monitorVerdictMsg struct {
	head
	Verdict string `json:"verdict"`
	Rules   string `json:"rules"`
	Family  string `json:"family,omitempty"`
}

// monitorStatusMsg is what the app is told about the monitor.
type monitorStatusMsg struct {
	head
	Connected bool   `json:"connected"`
	Build     string `json:"build"`
	State     string `json:"state"`
	Gaps      uint64 `json:"gaps"`
	// Missed counts the files that were not checked since the monitor connected.
	Missed uint64 `json:"missed"`
	// FoundSeq rises with every change of the list monitor_found gives.
	FoundSeq uint64 `json:"found_seq"`
}

// monitorFoundMsg is the list of what the checks found.
type monitorFoundMsg struct {
	head
	Seq   uint64      `json:"seq"`
	Items []foundItem `json:"items"`
	// More counts the findings that are not among the items.
	More uint64 `json:"more"`
}

// foundItem is one finding. The times are Unix seconds, 0 for never.
type foundItem struct {
	ID          string `json:"id"`
	Path        string `json:"path"`
	Family      string `json:"family"`
	Group       string `json:"group"`
	Severity    string `json:"severity"`
	Source      string `json:"source"`
	Description string `json:"description"`
	SHA256      string `json:"sha256"`
	Held        bool   `json:"held"`
	Kept        bool   `json:"kept"`
	KeptLasts   bool   `json:"kept_lasts"`
	Found       int64  `json:"found"`
	LastStopped int64  `json:"last_stopped"`
	Stopped     uint64 `json:"stopped"`
	// Started says the program ran before its check ended. By is "file",
	// "team" or "cdhash".
	Started bool   `json:"started"`
	By      string `json:"by"`
	// Moved says the file left Path and is somewhere else; only the choices
	// monitor_keep and monitor_forget are taken then. Path stays where it was
	// found; MovedTo is where it is now, left out when that is not known.
	Moved   bool   `json:"moved,omitempty"`
	MovedTo string `json:"moved_to,omitempty"`
}

// identityMsg names one version of a file, as the monitor names it.
type identityMsg struct {
	Dev       int64  `json:"dev"`
	Ino       uint64 `json:"ino"`
	Size      int64  `json:"size"`
	CtimeSec  int64  `json:"ctime_sec"`
	CtimeNsec int64  `json:"ctime_nsec"`
}

func identityOfMsg(f scan.FileID) identityMsg {
	return identityMsg{Dev: int64(f.Dev), Ino: f.Ino, Size: f.Size, CtimeSec: f.CtimeSec, CtimeNsec: f.CtimeNsec}
}

type heldFile struct {
	Path string `json:"path"`
	identityMsg
	Family string `json:"family"`
}

func heldFileOf(e *heldEntry) heldFile {
	return heldFile{Path: e.path, identityMsg: identityOfMsg(e.file), Family: e.family}
}

// The pushes to the monitor.
type monitorTableMsg struct {
	Type     string            `json:"type"`
	Rules    string            `json:"rules"`
	Teams    map[string]string `json:"teams"`
	CDHashes map[string]string `json:"cdhashes"`
	Held     []heldFile        `json:"held"`
	Kept     []identityMsg     `json:"kept"`
	Part     int               `json:"part"`
	Last     bool              `json:"last"`
}

func newTableMsg(rules uint64, part int) *monitorTableMsg {
	return &monitorTableMsg{Type: "monitor_table", Rules: fmt.Sprintf("%016x", rules), Teams: map[string]string{},
		CDHashes: map[string]string{}, Held: []heldFile{}, Kept: []identityMsg{}, Part: part}
}

func holdMsg(e *heldEntry) []byte {
	return marshal(struct {
		Type string `json:"type"`
		heldFile
	}{"monitor_hold", heldFileOf(e)})
}

func releaseMsg(f scan.FileID) []byte {
	return marshal(struct {
		Type string `json:"type"`
		identityMsg
	}{"monitor_release", identityOfMsg(f)})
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
	// The fields of an item of the applications module, by which the relay links
	// an app to its parts: where the app's bundle is, which part this is and how it
	// was tied, the labels of the system jobs the root plan stops, how the bundle
	// is signed and by whom, and the identity of the bundle (device, inode,
	// creation time). All are left out when empty, and none is sent for an item of
	// another module. No team id is ever sent.
	AppPath   string   `json:"app_path,omitempty"`
	Part      string   `json:"part,omitempty"`
	Match     string   `json:"match,omitempty"`
	Stops     []string `json:"stops,omitempty"`
	Signature string   `json:"signature,omitempty"`
	SignedBy  string   `json:"signed_by,omitempty"`
	Dev       uint64   `json:"dev,omitempty"`
	Ino       uint64   `json:"ino,omitempty"`
	Birth     string   `json:"birth,omitempty"`
	// The fields of a plug-in (module extensions), all left out of every other
	// item: the name shown, the kind, the version, the identifier and who
	// signed it. They come from files of strangers, so they are cut.
	Label      string `json:"label,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Version    string `json:"version,omitempty"`
	Identifier string `json:"identifier,omitempty"`
	Developer  string `json:"developer,omitempty"`
}

// MaxItemStops is the most job labels one item carries.
const MaxItemStops = 50

func itemOf(id string, it scanner.Item) itemMsg {
	m := itemMsg{head: head{ID: id, Type: "item"}, Session: it.Session, Item: it.ID, Path: it.Path, Rule: it.RuleID,
		Module: it.Module, Group: it.Group, Title: it.Title, Risk: string(it.Risk), Size: it.SizeOnDisk, Nominal: it.NominalSize,
		Partial: it.Partial, Blocked: it.Blocked, BlockedBy: it.BlockedBy, App: it.App, AppName: it.AppName,
		// No root item is preselected.
		Preselect: false}
	if !it.LastUsed.IsZero() {
		m.LastUsed = it.LastUsed.UTC().Format(time.RFC3339)
	}
	if it.Module == "applications" {
		m.addApp(it)
	}
	if it.Module == scanner.ExtensionsModule {
		m.Label, m.Kind = clipTo(it.Label, MaxFieldBytes), clipTo(it.Kind, MaxFieldBytes)
		m.Version, m.Identifier = clipTo(it.Version, MaxFieldBytes), clipTo(it.Identifier, MaxFieldBytes)
		m.Developer = clipTo(it.Developer, MaxFieldBytes)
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
	// Apps has one entry per accepted bundle of the applications module, so that
	// the relay can compare the root plan with what it linked at plan time. It is
	// left out for a plan with no such bundle.
	Apps []planAppBody `json:"apps,omitempty"`
}

// planAppBody is one accepted bundle of a root plan: the app's id, the item, the
// bundle's path and identity (as on the item message) and the labels of the
// system jobs this plan stops for it, at most MaxItemStops, each a valid label.
type planAppBody struct {
	App   string   `json:"app"`
	Item  string   `json:"item"`
	Path  string   `json:"path"`
	Dev   uint64   `json:"dev"`
	Ino   uint64   `json:"ino"`
	Birth string   `json:"birth,omitempty"`
	Stops []string `json:"stops,omitempty"`
}

func planAppOf(it scanner.Item) planAppBody {
	b := planAppBody{App: clipTo(it.App, MaxFieldBytes), Item: it.ID, Path: clipTo(it.Path, MaxFieldBytes), Dev: it.Identity.Dev, Ino: it.Identity.Ino}
	if !it.Identity.Birth.IsZero() {
		b.Birth = it.Identity.Birth.UTC().Format(time.RFC3339Nano)
	}
	for _, l := range it.Stops {
		if len(b.Stops) >= MaxItemStops || launchd.ValidLabel(l) != nil {
			continue
		}
		b.Stops = append(b.Stops, l)
	}
	return b
}

func planReadyOf(id string, rp *engine.RootPlan) planReadyMsg {
	m := planReadyMsg{head: head{ID: id, Type: "plan_ready"}, Items: rp.Items, Bytes: rp.Bytes, Digest: rp.Digest,
		Expires: rp.Expires.UTC().Format(time.RFC3339), Accepted: []acceptedBody{}, Refused: []refusedBody{}, Dry: []lineBody{}}
	if rp.Plan != nil {
		m.Plan = rp.Plan.ID
		for _, a := range rp.Plan.Accepted {
			m.Accepted = append(m.Accepted, acceptedBody{Item: a.Item.ID, Path: a.Item.Path, Title: a.Item.Title,
				Size: a.Item.SizeOnDisk, Restore: restoreOf(a.Restore)})
			if plan.IsBundle(a.Item) {
				m.Apps = append(m.Apps, planAppOf(a.Item))
			}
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

// wifiForgetDoneMsg is the answer of wifi_forget: one state of package wifi
// for each name of the request, in its order.
type wifiForgetDoneMsg struct {
	head
	States []string `json:"states"`
}

// maintenanceDoneMsg is the answer of maintenance_run: a state of package
// maintain, and the reason "spotlight-off" when that is why it was refused.
type maintenanceDoneMsg struct {
	head
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// snapshotsDeleteDoneMsg is the answer of snapshots_delete: one state for each
// date of the request, in its order.
type snapshotsDeleteDoneMsg struct {
	head
	States []string `json:"states"`
}

// btmResetDoneMsg is the answer of btm_reset. Outcome is done, failed (the
// tool never started: nothing changed), unknown (the tool started and did not
// end with status 0, so it may have done part of the work), refused (macOS did
// not allow it) or would_run (a dry run). Exit is the tool's status: 0 for done, -1 when it did not run or was
// stopped, never 0 for unknown. Message is the reason in words and the first line of the tool's
// error output.
type btmResetDoneMsg struct {
	head
	DryRun  bool   `json:"dry_run"`
	Outcome string `json:"outcome"`
	Exit    int    `json:"exit_code"`
	Message string `json:"message"`
}

// The outcomes of btm_reset.
const (
	BTMDone     = "done"
	BTMFailed   = "failed"
	BTMUnknown  = "unknown"
	BTMRefused  = "refused"
	BTMWouldRun = "would_run"
)

func btmResetDoneOf(id string, dry bool, r root.Result) btmResetDoneMsg {
	m := btmResetDoneMsg{head: head{ID: id, Type: "btm_reset_done"}, DryRun: dry, Exit: -1, Message: clip(r.Detail)}
	if len(r.Runs) > 0 {
		m.Exit = r.Runs[len(r.Runs)-1].Exit
	}
	switch {
	case r.State == root.StateWould:
		m.Outcome = BTMWouldRun
		m.Message = clip(strings.Join(r.Steps, "; "))
	case r.State == root.StateDone:
		m.Outcome, m.Exit = BTMDone, 0
	case r.State == root.StateFailed && r.Reason == root.ReasonResetRefused:
		m.Outcome = BTMRefused
	case r.State == root.StateFailed && r.Reason == root.ReasonOutcomeUnknown:
		m.Outcome = BTMUnknown
		if m.Exit == 0 {
			m.Exit = -1
		}
	default:
		m.Outcome = BTMFailed
		if m.Message == "" {
			m.Message = r.Reason
		}
	}
	return m
}

func marshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		// Every message type is made of strings, numbers and lists: it cannot fail.
		b, _ = json.Marshal(errorMsg{head: head{Type: "error"}, Code: CodeFailed, Message: "the reply could not be made"})
	}
	return b
}

// The bounds of the replies of the startup ops.
const (
	// MaxStartupRows is the most rows one startup_rows reply holds.
	MaxStartupRows = 1000
	// MaxStartupNotes is the most notes of one startup_rows reply, and
	// MaxFieldBytes the longest string of a row or a note.
	MaxStartupNotes = 50
	MaxFieldBytes   = 1024
	// MaxStartupReplyBytes is the most bytes one startup_rows reply holds, as
	// it is sent (JSON). A snapshot that would be larger is too-large, whatever
	// its rows. The relay reads the same number.
	MaxStartupReplyBytes = 4 << 20
)

// addApp adds the fields of an item of the applications module. The identity is
// the bundle's: for a bundle its own, for a part the app's bundle as the scan saw
// it. A job label that is not a valid label, and any label past the 50th, is
// dropped; the item is then marked blocked as unreadable ("a job label of the
// app cannot be named safely"), so that no bundle goes to root with a stop list
// that is not the whole list.
func (m *itemMsg) addApp(it scanner.Item) {
	m.AppPath = clipTo(it.AppPath, MaxFieldBytes)
	m.Part = clipTo(it.Part, MaxFieldBytes)
	m.Match = clipTo(it.Match, MaxFieldBytes)
	m.Signature = clipTo(it.Signature, MaxFieldBytes)
	m.SignedBy = clipTo(it.SignedBy, MaxFieldBytes)
	id := it.AppIdentity
	if id.Ino == 0 && it.Part == "bundle" {
		id = it.Identity
	}
	if id.Ino != 0 {
		m.Dev, m.Ino = id.Dev, id.Ino
		if !id.Birth.IsZero() {
			m.Birth = id.Birth.UTC().Format(time.RFC3339Nano)
		}
	}
	dropped := false
	for _, l := range it.Stops {
		if len(m.Stops) >= MaxItemStops || launchd.ValidLabel(l) != nil {
			dropped = true
			continue
		}
		m.Stops = append(m.Stops, l)
	}
	if dropped && m.Blocked == "" {
		m.Blocked, m.BlockedBy = scanner.BlockedUnreadable, "a job label of the app cannot be named safely"
	}
}

// clipTo makes a string fit: valid text, no control characters, at most n bytes.
func clipTo(s string, n int) string {
	s = strings.ToValidUTF8(s, "?")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// startupRowBody is one row of startup_rows. It is written out field by field
// (the row of package root is not marshalled as it is), so that a field added
// there is not sent by accident. It holds nothing of a plist beyond what the
// rows of the person's own list show, and no team id.
type startupRowBody struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Scope         string   `json:"scope"`
	Label         string   `json:"label"`
	Plist         string   `json:"plist,omitempty"`
	State         string   `json:"state"`
	Detail        string   `json:"detail,omitempty"`
	App           string   `json:"app,omitempty"`
	AppName       string   `json:"app_name,omitempty"`
	Match         string   `json:"match,omitempty"`
	GoneApp       string   `json:"gone_app,omitempty"`
	Program       string   `json:"program,omitempty"`
	ProgramHidden bool     `json:"program_hidden,omitempty"`
	ProgramState  string   `json:"program_state"`
	Enabled       string   `json:"enabled"`
	Loaded        string   `json:"loaded"`
	LoadedFrom    string   `json:"loaded_from,omitempty"`
	Running       string   `json:"running"`
	PID           int      `json:"pid,omitempty"`
	Broken        bool     `json:"broken"`
	BrokenWhy     string   `json:"broken_why,omitempty"`
	Signature     string   `json:"signature,omitempty"`
	SignedBy      string   `json:"signed_by,omitempty"`
	Change        string   `json:"change"`
	WhyNot        string   `json:"why_not,omitempty"`
	Locks         []string `json:"locks,omitempty"`
	Actions       []string `json:"actions"`
	NoAction      string   `json:"no_action,omitempty"`
	OneWay        bool     `json:"one_way,omitempty"`
}

type startupRowsMsg struct {
	head
	Snapshot string           `json:"snapshot"`
	Rows     []startupRowBody `json:"rows"`
	Notes    []string         `json:"notes"`
}

func startupRowOf(r root.StartupRow) startupRowBody {
	c := func(s string) string { return clipTo(s, MaxFieldBytes) }
	b := startupRowBody{ID: c(r.ID), Kind: c(r.Kind), Scope: c(r.Scope), Label: c(r.Label), Plist: c(r.Plist), State: c(r.State),
		Detail: c(r.Detail), App: c(r.App), AppName: c(r.AppName), Match: c(r.Match), GoneApp: c(r.GoneApp), Program: c(r.Program),
		ProgramHidden: r.ProgramHidden, ProgramState: c(r.ProgramState), Enabled: c(r.Enabled), Loaded: c(r.Loaded),
		LoadedFrom: c(r.LoadedFrom), Running: c(r.Running), PID: r.PID, Broken: r.Broken, BrokenWhy: c(r.BrokenWhy),
		Signature: c(r.Signature), SignedBy: c(r.SignedBy), Change: c(r.Change), WhyNot: c(r.WhyNot), NoAction: c(r.NoAction), OneWay: r.OneWay,
		Actions: []string{}}
	for _, l := range r.Locks {
		b.Locks = append(b.Locks, c(l))
	}
	for _, a := range r.Actions {
		b.Actions = append(b.Actions, c(a))
	}
	return b
}

// startupRowsOf makes the reply of a snapshot. The notes are the snapshot's, then
// one for what makes the list of installed apps incomplete.
func startupRowsOf(id string, v root.StartupView) startupRowsMsg {
	m := startupRowsMsg{head: head{ID: id, Type: "startup_rows"}, Snapshot: clipTo(v.ID, MaxIDLen), Rows: make([]startupRowBody, 0, len(v.Rows)), Notes: []string{}}
	for _, r := range v.Rows {
		m.Rows = append(m.Rows, startupRowOf(r))
	}
	notes := append([]string(nil), v.Notes...)
	for _, why := range v.IndexIncomplete {
		notes = append(notes, "The list of installed apps is not complete: "+why)
	}
	for _, n := range notes {
		if len(m.Notes) >= MaxStartupNotes {
			break
		}
		m.Notes = append(m.Notes, clipTo(n, MaxFieldBytes))
	}
	return m
}

type startupAfterBody struct {
	Enabled string `json:"enabled"`
	Loaded  string `json:"loaded"`
	Running string `json:"running"`
}

type startupRestoreBody struct {
	Available bool  `json:"available"`
	Bytes     int64 `json:"bytes"`
	Entries   int   `json:"entries"`
}

// startupDoneMsg ends a startup_change. Records and Restore are set for a
// removal that moved something; Moved and Steps say which files and, for a dry
// run, what would be done. RowID, Snapshot and DryRun echo the request, so that
// a reply for another row or another kind of run is told from this one.
type startupDoneMsg struct {
	head
	Action   string              `json:"action"`
	Snapshot string              `json:"snapshot"`
	RowID    string              `json:"row_id"`
	DryRun   bool                `json:"dry_run"`
	State    string              `json:"state"`
	Reason   string              `json:"reason"`
	Detail   string              `json:"detail"`
	Row      startupAfterBody    `json:"row"`
	Records  []string            `json:"records,omitempty"`
	Restore  *startupRestoreBody `json:"restore,omitempty"`
	Moved    []string            `json:"moved,omitempty"`
	Steps    []string            `json:"steps,omitempty"`
	Stopped  bool                `json:"stopped,omitempty"`
}

func startupDoneOf(id string, req Request, r root.StartupResult) startupDoneMsg {
	c := func(s string) string { return clipTo(s, MaxFieldBytes) }
	m := startupDoneMsg{head: head{ID: id, Type: "startup_done"}, Action: req.Action, Snapshot: req.Snapshot, RowID: req.Row, DryRun: req.DryRun,
		State: c(r.State), Reason: c(r.Reason), Detail: clipTo(r.Detail, 2048),
		Row:     startupAfterBody{Enabled: c(r.After.Enabled), Loaded: c(r.After.Loaded), Running: c(r.After.Running)},
		Stopped: r.Stopped}
	for _, x := range r.Steps {
		m.Steps = append(m.Steps, c(x))
	}
	if req.Action != "remove" {
		return m
	}
	for _, x := range r.Records {
		m.Records = append(m.Records, c(x))
	}
	for _, x := range r.Moved {
		m.Moved = append(m.Moved, c(x))
	}
	if r.Restore != nil {
		m.Restore = &startupRestoreBody{Available: r.Restore.Available, Bytes: r.Restore.Bytes, Entries: r.Restore.Entries}
	}
	return m
}
