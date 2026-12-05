package helper

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gitlab.com/koushamad/preen/core/firewall"
	"gitlab.com/koushamad/preen/core/nethist"
	"gitlab.com/koushamad/preen/core/netview"
	"gitlab.com/koushamad/preen/core/root"
)

// Firewall is what the handler needs; *firewall.Service satisfies it.
type Firewall interface {
	View() (firewall.View, error)
	Add(ctx context.Context, r firewall.Rule) (firewall.View, error)
	Replace(ctx context.Context, r firewall.Rule) (firewall.View, error)
	Remove(ctx context.Context, id string) (firewall.View, error)
	Enable(ctx context.Context, on bool) (firewall.View, error)
	SetList(ctx context.Context, id string, on bool) (firewall.View, error)
	AddListPart(ctx context.Context, owner string, part int, last bool, name, action string, domains []string) (firewall.View, string, bool, error)
	RemoveList(ctx context.Context, id string) (firewall.View, error)
	ListNames(id string) ([]string, firewall.ListInfo, error)
	SetCategory(ctx context.Context, category string, on bool) (firewall.View, error)
	SetRule(ctx context.Context, id string, on bool) (firewall.View, error)
}

// The fixed texts of the firewall ops. The error of a file that could not be
// read or written can hold a path; it goes to the helper's log only.
const (
	fwStateType       = "fw_state"
	fwUnavailableText = "the firewall is not available"
	fwReadText        = "the firewall rules could not be read"
	fwSaveText        = "the firewall rules could not be saved"
	fwFailedText      = "the firewall change failed"
)

// fwRuleMsg is one rule with what the rule set made of it.
type fwRuleMsg struct {
	ID        string        `json:"id"`
	Action    string        `json:"action"`
	Kind      string        `json:"kind"`
	Value     string        `json:"value"`
	Direction string        `json:"direction"`
	App       *firewall.App `json:"app,omitempty"`
	Note      string        `json:"note,omitempty"`
	Off       bool          `json:"off,omitempty"`
	Until     int64         `json:"until,omitempty"`
	Enforced  bool          `json:"enforced"`
	Reason    string        `json:"reason,omitempty"`
}

// fwListMsg is one list: whether it is on, and its data. Without data,
// available is false, the texts are empty and the numbers 0. A person's own
// list has builtin false, the category custom, and the time it was added as
// its version. A geography list names its country; it has no data, so its
// domains and version are 0, and it is available when the country table is.
type fwListMsg struct {
	ID        string `json:"id"`
	On        bool   `json:"on"`
	Available bool   `json:"available"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	Licence   string `json:"licence"`
	Domains   int    `json:"domains"`
	Version   int64  `json:"version"`
	Category  string `json:"category"`
	Action    string `json:"action"`
	Builtin   bool   `json:"builtin"`
	Default   bool   `json:"default"`
	Country   string `json:"country,omitempty"`
}

// maxGeoBlocked is the most places one fw_state names.
const maxGeoBlocked = 400

// fwGeoMsg is one place the firewall blocks: a country by its code, or a city
// by its CC/Name value with its point when the city table has one.
type fwGeoMsg struct {
	Kind    string   `json:"kind"`
	Code    string   `json:"code,omitempty"`
	Value   string   `json:"value,omitempty"`
	Name    string   `json:"name"`
	Country string   `json:"country,omitempty"`
	Lon     *float64 `json:"lon,omitempty"`
	Lat     *float64 `json:"lat,omitempty"`
}

// The replies of the list ops that are not fw_state.
const (
	fwListPartType  = "fw_list_part"
	fwListNamesType = "fw_list_names"
	fwLogType       = "fw_log"
	// fwNamesPart is how many names one fw_list_names reply holds: at most
	// 253 bytes each, they stay well within MaxNetReplyBytes.
	fwNamesPart = 1500
)

// fwListPartMsg says that a part of fw_list_add, not the last, was taken.
type fwListPartMsg struct {
	head
	Part int `json:"part"`
}

// fwListNamesMsg is one part of the names of a list.
type fwListNamesMsg struct {
	head
	List    string   `json:"list"`
	Name    string   `json:"name"`
	Source  string   `json:"source"`
	Licence string   `json:"licence"`
	Version int64    `json:"version"`
	Count   int      `json:"count"`
	Part    int      `json:"part"`
	Last    bool     `json:"last"`
	Domains []string `json:"domains"`
}

// fwLogMsg is one page of blocked requests, newest first.
type fwLogMsg struct {
	head
	netview.LogPage
}

// fwStateMsg is the one reply of the four firewall ops.
type fwStateMsg struct {
	head
	Enabled   bool        `json:"enabled"`
	Engine    string      `json:"engine"`
	Active    bool        `json:"active"`
	Rules     []fwRuleMsg `json:"rules"`
	Lists     []fwListMsg `json:"lists"`
	Cut       bool        `json:"cut"`
	Truncated bool        `json:"truncated"`
	Error     string      `json:"error,omitempty"`
	// GeoBlocked is the places a block rule that is on or a geography list
	// blocks, while the firewall is on.
	GeoBlocked []fwGeoMsg `json:"geo_blocked,omitempty"`
}

// fwList answers op fw_list: the rules, the lists and the state of pf. It
// passed the gate of every op and takes no job slot, so it answers while a
// scan or a run goes on. It runs no program.
func (h *Handler) fwList(c *Conn, p root.Person, req Request) []byte {
	if h.cfg.Firewall == nil {
		return errReply(req.ID, CodeUnsupported, fwUnavailableText)
	}
	v, err := h.cfg.Firewall.View()
	if err != nil {
		return errOf(req.ID, h.fwErr(req.Op, err))
	}
	return fwStateReply(req.ID, v)
}

// fwChange answers fw_change, fw_enable, fw_lists, fw_rule_set and the list
// ops that change the rules. Each takes the one slot
// of a scan or a run, so while one goes on it is busy. The change does not
// follow the cancel of the job or the end of the connection: once started, pf
// is set to its end. The Touch ID check is the window's; the helper checks the
// signed app and the administrator, as for every op.
func (h *Handler) fwChange(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if h.cfg.Firewall == nil {
		return errReply(id, CodeUnsupported, fwUnavailableText)
	}
	j, ctx, e := h.begin(c, req.Op, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	ctx = context.WithoutCancel(ctx)
	fw := h.cfg.Firewall
	var v firewall.View
	var err error
	switch req.Op {
	case OpFwEnable:
		v, err = fw.Enable(ctx, req.On)
	case OpFwLists:
		v, err = fw.SetList(ctx, req.List, req.On)
	case OpFwListRemove:
		v, err = fw.RemoveList(ctx, req.List)
	case OpFwCategory:
		v, err = fw.SetCategory(ctx, req.Category, req.On)
	case OpFwRuleSet:
		v, err = fw.SetRule(ctx, req.RuleID, req.On)
	case OpFwListAdd:
		// The parts of one list are the connection's: a part from another
		// connection is a gap.
		var done bool
		v, _, done, err = fw.AddListPart(ctx, fmt.Sprintf("%p", c), req.Part, req.Last, req.Name, req.Action, req.Domains)
		if err == nil && !done {
			return marshal(fwListPartMsg{head: head{ID: id, Type: fwListPartType}, Part: req.Part})
		}
	default:
		switch req.Change {
		case FwAdd:
			v, err = fw.Add(ctx, *req.Rule)
		case FwReplace:
			v, err = fw.Replace(ctx, *req.Rule)
		case FwRemove:
			v, err = fw.Remove(ctx, req.RuleID)
		default:
			return errReply(id, CodeBadRequest, "change is add, replace or remove")
		}
	}
	if err != nil {
		return errOf(id, h.fwErr(req.Op, err))
	}
	return fwStateReply(id, v)
}

// fwErr maps an error of the firewall service to a code. A file that could not
// be read or written gets a fixed text; the real error goes to the log.
func (h *Handler) fwErr(op string, err error) *Error {
	switch {
	case errors.Is(err, firewall.ErrClosed):
		return &Error{CodeBusy, "the helper is leaving"}
	case errors.Is(err, firewall.ErrNoRule):
		return &Error{CodeBadRequest, "no such rule"}
	case errors.Is(err, firewall.ErrNoList):
		return &Error{CodeBadRequest, "no such list"}
	case errors.Is(err, firewall.ErrLoad):
		h.logf("%s: %v", op, err)
		return &Error{CodeFailed, fwReadText}
	case errors.Is(err, firewall.ErrSave):
		h.logf("%s: %v", op, err)
		return &Error{CodeFailed, fwSaveText}
	case strings.HasPrefix(err.Error(), "firewall: "):
		// A rule or list the store refused: its text is about the request.
		return &Error{CodeBadRequest, strings.TrimPrefix(err.Error(), "firewall: ")}
	}
	h.logf("%s: %v", op, err)
	return &Error{CodeFailed, fwFailedText}
}

// fwStateReply makes the fw_state reply within MaxNetReplyBytes: a larger one
// keeps half its rules, again, until it fits, and says truncated.
func fwStateReply(id string, v firewall.View) []byte {
	status := make(map[string]firewall.RuleStatus, len(v.Status))
	for _, s := range v.Status {
		status[s.ID] = s
	}
	m := fwStateMsg{head: head{ID: id, Type: fwStateType}, Enabled: v.State.Enabled, Engine: "pf", Active: v.Active,
		Rules: make([]fwRuleMsg, 0, len(v.State.Rules)), Lists: []fwListMsg{}, Cut: v.Cut, Error: clip(v.ApplyError)}
	for _, r := range v.State.Rules {
		s := status[r.ID]
		m.Rules = append(m.Rules, fwRuleMsg{ID: r.ID, Action: string(r.Action), Kind: string(r.Kind), Value: r.Value,
			Direction: string(r.Direction), App: r.App, Note: r.Note, Off: r.Off, Until: r.Until, Enforced: s.Enforced, Reason: s.Reason})
	}
	for _, l := range firewall.Catalogue() {
		info := v.Lists[l.ID]
		m.Lists = append(m.Lists, fwListMsg{ID: l.ID, On: v.State.ListOn(l.ID), Available: info.Available, Name: info.Name,
			Source: info.Source, Licence: info.Licence, Domains: info.Domains, Version: info.Version,
			Category: l.Category, Action: firewall.ListBlock, Builtin: true, Default: l.Default, Country: l.Country})
	}
	for i, u := range v.UserLists {
		if i == firewall.MaxUserLists {
			break
		}
		m.Lists = append(m.Lists, fwListMsg{ID: u.ID, On: v.State.ListOn(u.ID), Available: true, Name: u.Name,
			Domains: u.Domains, Version: u.Added, Category: firewall.CategoryCustom, Action: u.Action, Default: true})
	}
	for i, g := range v.GeoBlocked {
		if i == maxGeoBlocked {
			break
		}
		gm := fwGeoMsg{Kind: string(g.Kind), Code: g.Code, Value: g.Value, Name: g.Name, Country: g.Country}
		if g.HasPoint {
			lon, lat := g.Lon, g.Lat
			gm.Lon, gm.Lat = &lon, &lat
		}
		m.GeoBlocked = append(m.GeoBlocked, gm)
	}
	out := marshal(m)
	for len(out) > MaxNetReplyBytes && len(m.Rules) > 0 {
		m.Rules = m.Rules[:len(m.Rules)/2]
		m.Truncated = true
		out = marshal(m)
	}
	return out
}

// fwListNames answers fw_list_names: one part of the names of a list, in
// their sorted order. It takes no job slot, as fw_list.
func (h *Handler) fwListNames(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if h.cfg.Firewall == nil {
		return errReply(id, CodeUnsupported, fwUnavailableText)
	}
	names, info, err := h.cfg.Firewall.ListNames(req.List)
	if err != nil {
		return errOf(id, h.fwErr(req.Op, err))
	}
	from := req.Part * fwNamesPart
	if from > len(names) || from == len(names) && from > 0 {
		return errReply(id, CodeBadRequest, "the list has no such part")
	}
	to := min(from+fwNamesPart, len(names))
	return marshal(fwListNamesMsg{head: head{ID: id, Type: fwListNamesType}, List: req.List, Name: info.Name,
		Source: info.Source, Licence: info.Licence, Version: info.Version, Count: len(names), Part: req.Part,
		Last: to == len(names), Domains: append([]string{}, names[from:to]...)})
}

// fwLog answers fw_log: one page of the blocked requests of the history
// store, newest first, kept by the filter. cat:<category> keeps the requests
// of the lists of that category, list:<id> those of one list, rules those of
// the person's rules. It takes no job slot. A page over MaxNetReplyBytes is
// read again with half the limit.
func (h *Handler) fwLog(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if h.cfg.Firewall == nil {
		return errReply(id, CodeUnsupported, fwUnavailableText)
	}
	if h.cfg.History == nil {
		return marshal(fwLogMsg{head: head{ID: id, Type: fwLogType}, LogPage: netview.LogOf(nil, "")})
	}
	match := logFilter(req.Filter)
	for limit := req.Limit; ; limit /= 2 {
		reqs, next, err := h.cfg.History.store.Blocked(req.Before, limit, match)
		switch {
		case err == nil:
		case errors.Is(err, nethist.ErrBadCursor):
			return errReply(id, CodeBadRequest, "the cursor is not valid")
		case errors.Is(err, nethist.ErrBadLimit):
			return errReply(id, CodeBadRequest, "limit is 1 to 200")
		case errors.Is(err, nethist.ErrClosed):
			return errReply(id, CodeBusy, "the helper is leaving")
		default:
			h.logf("fw_log: %v", err)
			return errReply(id, CodeFailed, historyReadText)
		}
		out := marshal(fwLogMsg{head: head{ID: id, Type: fwLogType}, LogPage: netview.LogOf(reqs, next)})
		if len(out) <= MaxNetReplyBytes || limit == 1 {
			return out
		}
	}
}

// logFilter turns a filter of fw_log into the test of a request. The helper
// turns cat:<category> into the ids of that category.
func logFilter(f string) func(nethist.Request) bool {
	switch {
	case f == "":
		return nil
	case f == "rules":
		return func(r nethist.Request) bool { return r.BlockedRule != "" }
	case strings.HasPrefix(f, "cat:"):
		cat := strings.TrimPrefix(f, "cat:")
		return func(r nethist.Request) bool {
			return r.BlockedList != "" && firewall.CategoryOf(r.BlockedList) == cat
		}
	default:
		id := strings.TrimPrefix(f, "list:")
		return func(r nethist.Request) bool { return r.BlockedList == id }
	}
}
