package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/launchd"
	"github.com/iRavenIO/preen/core/scanner"
)

// The shapes of what the helper sends, as the app passes them to serve in
// root_event and root_reply. Each is decoded strictly: an unknown field, a
// wrong type, a field of the wrong size or a value outside its list is
// refused, and nothing of the message is passed on as it came. What the window
// gets is built from these structs, field by field.

const (
	// maxHelperMsg is the most bytes one event or reply of the helper may have.
	maxHelperMsg = 512 << 10
	// maxHelperStr is the longest string of a message (a path of the Mac).
	maxHelperStr = 4096
	// maxHelperID is the longest id of the helper.
	maxHelperID = 64
	// maxHelperList is the most entries of any list in a message.
	maxHelperList = 5000
	// maxStartupReply is the most bytes a startup_rows reply may have: the
	// helper's own limit (helper.MaxStartupReplyBytes), which serve may not read
	// from package helper. maxStartupRows is its row limit.
	maxStartupReply = 4 << 20
	maxStartupRows  = 1000
)

// hwHead is what every message of the helper has: the id of the request it
// answers when there was one, and its type.
type hwHead struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type hwItem struct {
	hwHead
	Session     string `json:"session"`
	Item        string `json:"item"`
	Path        string `json:"path"`
	Rule        string `json:"rule"`
	Module      string `json:"module"`
	Group       string `json:"group"`
	Title       string `json:"title"`
	Risk        string `json:"risk"`
	Size        int64  `json:"size"`
	Nominal     int64  `json:"nominal_size"`
	Partial     bool   `json:"partial"`
	Blocked     string `json:"blocked"`
	BlockedBy   string `json:"blocked_by"`
	App         string `json:"app"`
	AppName     string `json:"app_name"`
	LastUsed    string `json:"last_used"`
	Preselected bool   `json:"preselected"`

	// The fields of an item of the applications module (part 8, 6.11). They are
	// left out of every other item. AppPath is the logical path of the app's
	// bundle, Part the kind of part (bundle, daemon, ...), Match how it was tied,
	// Stops the labels of the system jobs that the root plan stops (on a bundle),
	// Signature and SignedBy how the bundle is signed. Dev, Ino and Birth are the
	// identity of the item itself as the scan saw it: device, inode and creation
	// time (RFC 3339 with nanoseconds). Serve links a bundle to the person's row by
	// its path and this identity.
	AppPath   string   `json:"app_path"`
	Part      string   `json:"part"`
	Match     string   `json:"match"`
	Stops     []string `json:"stops"`
	Signature string   `json:"signature"`
	SignedBy  string   `json:"signed_by"`
	Dev       uint64   `json:"dev"`
	Ino       uint64   `json:"ino"`
	Birth     string   `json:"birth"`

	// The fields of a plug-in, of the module extensions only.
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Version    string `json:"version"`
	Identifier string `json:"identifier"`
	Developer  string `json:"developer"`
}

type hwGroup struct {
	hwHead
	Session string `json:"session"`
	Group   string `json:"group"`
	Items   int    `json:"items"`
	Size    int64  `json:"size"`
	State   string `json:"state"`
}

type hwNote struct {
	Rule   string `json:"rule"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	Bytes  int64  `json:"bytes"`
}

type hwScanDone struct {
	hwHead
	Session string   `json:"session"`
	Items   int      `json:"items"`
	Bytes   int64    `json:"bytes"`
	Notes   []hwNote `json:"notes"`
}

type hwRestore struct {
	Available  bool   `json:"available"`
	Entries    int    `json:"entries"`
	Bytes      int64  `json:"bytes"`
	Why        string `json:"why"`
	Attributes bool   `json:"attributes"`
}

type hwAccepted struct {
	Item    string     `json:"item"`
	Path    string     `json:"path"`
	Title   string     `json:"title"`
	Size    int64      `json:"size"`
	Restore *hwRestore `json:"restore"`
}

type hwRefused struct {
	Item   string `json:"item"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// hwLine is a line of a run (a result event) and of a dry run (inside
// plan_ready). Record is the id of the helper's own line in root's log for the
// move, when the helper gives one.
type hwLine struct {
	Item    string     `json:"item"`
	Path    string     `json:"path"`
	State   string     `json:"state"`
	Reason  string     `json:"reason"`
	Detail  string     `json:"detail"`
	Bytes   int64      `json:"bytes"`
	DryRun  bool       `json:"dry_run"`
	To      string     `json:"trashed_to"`
	Restore *hwRestore `json:"restore"`
	Record  string     `json:"record"`
}

type hwResult struct {
	hwHead
	hwLine
}

type hwPlanReady struct {
	hwHead
	Plan     string       `json:"plan"`
	Items    int          `json:"items"`
	Bytes    int64        `json:"bytes"`
	Digest   string       `json:"digest"`
	Expires  string       `json:"expires"`
	Accepted []hwAccepted `json:"accepted"`
	Refused  []hwRefused  `json:"refused"`
	Dry      []hwLine     `json:"dry"`
	// Apps says, for each accepted bundle of the applications module, which app
	// it is: serve compares it with its own link.
	Apps []hwApp `json:"apps"`
}

// hwApp is what the helper's plan says of one accepted bundle.
type hwApp struct {
	App   string   `json:"app"`
	Item  string   `json:"item"`
	Path  string   `json:"path"`
	Dev   uint64   `json:"dev"`
	Ino   uint64   `json:"ino"`
	Birth string   `json:"birth"`
	Stops []string `json:"stops"`
}

type hwRunDone struct {
	hwHead
	Plan         string `json:"plan"`
	DryRun       bool   `json:"dry_run"`
	Trashed      int    `json:"trashed"`
	Skipped      int    `json:"skipped"`
	Failed       int    `json:"failed"`
	TrashedBytes int64  `json:"trashed_bytes"`
	Changed      int    `json:"changed"`
	Cancelled    bool   `json:"cancelled"`
}

type hwStats struct {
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

// hwFreeDone has the field names of serve's own free_done, plus the helper's
// id and type.
type hwFreeDone struct {
	hwHead
	State  string   `json:"state"`
	Reason string   `json:"reason"`
	Detail string   `json:"detail"`
	Exit   int      `json:"exit"`
	Before *hwStats `json:"before"`
	After  *hwStats `json:"after"`
}

type hwMove struct {
	Record     string `json:"record"`
	Time       string `json:"time"`
	Path       string `json:"path"`
	TrashedTo  string `json:"trashed_to"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
	Detail     string `json:"detail"`
	Entries    int    `json:"entries"`
	CanRestore bool   `json:"can_restore"`
	CanFinish  bool   `json:"can_finish"`
}

type hwMoves struct {
	hwHead
	Moves []hwMove `json:"moves"`
}

type hwMoveDone struct {
	hwHead
	Record     string   `json:"record"`
	DryRun     bool     `json:"dry_run"`
	State      string   `json:"state"`
	Reason     string   `json:"reason"`
	Detail     string   `json:"detail"`
	Path       string   `json:"path"`
	TrashedTo  string   `json:"trashed_to"`
	Entries    int      `json:"entries"`
	Restorable bool     `json:"restorable"`
	Left       int      `json:"left"`
	Steps      []string `json:"steps"`
}

type hwError struct {
	hwHead
	Code    string `json:"code"`
	Message string `json:"message"`
}

// goNames matches the Go names that a decoding error carries; they are not what
// a reader of the error should be shown.
var goNames = regexp.MustCompile(`Go struct field [A-Za-z0-9]+\.`)

// strictDecode decodes raw into v and refuses an unknown field, a wrong type,
// more than one value and a message over maxHelperMsg.
func strictDecode(raw []byte, v any, limit int) error {
	if len(raw) == 0 {
		return errors.New("the message is empty")
	}
	if len(raw) > limit {
		return fmt.Errorf("the message is over %d bytes", limit)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New(goNames.ReplaceAllString(err.Error(), "field "))
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("data after the message")
	}
	return nil
}

// typeOf reads the type of a message without looking at the rest.
func typeOf(raw []byte) (string, error) {
	if len(raw) == 0 || len(raw) > maxStartupReply {
		return "", fmt.Errorf("a message is 1 to %d bytes", maxStartupReply)
	}
	var h struct {
		Type *string `json:"type"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return "", errors.New("the message is not a JSON object")
	}
	if h.Type == nil || *h.Type == "" {
		return "", errors.New("the message has no type")
	}
	return *h.Type, nil
}

func plainStr(name, s string, max int) error {
	if len(s) > max {
		return fmt.Errorf("%s is over %d bytes", name, max)
	}
	if strings.IndexByte(s, 0) >= 0 {
		return fmt.Errorf("%s holds a NUL byte", name)
	}
	return nil
}

func plainID(name, s string, required bool) error {
	if err := plainStr(name, s, maxHelperID); err != nil {
		return err
	}
	if s == "" {
		if required {
			return fmt.Errorf("%s is missing", name)
		}
		return nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c >= 0x7f || c == '"' || c == '\\' {
			return fmt.Errorf("%s has a character an id does not have", name)
		}
	}
	return nil
}

func plainReq(name, s string, max int) error {
	if s == "" {
		return fmt.Errorf("%s is missing", name)
	}
	return plainStr(name, s, max)
}

func nonNeg(name string, n int64) error {
	if n < 0 {
		return fmt.Errorf("%s is negative", name)
	}
	return nil
}

// firstErr returns the first error of a list of checks.
func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func (m *hwHead) check() error {
	return firstErr(plainID("id", m.ID, false), plainStr("type", m.Type, 32))
}

func (m *hwItem) check() error {
	return firstErr(m.hwHead.check(),
		plainID("session", m.Session, true), plainID("item", m.Item, true),
		plainReq("path", m.Path, maxHelperStr), plainReq("rule", m.Rule, maxHelperStr),
		plainReq("module", m.Module, 64), plainReq("group", m.Group, 64), plainReq("title", m.Title, maxHelperStr),
		plainStr("blocked", m.Blocked, 64), plainStr("blocked_by", m.BlockedBy, maxHelperStr),
		plainStr("app", m.App, maxHelperStr), plainStr("app_name", m.AppName, maxHelperStr),
		plainStr("last_used", m.LastUsed, 64),
		cleanAbs("app_path", m.AppPath, true),
		word("part", m.Part, "", "bundle", "system", "support", "caches", "container", "scripts", "saved-state", "logs", "web-data",
			"launch-agent", "preferences"),
		word("match", m.Match, "", "bundle", "id", "container", "name"),
		plainStr("label", m.Label, maxHelperStr), plainStr("kind", m.Kind, 64), plainStr("version", m.Version, maxHelperStr),
		plainStr("identifier", m.Identifier, maxHelperStr), plainStr("developer", m.Developer, maxHelperStr),
		func() error {
			if m.Module != scanner.ExtensionsModule && m.Label+m.Kind+m.Version+m.Identifier+m.Developer != "" {
				return errors.New("a field of a plug-in on an item of another module")
			}
			return nil
		}(),
		labelList("stops", m.Stops), plainStr("signed_by", m.SignedBy, maxHelperStr),
		func() error {
			// These fields belong to the applications module only.
			if m.Module != applicationsModule && (m.AppPath != "" || m.Part != "" || m.Match != "" || len(m.Stops) > 0 ||
				m.Signature != "" || m.SignedBy != "" || m.Birth != "" || m.Dev != 0 || m.Ino != 0) {
				return errors.New("a field of the applications module on an item of another module")
			}
			return nil
		}(),
		word("signature", m.Signature, "", "apple", "developer-id", "app-store", "ad-hoc", "unsigned", "broken", "unknown"),
		func() error {
			if m.Birth == "" {
				return nil
			}
			if _, err := time.Parse(time.RFC3339Nano, m.Birth); err != nil {
				return errors.New("birth is not a date")
			}
			return nil
		}(),
		nonNeg("size", m.Size), nonNeg("nominal_size", m.Nominal),
		func() error {
			switch m.Risk {
			case "safe", "review", "never-auto":
				return nil
			}
			return fmt.Errorf("risk %q is not safe, review or never-auto", m.Risk)
		}(),
		func() error {
			if m.LastUsed == "" {
				return nil
			}
			if _, err := time.Parse(time.RFC3339, m.LastUsed); err != nil {
				return errors.New("last_used is not a date")
			}
			return nil
		}())
}

func groupStateOK(s string) bool { return s == "ok" || s == "empty" || s == "no-access" }

func (m *hwGroup) check() error {
	if !groupStateOK(m.State) {
		return fmt.Errorf("group state %q is not ok, empty or no-access", m.State)
	}
	return firstErr(m.hwHead.check(), plainID("session", m.Session, true), plainReq("group", m.Group, 64),
		nonNeg("items", int64(m.Items)), nonNeg("size", m.Size))
}

func (m *hwScanDone) check() error {
	if len(m.Notes) > maxHelperList {
		return errors.New("too many notes")
	}
	for _, n := range m.Notes {
		if err := firstErr(plainStr("note rule", n.Rule, maxHelperStr), plainStr("note path", n.Path, maxHelperStr),
			plainReq("note reason", n.Reason, 256), plainStr("note detail", n.Detail, maxHelperStr), nonNeg("note bytes", n.Bytes)); err != nil {
			return err
		}
	}
	return firstErr(m.hwHead.check(), plainID("session", m.Session, true), nonNeg("items", int64(m.Items)), nonNeg("bytes", m.Bytes))
}

func (r *hwRestore) check() error {
	if r == nil {
		return nil
	}
	return firstErr(nonNeg("entries", int64(r.Entries)), nonNeg("restore bytes", r.Bytes), plainStr("restore why", r.Why, maxHelperStr))
}

func lineStateOK(s string) bool { return s == "trashed" || s == "skipped" || s == "failed" }

func (l *hwLine) check() error {
	if !lineStateOK(l.State) {
		return fmt.Errorf("state %q is not trashed, skipped or failed", l.State)
	}
	return firstErr(plainID("item", l.Item, true), plainReq("path", l.Path, maxHelperStr),
		plainStr("reason", l.Reason, 256), plainStr("detail", l.Detail, maxHelperStr),
		plainStr("trashed_to", l.To, maxHelperStr), plainID("record", l.Record, false),
		nonNeg("bytes", l.Bytes), l.Restore.check())
}

func (m *hwResult) check() error { return firstErr(m.hwHead.check(), m.hwLine.check()) }

func (m *hwPlanReady) check() error {
	if len(m.Accepted) > maxHelperList || len(m.Refused) > maxHelperList || len(m.Dry) > maxHelperList || len(m.Apps) > maxHelperList {
		return errors.New("too many entries")
	}
	for i := range m.Apps {
		if err := m.Apps[i].check(); err != nil {
			return err
		}
	}
	if _, err := time.Parse(time.RFC3339, m.Expires); err != nil {
		return errors.New("expires is not a date")
	}
	for i := range m.Accepted {
		a := &m.Accepted[i]
		if err := firstErr(plainID("item", a.Item, true), plainStr("path", a.Path, maxHelperStr),
			plainStr("title", a.Title, maxHelperStr), nonNeg("size", a.Size), a.Restore.check()); err != nil {
			return err
		}
	}
	for i := range m.Refused {
		r := &m.Refused[i]
		if err := firstErr(plainID("item", r.Item, true), plainStr("path", r.Path, maxHelperStr),
			plainReq("reason", r.Reason, 256), plainStr("detail", r.Detail, maxHelperStr)); err != nil {
			return err
		}
	}
	for i := range m.Dry {
		if err := m.Dry[i].check(); err != nil {
			return err
		}
	}
	// The digest is 64 hex characters; it stays inside serve.
	if len(m.Digest) != 64 || strings.Trim(m.Digest, "0123456789abcdef") != "" {
		return errors.New("digest is not 64 hex characters")
	}
	return firstErr(m.hwHead.check(), plainID("plan", m.Plan, true), nonNeg("items", int64(m.Items)), nonNeg("bytes", m.Bytes))
}

func (m *hwRunDone) check() error {
	return firstErr(m.hwHead.check(), plainID("plan", m.Plan, true), nonNeg("trashed", int64(m.Trashed)),
		nonNeg("skipped", int64(m.Skipped)), nonNeg("failed", int64(m.Failed)), nonNeg("trashed_bytes", m.TrashedBytes),
		nonNeg("changed", int64(m.Changed)))
}

func (s *hwStats) check() error {
	if s == nil {
		return nil
	}
	return plainStr("pressure", s.Pressure, 32)
}

func (m *hwFreeDone) check() error {
	switch m.State {
	case "done", "refused", "failed":
	default:
		return fmt.Errorf("free state %q is not done, refused or failed", m.State)
	}
	return firstErr(m.hwHead.check(), plainStr("reason", m.Reason, 256), plainStr("detail", m.Detail, maxHelperStr),
		m.Before.check(), m.After.check())
}

func (m *hwMoves) check() error {
	if len(m.Moves) > maxHelperList {
		return errors.New("too many moves")
	}
	for _, v := range m.Moves {
		if err := firstErr(plainID("record", v.Record, true), plainReq("time", v.Time, 64), plainReq("path", v.Path, maxHelperStr),
			plainStr("trashed_to", v.TrashedTo, maxHelperStr), plainStr("status", v.Status, 64), plainStr("reason", v.Reason, 256),
			plainStr("detail", v.Detail, maxHelperStr), nonNeg("entries", int64(v.Entries))); err != nil {
			return err
		}
		if _, err := time.Parse(time.RFC3339, v.Time); err != nil {
			return errors.New("a move time is not a date")
		}
	}
	return m.hwHead.check()
}

func (m *hwMoveDone) check() error {
	if len(m.Steps) > 64 {
		return errors.New("too many steps")
	}
	for _, st := range m.Steps {
		if err := plainStr("step", st, maxHelperStr); err != nil {
			return err
		}
	}
	return firstErr(m.hwHead.check(), plainID("record", m.Record, true), plainReq("state", m.State, 64),
		plainStr("reason", m.Reason, 256), plainStr("detail", m.Detail, maxHelperStr), plainStr("path", m.Path, maxHelperStr),
		plainStr("trashed_to", m.TrashedTo, maxHelperStr), nonNeg("entries", int64(m.Entries)), nonNeg("left", int64(m.Left)))
}

func (m *hwError) check() error {
	return firstErr(m.hwHead.check(), plainReq("code", m.Code, 64), plainStr("message", m.Message, maxHelperStr))
}

// helperMsg is a decoded message of the helper in one of the known shapes.
type helperMsg struct {
	typ string
	v   any // *hwItem, *hwGroup, *hwScanDone, *hwResult, ...
}

// decodeHelper decodes one message of the helper. The type picks the shape;
// a type that no op sends is refused.
func decodeHelper(raw []byte) (helperMsg, error) {
	typ, err := typeOf(raw)
	if err != nil {
		return helperMsg{}, err
	}
	var v interface {
		check() error
	}
	switch typ {
	case "item":
		v = new(hwItem)
	case "group":
		v = new(hwGroup)
	case "scan_done":
		v = new(hwScanDone)
	case "plan_ready":
		v = new(hwPlanReady)
	case "result":
		v = new(hwResult)
	case "run_done":
		v = new(hwRunDone)
	case "free_done":
		v = new(hwFreeDone)
	case "moves":
		v = new(hwMoves)
	case "restore_done", "finish_done":
		v = new(hwMoveDone)
	case "protect_quarantine":
		v = new(hwProtectQuarantine)
	case "protect_restore_done":
		v = new(hwProtectRestoreDone)
	case "startup_rows":
		v = new(hwStartupRows)
	case "startup_done":
		v = new(hwStartupDone)
	case "wifi_forget_done":
		v = new(hwWifiForgetDone)
	case "maintenance_done":
		v = new(hwMaintenanceDone)
	case "snapshots_delete_done":
		v = new(hwSnapshotsDeleteDone)
	case "btm_reset_done":
		v = new(hwBTMResetDone)
	case "protect_progress":
		v = new(hwProtectProgress)
	case "protect_finding":
		v = new(hwProtectFinding)
	case "protect_scan_done":
		v = new(hwProtectScanDone)
	case "protect_plan":
		v = new(hwProtectPlan)
	case "protect_result":
		v = new(hwProtectResult)
	case "protect_execute_done":
		v = new(hwProtectExecuteDone)
	case "net_snapshot":
		v = new(hwNetSnapshot)
	case "net_cut_done":
		v = new(hwNetCutDone)
	case opNetCuts:
		v = new(hwNetCuts)
	case "agent_follow_done":
		v = new(hwFollowDone)
	case opAgentEvents:
		v = new(hwEvents)
	case fwStateMsgType:
		v = new(hwFwState)
	case opFwAsks:
		v = new(hwFwAsks)
	case hwFwListPartType:
		v = new(hwFwListPart)
	case hwFwListNamesType:
		v = new(hwFwListNames)
	case opFwLog:
		v = new(hwFwLog)
	case opNetLive:
		v = new(hwNetLive)
	case opNetHistory:
		v = new(hwNetHistory)
	case "error":
		v = new(hwError)
	case "ok":
		v = new(hwHead)
	default:
		return helperMsg{}, fmt.Errorf("the type %q is not one the helper sends", typ)
	}
	limit := maxHelperMsg
	if typ == "startup_rows" {
		limit = maxStartupReply
	}
	if typ == "net_snapshot" {
		limit = maxNetReply
	}
	if typ == fwStateMsgType || typ == hwFwListNamesType || typ == opFwLog || typ == opFwAsks {
		limit = maxFwReply
	}
	if err := strictDecode(raw, v, limit); err != nil {
		return helperMsg{}, err
	}
	if err := v.check(); err != nil {
		return helperMsg{}, err
	}
	return helperMsg{typ: typ, v: v}, nil
}

// id is the id the message carries, which the app sets to the call.
func (m helperMsg) id() string {
	switch v := m.v.(type) {
	case *hwItem:
		return v.ID
	case *hwGroup:
		return v.ID
	case *hwScanDone:
		return v.ID
	case *hwResult:
		return v.ID
	case *hwPlanReady:
		return v.ID
	case *hwRunDone:
		return v.ID
	case *hwFreeDone:
		return v.ID
	case *hwNetCutDone:
		return v.ID
	case *hwFollowDone:
		return v.ID
	case *hwEvents:
		return v.ID
	case *hwNetCuts:
		return v.ID
	case *hwMoves:
		return v.ID
	case *hwMoveDone:
		return v.ID
	case *hwProtectQuarantine:
		return v.ID
	case *hwProtectRestoreDone:
		return v.ID
	case *hwError:
		return v.ID
	case *hwStartupRows:
		return v.ID
	case *hwStartupDone:
		return v.ID
	case *hwWifiForgetDone:
		return v.ID
	case *hwMaintenanceDone:
		return v.ID
	case *hwSnapshotsDeleteDone:
		return v.ID
	case *hwBTMResetDone:
		return v.ID
	case *hwProtectProgress:
		return v.ID
	case *hwProtectFinding:
		return v.ID
	case *hwProtectScanDone:
		return v.ID
	case *hwProtectPlan:
		return v.ID
	case *hwProtectResult:
		return v.ID
	case *hwProtectExecuteDone:
		return v.ID
	case *hwNetSnapshot:
		return v.ID
	case *hwFwState:
		return v.ID
	case *hwFwListPart:
		return v.ID
	case *hwFwAsks:
		return v.ID
	case *hwFwListNames:
		return v.ID
	case *hwFwLog:
		return v.ID
	case *hwNetLive:
		return v.ID
	case *hwNetHistory:
		return v.ID
	case *hwHead:
		return v.ID
	}
	return ""
}

// hwStartupRow is one row of startup_rows. Row ids are the helper's own (d1, a1,
// ...); serve makes its own.
type hwStartupRow struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Scope         string   `json:"scope"`
	Label         string   `json:"label"`
	Plist         string   `json:"plist"`
	State         string   `json:"state"`
	Detail        string   `json:"detail"`
	App           string   `json:"app"`
	AppName       string   `json:"app_name"`
	Match         string   `json:"match"`
	GoneApp       string   `json:"gone_app"`
	Program       string   `json:"program"`
	ProgramHidden bool     `json:"program_hidden"`
	ProgramState  string   `json:"program_state"`
	Enabled       string   `json:"enabled"`
	Loaded        string   `json:"loaded"`
	LoadedFrom    string   `json:"loaded_from"`
	Running       string   `json:"running"`
	PID           int      `json:"pid"`
	Broken        bool     `json:"broken"`
	BrokenWhy     string   `json:"broken_why"`
	Signature     string   `json:"signature"`
	SignedBy      string   `json:"signed_by"`
	Change        string   `json:"change"`
	WhyNot        string   `json:"why_not"`
	Locks         []string `json:"locks"`
	Actions       []string `json:"actions"`
	NoAction      string   `json:"no_action"`
	OneWay        bool     `json:"one_way"`
}

type hwStartupRows struct {
	hwHead
	Snapshot string         `json:"snapshot"`
	Rows     []hwStartupRow `json:"rows"`
	Notes    []string       `json:"notes"`
}

type hwStartupAfter struct {
	Enabled string `json:"enabled"`
	Loaded  string `json:"loaded"`
	Running string `json:"running"`
}

type hwStartupRestore struct {
	Available bool  `json:"available"`
	Bytes     int64 `json:"bytes"`
	Entries   int   `json:"entries"`
}

// hwStartupDone ends a startup_change. Snapshot, RowID and DryRun echo the
// request: serve compares them with what it asked.
type hwStartupDone struct {
	hwHead
	Action   string            `json:"action"`
	Snapshot string            `json:"snapshot"`
	RowID    string            `json:"row_id"`
	DryRun   bool              `json:"dry_run"`
	State    string            `json:"state"`
	Reason   string            `json:"reason"`
	Detail   string            `json:"detail"`
	Row      hwStartupAfter    `json:"row"`
	Records  []string          `json:"records"`
	Restore  *hwStartupRestore `json:"restore"`
	Moved    []string          `json:"moved"`
	Steps    []string          `json:"steps"`
	Stopped  bool              `json:"stopped"`
}

func stateWord(name, s string) error {
	switch s {
	case "", "on", "off", "yes", "no", "unknown":
		return nil
	}
	return fmt.Errorf("%s %q is not one of the words of a row", name, s)
}

func strList(name string, list []string, max, each int) error {
	if len(list) > max {
		return fmt.Errorf("%s holds more than %d entries", name, max)
	}
	for _, x := range list {
		if err := plainStr(name, x, each); err != nil {
			return err
		}
	}
	return nil
}

// labelList checks the labels of the jobs to stop: at most launchd's cap, each a
// valid label, none twice.
func labelList(name string, list []string) error {
	if len(list) > 50 {
		return fmt.Errorf("%s holds more than 50 labels", name)
	}
	seen := map[string]bool{}
	for _, l := range list {
		if launchd.ValidLabel(l) != nil {
			return fmt.Errorf("%s holds a label that is not valid", name)
		}
		if seen[l] {
			return fmt.Errorf("%s holds a label twice", name)
		}
		seen[l] = true
	}
	return nil
}

// cleanAbs checks a path field: plain, absolute and clean. An empty path is
// allowed when optional.
func cleanAbs(name, p string, optional bool) error {
	if p == "" && optional {
		return nil
	}
	if err := plainReq(name, p, maxHelperStr); err != nil {
		return err
	}
	if !strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return fmt.Errorf("%s is not an absolute, clean path", name)
	}
	return nil
}

func (a *hwApp) check() error {
	if a.Birth != "" {
		if _, err := time.Parse(time.RFC3339Nano, a.Birth); err != nil {
			return errors.New("birth is not a date")
		}
	}
	return firstErr(plainReq("app", a.App, maxHelperStr), plainID("item", a.Item, true), cleanAbs("path", a.Path, false), labelList("stops", a.Stops))
}

// word says that s is one of the words allowed for the field.
func word(name, s string, allowed ...string) error {
	for _, a := range allowed {
		if s == a {
			return nil
		}
	}
	return fmt.Errorf("%s %q is not one of its words", name, s)
}

func (r *hwStartupRow) check() error {
	// The root engine lists only the plists of the two system folders: a daemon in
	// /Library/LaunchDaemons and an agent in /Library/LaunchAgents, by a clean path.
	switch {
	case r.Kind != "agent" && r.Kind != "daemon":
		return fmt.Errorf("row kind %q is not agent or daemon", r.Kind)
	case path.Clean(r.Plist) != r.Plist || systemFolder(r.Plist) != r.Kind+"s":
		return errors.New("a row's plist is not directly in the folder of its kind")
	}
	for _, l := range r.Locks {
		if err := word("lock", l, lockWords...); err != nil {
			return err
		}
	}
	if err := firstErr(
		word("scope", r.Scope, "system", "all-users"),
		word("state", r.State, "ok", "unreadable"),
		word("match", r.Match, "", "program", "registered", "declared", "declared-several", "id"),
		word("program_state", r.ProgramState, "", "present", "missing", "unknown"),
		word("signature", r.Signature, "", "apple", "developer-id", "app-store", "ad-hoc", "unsigned", "broken", "unknown"),
		word("change", r.Change, "administrator", "nobody", "with-app"),
		func() error {
			if r.WhyNot == "" {
				return nil
			}
			return word("why_not", r.WhyNot, lockWords...)
		}()); err != nil {
		return err
	}
	for _, a := range r.Actions {
		if a != "disable" && a != "enable" && a != "remove" {
			return fmt.Errorf("row action %q is not known", a)
		}
	}
	return firstErr(plainID("row id", r.ID, true), plainStr("scope", r.Scope, 64), plainReq("label", r.Label, maxHelperStr),
		plainStr("plist", r.Plist, maxHelperStr), plainStr("state", r.State, 64), plainStr("detail", r.Detail, maxHelperStr),
		plainStr("app", r.App, maxHelperStr), plainStr("app_name", r.AppName, maxHelperStr), plainStr("match", r.Match, 64),
		plainStr("gone_app", r.GoneApp, maxHelperStr), plainStr("program", r.Program, maxHelperStr),
		plainStr("program_state", r.ProgramState, 64), stateWord("enabled", r.Enabled), stateWord("loaded", r.Loaded),
		stateWord("running", r.Running), plainStr("loaded_from", r.LoadedFrom, maxHelperStr),
		nonNeg("pid", int64(r.PID)), plainStr("broken_why", r.BrokenWhy, maxHelperStr),
		plainStr("signature", r.Signature, 64), plainStr("signed_by", r.SignedBy, maxHelperStr),
		plainStr("change", r.Change, 64), plainStr("why_not", r.WhyNot, 64), plainStr("no_action", r.NoAction, maxHelperStr),
		strList("locks", r.Locks, 32, 64), strList("actions", r.Actions, 8, 16))
}

func (m *hwStartupRows) check() error {
	if len(m.Rows) > maxStartupRows {
		return fmt.Errorf("more than %d rows", maxStartupRows)
	}
	seen, plists := map[string]bool{}, map[string]bool{}
	for i := range m.Rows {
		if err := m.Rows[i].check(); err != nil {
			return err
		}
		if seen[m.Rows[i].ID] {
			return errors.New("a row id was sent twice")
		}
		if plists[m.Rows[i].Plist] {
			return errors.New("two rows have the same plist")
		}
		seen[m.Rows[i].ID], plists[m.Rows[i].Plist] = true, true
	}
	return firstErr(m.hwHead.check(), plainID("snapshot", m.Snapshot, true), strList("notes", m.Notes, 50, maxHelperStr))
}

func (m *hwStartupDone) check() error {
	if m.Action != "disable" && m.Action != "enable" && m.Action != "remove" {
		return fmt.Errorf("action %q is not known", m.Action)
	}
	if m.Restore != nil {
		if err := firstErr(nonNeg("restore bytes", m.Restore.Bytes), nonNeg("restore entries", int64(m.Restore.Entries))); err != nil {
			return err
		}
	}
	for _, id := range m.Records {
		if err := plainID("record", id, true); err != nil {
			return err
		}
	}
	return firstErr(m.hwHead.check(), plainID("snapshot", m.Snapshot, true), plainID("row_id", m.RowID, true),
		word("state", m.State, "done", "refused", "failed", "would"), plainStr("reason", m.Reason, 256), plainStr("detail", m.Detail, maxHelperStr),
		stateWord("enabled", m.Row.Enabled), stateWord("loaded", m.Row.Loaded), stateWord("running", m.Row.Running),
		strList("records", m.Records, 16, 64), strList("moved", m.Moved, 16, maxHelperStr), strList("steps", m.Steps, 64, maxHelperStr))
}
