// Package helper is the request handler of preen-helper, the program launchd
// runs as root (root helper design sections 5, 10 and 13). It decodes the
// messages of the app, checks who sent them and calls the root engine. It
// never runs a command, never takes a path to act on (only ids of its own
// scans, plans and moves) and never returns file content.
//
// The handler is pure Go. The transport (XPC in the real program, a pipe in
// tests) hands it the bytes of a message and a Peer: who sent it, as the
// system knows it, never as the message says.
package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"gitlab.com/koushamad/preen/core/firewall"
	"gitlab.com/koushamad/preen/core/nethist"
)

// ProtocolVersion is the version of the protocol of this file.
const ProtocolVersion = 1

// Bounds of a request (design section 10). A message over MaxMessage, a string
// over MaxString, a NUL byte, or a list over its bound is bad-request and
// nothing runs.
const (
	MaxMessage = 64 << 10
	MaxString  = 1024
	MaxIDs     = 2000
	// MaxIDLen is the longest id (session, plan, move, request, item, row).
	MaxIDLen = 64
	// MaxModules is the most modules one scan names, and MaxApps the most
	// bundle ids one privacy read names.
	MaxModules = 16
	MaxApps    = 200
	// MaxBundleID is the longest bundle id.
	MaxBundleID = 155
)

// The operations (design section 10). Moves and Finish are added to the design's
// table: the Done screen needs the ids of what root moved, and a hand-over that
// stopped is finished by the engine's Finish.
const (
	OpHello         = "hello"
	OpScan          = "scan"
	OpCancel        = "cancel"
	OpPlan          = "plan"
	OpExecute       = "execute"
	OpStartup       = "startup"
	OpStartupChange = "startup_change"
	OpRestore       = "restore"
	OpFinish        = "finish"
	OpMoves         = "moves"
	OpFree          = "free"
	// OpBTMReset resets macOS's background items list with sfltool resetbtm. It
	// takes dry_run and nothing else: no verb, path or argument comes from a
	// client.
	OpBTMReset = "btm_reset"
	OpRead     = "read"
	OpExit     = "exit"
	// The Protection ops (phase 2, section 10): a scan as root, a plan of
	// the picked findings by their ids, and its run. No path or pid is taken.
	OpProtectScan    = "protect_scan"
	OpProtectPlan    = "protect_plan"
	OpProtectExecute = "protect_execute"
	// OpNetSnapshot is the connections of every process now (phase 3, section
	// 9). It takes no field: no path, pid or filter comes from a client.
	OpNetSnapshot = "net_snapshot"
	// The network history ops (phase 3, section 12.4). net_live is the state of
	// the recording with the requests after the client's last seq; net_history
	// is one page of an app's requests; net_history_clear empties the store.
	// They take no path or command: the store's folder is the helper's own.
	OpNetLive         = "net_live"
	OpNetHistory      = "net_history"
	OpNetHistoryClear = "net_history_clear"
	// The firewall ops (phase 4, section 6). fw_list reads the rules;
	// fw_change adds, replaces or removes one rule; fw_enable turns the
	// firewall on or off; fw_lists turns a built-in list on or off. The helper
	// writes the rule set itself from its own rule file: no pf text, path or
	// argument comes from a client.
	OpFwList   = "fw_list"
	OpFwChange = "fw_change"
	OpFwEnable = "fw_enable"
	OpFwLists  = "fw_lists"
	// The list ops (phase 4, section 17.4). fw_list_add saves a person's own
	// list from its name, action and names, in parts when it does not fit one
	// message; fw_list_remove removes one; fw_list_names gives the names of a
	// list, in parts; fw_category turns every list of a category on or off;
	// fw_log is one page of the blocked requests of the history store. None
	// takes a path: the lists folder is the helper's own.
	OpFwListAdd    = "fw_list_add"
	OpFwListRemove = "fw_list_remove"
	OpFwListNames  = "fw_list_names"
	OpFwCategory   = "fw_category"
	OpFwLog        = "fw_log"
	// fw_rule_set turns one rule on or off by its id (rule_id); an off rule
	// is kept and shown but enforces nothing.
	OpFwRuleSet = "fw_rule_set"
)

// Bounds of the list ops. A part of fw_list_add holds at most MaxIDs names;
// MaxListParts parts hold the most names a list may have.
const (
	MaxListParts = firewall.MaxUserListNames
	maxListName  = 253
	maxFilter    = 64
)

// The changes of fw_change.
const (
	FwAdd     = "add"
	FwReplace = "replace"
	FwRemove  = "remove"
)

// Error codes (design section 10, plus Failed, Unsupported, ConfirmMismatch and
// Cancelled).
const (
	CodeBadRequest      = "bad-request"
	CodeBusy            = "busy"
	CodeNotAdmin        = "not-admin"
	CodeNoPerson        = "no-person"
	CodeOlderThanBefore = "older-than-before"
	CodeNoAccess        = "no-access"
	CodeUnsigned        = "unsigned"
	CodeUnknownSession  = "unknown-session"
	CodeUnknownPlan     = "unknown-plan"
	CodeUnknownMove     = "unknown-move"
	CodePlanExpired     = "plan-expired"
	CodePlanUsed        = "plan-used"
	CodeTooLarge        = "too-large"
	CodeConfirmMismatch = "confirm-mismatch"
	CodeScanNotFinished = "scan-not-finished"
	CodeUnsupported     = "unsupported"
	// CodeUnknownSnapshot and CodeUnknownRow are the codes of a startup change
	// that names a snapshot that is not the person's, is unknown or has
	// expired, or a row that is not in it.
	CodeUnknownSnapshot = "unknown-snapshot"
	CodeUnknownRow      = "unknown-row"
	// CodeUnknownFinding is a protect_plan that names an id that is not a
	// finding of its scan.
	CodeUnknownFinding   = "unknown-finding"
	CodeCancelled        = "cancelled"
	CodeFailed           = "failed"
	codeUnknownOpMessage = "unknown op"
)

// The reads of op read.
const (
	ReadProcesses     = "processes"
	ReadDaemonStates  = "daemon-states"
	ReadPrivacySystem = "privacy-system"
)

// Request is a decoded, checked request. Only the fields of its op are set.
type Request struct {
	// ID is the client's own id for the request. Every event and the reply of
	// it carry it back. It is optional.
	ID string
	Op string

	Modules   []string
	Session   string
	Plan      string
	Run       string
	Target    string // cancel: the id of the request to cancel
	Items     []string
	Confirmed map[string]bool
	// DryRun is set for execute, startup_change and restore (required there).
	DryRun bool
	// Confirm is what the client echoes as proof it showed the plan: the digest
	// of an execute, the move id of a real restore or finish. It is not an
	// authorization (see Handler).
	Confirm  string
	Record   string
	Snapshot string
	Row      string
	Action   string
	Read     string
	Apps     []string
	// Names asks net_snapshot for the host names the helper holds (phase 3,
	// section 10). No other op takes it.
	Names bool
	// The fields of the firewall ops. Change is add, replace or remove; Rule
	// is the rule of add and replace, decoded strictly but not checked (the
	// firewall service checks it); RuleID is the id of remove; List is a
	// built-in list; On is the new state of fw_enable and fw_lists.
	Change string
	Rule   *firewall.Rule
	RuleID string
	List   string
	On     bool
	// The fields of the history ops. After is the last seq the client holds
	// (net_live); App is an app key, Before a cursor ("" for the newest) and
	// Limit the most requests of a page (net_history).
	After  uint64
	App    string
	Before string
	Limit  int
	// The fields of the list ops. Name is the name of a new list, Action
	// (shared with startup_change) is block or allow there, Domains are the
	// names of one part, Part counts from 0 and Last ends the list. Category
	// is one of firewall.Categories; Filter is "", "rules", "cat:<category>" or
	// "list:<id>". List names a built-in list or a person's own.
	Name     string
	Domains  []string
	Part     int
	Last     bool
	Category string
	Filter   string
}

// Error is a refusal with a code of the protocol.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func bad(format string, a ...any) *Error {
	return &Error{Code: CodeBadRequest, Message: fmt.Sprintf(format, a...)}
}

// fields of the union of all requests. A field a request does not use is an
// error, not an ignored value: unknown fields are refused, and so are fields
// that belong to another op.
type wire struct {
	ID        *string          `json:"id"`
	Op        *string          `json:"op"`
	Modules   *[]string        `json:"modules"`
	Session   *string          `json:"session"`
	Plan      *string          `json:"plan"`
	Run       *string          `json:"run"`
	Request   *string          `json:"request"`
	Items     *[]string        `json:"items"`
	Confirmed *map[string]bool `json:"confirmed"`
	DryRun    *bool            `json:"dry_run"`
	Confirm   *string          `json:"confirm"`
	Record    *string          `json:"record"`
	Snapshot  *string          `json:"snapshot"`
	Row       *string          `json:"row"`
	Action    *string          `json:"action"`
	Read      *string          `json:"read"`
	Apps      *[]string        `json:"apps"`
	Names     *bool            `json:"names"`
	Change    *string          `json:"change"`
	Rule      *json.RawMessage `json:"rule"`
	RuleID    *string          `json:"rule_id"`
	List      *string          `json:"list"`
	On        *bool            `json:"on"`
	After     *uint64          `json:"after"`
	App       *string          `json:"app"`
	Before    *string          `json:"before"`
	Limit     *int             `json:"limit"`
	Name      *string          `json:"name"`
	Domains   *[]string        `json:"domains"`
	Part      *int             `json:"part"`
	Last      *bool            `json:"last"`
	Category  *string          `json:"category"`
	Filter    *string          `json:"filter"`
}

// spec says which fields an op takes. Required ones must be present.
type spec struct {
	required []string
	optional []string
}

var specs = map[string]spec{
	OpHello:           {},
	OpScan:            {required: []string{"modules"}},
	OpCancel:          {}, // exactly one of session, run, request: checked below
	OpPlan:            {required: []string{"session", "items"}, optional: []string{"confirmed"}},
	OpExecute:         {required: []string{"plan", "dry_run"}, optional: []string{"confirm"}},
	OpStartup:         {},
	OpStartupChange:   {required: []string{"snapshot", "row", "action", "dry_run"}, optional: []string{"confirm"}},
	OpRestore:         {required: []string{"record", "dry_run"}, optional: []string{"confirm"}},
	OpFinish:          {required: []string{"record", "dry_run"}, optional: []string{"confirm"}},
	OpMoves:           {},
	OpFree:            {},
	OpBTMReset:        {required: []string{"dry_run"}},
	OpRead:            {required: []string{"read"}, optional: []string{"apps"}},
	OpExit:            {},
	OpProtectScan:     {},
	OpProtectPlan:     {required: []string{"session", "items"}},
	OpProtectExecute:  {required: []string{"plan", "dry_run"}, optional: []string{"confirm"}},
	OpNetSnapshot:     {optional: []string{"names"}},
	OpNetLive:         {required: []string{"after"}},
	OpNetHistory:      {required: []string{"app", "before", "limit"}},
	OpNetHistoryClear: {},
	OpFwList:          {},
	OpFwChange:        {required: []string{"change"}, optional: []string{"rule", "rule_id"}}, // checked below by change
	OpFwEnable:        {required: []string{"on"}},
	OpFwLists:         {required: []string{"list", "on"}},
	OpFwListAdd:       {required: []string{"name", "action", "domains", "part", "last"}},
	OpFwListRemove:    {required: []string{"list"}},
	OpFwListNames:     {required: []string{"list", "part"}},
	OpFwCategory:      {required: []string{"category", "on"}},
	OpFwLog:           {required: []string{"before", "limit", "filter"}},
	OpFwRuleSet:       {required: []string{"rule_id", "on"}},
}

// Ops lists the ops the protocol knows, sorted.
func Ops() []string {
	out := make([]string, 0, len(specs))
	for k := range specs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Decode checks and decodes one request. It refuses a message over 64 KiB, one
// that is not exactly one JSON object, a duplicate key, an unknown op, an
// unknown field, a field that belongs to another op, a missing or null required
// field, a wrong type, a string over 1,024 bytes (ids over 64), a NUL byte,
// invalid UTF-8, more than 2,000 ids, and a module or bundle id of the wrong
// shape. A request names no path, command, argument, user id, pid, home, log
// place or environment: there is no field for one.
func Decode(raw []byte) (Request, *Error) {
	if len(raw) == 0 || len(raw) > MaxMessage {
		return Request{}, bad("a message is 1 to %d bytes", MaxMessage)
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return Request{}, bad("a message holds no NUL byte")
	}
	if !utf8.Valid(raw) {
		return Request{}, bad("a message is UTF-8")
	}
	keys, err := topKeys(raw)
	if err != nil {
		return Request{}, bad("%v", err)
	}
	var w wire
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return Request{}, bad("%v", err)
	}
	if w.Op == nil {
		return Request{}, bad("op is missing")
	}
	op := *w.Op
	sp, ok := specs[op]
	if !ok {
		return Request{}, bad("%s", codeUnknownOpMessage)
	}
	allowed := map[string]bool{"id": true, "op": true}
	for _, f := range sp.required {
		allowed[f] = true
	}
	for _, f := range sp.optional {
		allowed[f] = true
	}
	if op == OpCancel {
		allowed["session"], allowed["run"], allowed["request"] = true, true, true
	}
	for _, k := range keys {
		if !allowed[k] {
			return Request{}, bad("the field %q does not belong to %s", k, op)
		}
	}
	for _, f := range sp.required {
		if !has(keys, f) || isNull(&w, f) {
			return Request{}, bad("the field %q is missing", f)
		}
	}
	r := Request{Op: op}
	if e := r.fill(&w); e != nil {
		return Request{}, e
	}
	if op == OpCancel {
		n := 0
		for _, s := range []string{r.Session, r.Run, r.Target} {
			if s != "" {
				n++
			}
		}
		if n != 1 {
			return Request{}, bad("cancel names exactly one of session, run and request")
		}
	}
	if op == OpFwChange {
		if e := r.fwChange(keys, &w); e != nil {
			return Request{}, e
		}
	}
	return r, nil
}

func has(keys []string, k string) bool {
	for _, x := range keys {
		if x == k {
			return true
		}
	}
	return false
}

func isNull(w *wire, f string) bool {
	switch f {
	case "modules":
		return w.Modules == nil
	case "session":
		return w.Session == nil
	case "plan":
		return w.Plan == nil
	case "items":
		return w.Items == nil
	case "dry_run":
		return w.DryRun == nil
	case "record":
		return w.Record == nil
	case "snapshot":
		return w.Snapshot == nil
	case "row":
		return w.Row == nil
	case "action":
		return w.Action == nil
	case "read":
		return w.Read == nil
	case "change":
		return w.Change == nil
	case "rule":
		return w.Rule == nil
	case "rule_id":
		return w.RuleID == nil
	case "list":
		return w.List == nil
	case "on":
		return w.On == nil
	case "after":
		return w.After == nil
	case "app":
		return w.App == nil
	case "before":
		return w.Before == nil
	case "limit":
		return w.Limit == nil
	case "name":
		return w.Name == nil
	case "domains":
		return w.Domains == nil
	case "part":
		return w.Part == nil
	case "last":
		return w.Last == nil
	case "category":
		return w.Category == nil
	case "filter":
		return w.Filter == nil
	}
	return false
}

// topKeys reads the keys of the one top-level JSON object, refusing a
// duplicate key, anything that is not an object, and any data after it.
func topKeys(raw []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	t, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("not JSON: %v", err)
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("a message is one JSON object")
	}
	var keys []string
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("not JSON: %v", err)
		}
		k, ok := kt.(string)
		if !ok {
			return nil, fmt.Errorf("a key is a string")
		}
		if seen[k] {
			return nil, fmt.Errorf("the field %q is given twice", k)
		}
		seen[k] = true
		keys = append(keys, k)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, fmt.Errorf("not JSON: %v", err)
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("not JSON: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("data after the object")
	}
	return keys, nil
}

func (r *Request) fill(w *wire) *Error {
	str := func(name string, p *string, limit int) (string, *Error) {
		if p == nil {
			return "", nil
		}
		if len(*p) > limit {
			return "", bad("%s is over %d bytes", name, limit)
		}
		if strings.IndexByte(*p, 0) >= 0 {
			return "", bad("%s holds a NUL byte", name)
		}
		return *p, nil
	}
	id := func(name string, p *string, optional bool) (string, *Error) {
		s, e := str(name, p, MaxIDLen)
		if e != nil || p == nil {
			return s, e
		}
		if s == "" {
			if optional {
				return "", nil
			}
			return "", bad("%s is empty", name)
		}
		if !idText(s) {
			return "", bad("%s has a character an id does not have", name)
		}
		return s, nil
	}
	var e *Error
	if r.ID, e = id("id", w.ID, true); e != nil {
		return e
	}
	if r.Session, e = id("session", w.Session, false); e != nil {
		return e
	}
	if r.Plan, e = id("plan", w.Plan, false); e != nil {
		return e
	}
	if r.Run, e = id("run", w.Run, false); e != nil {
		return e
	}
	if r.Target, e = id("request", w.Request, false); e != nil {
		return e
	}
	if r.Record, e = id("record", w.Record, false); e != nil {
		return e
	}
	if r.Snapshot, e = id("snapshot", w.Snapshot, false); e != nil {
		return e
	}
	if r.Row, e = id("row", w.Row, false); e != nil {
		return e
	}
	// The confirmation of a startup change is "<snapshot>/<row>": two ids and a
	// slash.
	if s, e := str("confirm", w.Confirm, 2*MaxIDLen+1); e != nil {
		return e
	} else if w.Confirm != nil {
		if s != "" && !idText(s) {
			return bad("confirm has a character an id does not have")
		}
		r.Confirm = s
	}
	if r.Action, e = str("action", w.Action, MaxString); e != nil {
		return e
	}
	if r.Op == OpFwListAdd {
		if r.Action != firewall.ListBlock && r.Action != firewall.ListAllow {
			return bad("action is block or allow")
		}
	} else if w.Action != nil && r.Action != "disable" && r.Action != "enable" && r.Action != "remove" {
		return bad("action is disable, enable or remove")
	}
	if r.Read, e = str("read", w.Read, MaxString); e != nil {
		return e
	}
	if r.Read != "" && r.Read != ReadProcesses && r.Read != ReadDaemonStates && r.Read != ReadPrivacySystem {
		return bad("read is processes, daemon-states or privacy-system")
	}
	if w.DryRun != nil {
		r.DryRun = *w.DryRun
	}
	if w.Names != nil {
		r.Names = *w.Names
	}
	if r.Change, e = str("change", w.Change, MaxString); e != nil {
		return e
	}
	if w.Change != nil && r.Change != FwAdd && r.Change != FwReplace && r.Change != FwRemove {
		return bad("change is add, replace or remove")
	}
	if r.RuleID, e = id("rule_id", w.RuleID, false); e != nil {
		return e
	}
	if w.List != nil {
		if !listText(*w.List) && !firewall.IsBuiltinID(*w.List) && !firewall.IsUserListID(*w.List) {
			return bad("list is 1 to 32 lower-case letters, a built-in list or the id of your own list")
		}
		r.List = *w.List
	}
	if w.Name != nil {
		if err := firewall.CheckUserListName(*w.Name); err != nil {
			return bad("name is 1 to %d characters on one line", firewall.MaxUserListName)
		}
		r.Name = *w.Name
	}
	if w.Domains != nil {
		if len(*w.Domains) > MaxIDs {
			return bad("a part holds at most %d names", MaxIDs)
		}
		r.Domains = make([]string, 0, len(*w.Domains))
		for _, d := range *w.Domains {
			if c, ok := firewall.CanonicalName(d); !ok || c != d || len(d) > maxListName {
				return bad("a name is a plain host name in lower case")
			}
			r.Domains = append(r.Domains, d)
		}
	}
	if w.Part != nil {
		if *w.Part < 0 || *w.Part >= MaxListParts {
			return bad("part is 0 to %d", MaxListParts-1)
		}
		r.Part = *w.Part
	}
	if w.Last != nil {
		r.Last = *w.Last
	}
	if w.Category != nil {
		if !firewall.IsCategory(*w.Category) {
			return bad("category is security, ads, content, geography or custom")
		}
		r.Category = *w.Category
	}
	if w.Filter != nil {
		if !FilterOK(*w.Filter) {
			return bad("filter is \"\", rules, cat:<category> or list:<id>")
		}
		r.Filter = *w.Filter
	}
	if w.On != nil {
		r.On = *w.On
	}
	if w.After != nil {
		r.After = *w.After
	}
	if w.App != nil {
		if len(*w.App) == 0 || len(*w.App) > MaxHistoryApp || hasControl(*w.App) {
			return bad("app is 1 to %d bytes without control characters", MaxHistoryApp)
		}
		r.App = *w.App
	}
	if w.Before != nil {
		if len(*w.Before) > MaxHistoryCursor || hasControl(*w.Before) {
			return bad("before is at most %d bytes without control characters", MaxHistoryCursor)
		}
		r.Before = *w.Before
	}
	if w.Limit != nil {
		if *w.Limit < 1 || *w.Limit > nethist.MaxPage {
			return bad("limit is 1 to %d", nethist.MaxPage)
		}
		r.Limit = *w.Limit
	}
	if w.Rule != nil {
		rule, err := decodeRule(*w.Rule)
		if err != nil {
			return bad("rule is not a rule: %v", err)
		}
		r.Rule = &rule
	}
	if w.Modules != nil {
		if len(*w.Modules) == 0 || len(*w.Modules) > MaxModules {
			return bad("modules holds 1 to %d names", MaxModules)
		}
		for _, m := range *w.Modules {
			if !moduleText(m) {
				return bad("a module id is lower-case letters, digits and hyphens, at most 32")
			}
			r.Modules = append(r.Modules, m)
		}
	}
	if w.Items != nil {
		if len(*w.Items) > MaxIDs {
			return bad("more than %d ids", MaxIDs)
		}
		for _, it := range *w.Items {
			if len(it) > MaxIDLen || !idText(it) {
				return bad("an item id is 1 to %d plain characters", MaxIDLen)
			}
			r.Items = append(r.Items, it)
		}
	}
	if w.Confirmed != nil {
		if len(*w.Confirmed) > MaxIDs {
			return bad("more than %d ids", MaxIDs)
		}
		r.Confirmed = make(map[string]bool, len(*w.Confirmed))
		for k, v := range *w.Confirmed {
			if len(k) > MaxIDLen || !idText(k) {
				return bad("an item id is 1 to %d plain characters", MaxIDLen)
			}
			r.Confirmed[k] = v
		}
	}
	if w.Apps != nil {
		if len(*w.Apps) > MaxApps {
			return bad("more than %d bundle ids", MaxApps)
		}
		for _, a := range *w.Apps {
			if !bundleText(a) {
				return bad("a bundle id is letters, digits, dots and hyphens, at most %d", MaxBundleID)
			}
			r.Apps = append(r.Apps, a)
		}
	}
	return nil
}

// fwChange checks the fields of fw_change against its change: add and
// replace take a rule and no rule_id, remove takes a rule_id and no rule, and
// a new rule has no id. A field given as null counts as given.
func (r *Request) fwChange(keys []string, w *wire) *Error {
	switch r.Change {
	case FwAdd, FwReplace:
		if has(keys, "rule_id") {
			return bad("the field %q does not belong to %s", "rule_id", r.Change)
		}
		if w.Rule == nil {
			return bad("the field %q is missing", "rule")
		}
		if r.Change == FwAdd && r.Rule.ID != "" {
			return bad("a new rule has no id")
		}
	case FwRemove:
		if has(keys, "rule") {
			return bad("the field %q does not belong to %s", "rule", r.Change)
		}
		if w.RuleID == nil {
			return bad("the field %q is missing", "rule_id")
		}
	}
	return nil
}

// decodeRule reads one JSON object into a rule: no unknown field and no data
// after the object. It does not check the values.
func decodeRule(raw []byte) (firewall.Rule, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var rule firewall.Rule
	if err := dec.Decode(&rule); err != nil {
		return firewall.Rule{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return firewall.Rule{}, fmt.Errorf("data after the object")
	}
	return rule, nil
}

// FilterOK says whether f is a filter of fw_log: "", "rules",
// "cat:<category>" or "list:<id>" of a built-in list or a person's own.
func FilterOK(f string) bool {
	if len(f) > maxFilter {
		return false
	}
	if f == "" || f == "rules" {
		return true
	}
	if c, ok := strings.CutPrefix(f, "cat:"); ok {
		return firewall.IsCategory(c)
	}
	if id, ok := strings.CutPrefix(f, "list:"); ok {
		return firewall.IsBuiltinID(id) || firewall.IsUserListID(id)
	}
	return false
}

// listText says whether s is 1 to 32 lower-case letters.
func listText(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

// idText says whether s is 1 or more characters of the printable ASCII range
// that ids are made of. It excludes the quote and the backslash.
func idText(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c >= 0x7f || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

func moduleText(s string) bool {
	if s == "" || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func bundleText(s string) bool {
	if s == "" || len(s) > MaxBundleID {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
