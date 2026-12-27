package helper

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/nethist"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/root"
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
	DropStage(owner string)
	RemoveList(ctx context.Context, id string) (firewall.View, error)
	ListNames(id string) ([]string, firewall.ListInfo, error)
	SetCategory(ctx context.Context, category string, on bool) (firewall.View, error)
	SetRule(ctx context.Context, id string, on bool) (firewall.View, error)
	SetStrict(ctx context.Context, on bool) (firewall.View, error)
	// TimerAt is the end time the next timed rule waits for, 0 when none does.
	TimerAt() int64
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
	Scope     string        `json:"scope,omitempty"`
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
	// Reason is firewall.ReasonWaitingData, or ReasonDamagedData, for a list
	// that is on and has no data, so it blocks nothing; absent otherwise.
	Reason string `json:"reason,omitempty"`
}

// maxCutSources is the most rules and lists one fw_state names as cut.
const maxCutSources = 200

// fwCutMsg is one rule or list that lost addresses: the id, the name the
// person knows it by, how many addresses were kept and left out, and, when the
// rule was left out whole, the reason ("too-large").
type fwCutMsg struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kept    int    `json:"kept"`
	Dropped int    `json:"dropped"`
	Reason  string `json:"reason,omitempty"`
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
	Partly  bool     `json:"partly,omitempty"`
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
	Enabled bool        `json:"enabled"`
	Strict  bool        `json:"strict"`
	Engine  string      `json:"engine"`
	Active  bool        `json:"active"`
	Rules   []fwRuleMsg `json:"rules"`
	Lists   []fwListMsg `json:"lists"`
	Cut     bool        `json:"cut"`
	// CutSources says which rules and lists lost addresses to the limit of a
	// table, at most maxCutSources, the first cut first. It is absent when
	// nothing was cut.
	CutSources []fwCutMsg `json:"cut_sources,omitempty"`
	Truncated  bool       `json:"truncated"`
	Error      string     `json:"error,omitempty"`
	// Repaired is when the helper replaced a damaged rule file, in Unix
	// seconds; RepairedFrom is "copy" or "default".
	Repaired     int64  `json:"repaired,omitempty"`
	RepairedFrom string `json:"repaired_from,omitempty"`
	// RepairUnsaved says the repaired rules could not be saved yet.
	RepairUnsaved bool `json:"repair_unsaved,omitempty"`
	// Until says how long "enabled" holds when the rule file does not say it.
	Until string `json:"until,omitempty"`
	// GeoBlocked is the places a block rule that is on or a geography list
	// blocks, while the firewall is on.
	GeoBlocked []fwGeoMsg `json:"geo_blocked,omitempty"`
	// GeoBlockedMore and GeoBlockedTotal say, when more than maxGeoBlocked
	// places are blocked, that the list is cut and how many places there are.
	GeoBlockedMore  bool `json:"geo_blocked_more,omitempty"`
	GeoBlockedTotal int  `json:"geo_blocked_total,omitempty"`
	// Guarded says that a rule or list would have blocked an update host that
	// stayed reachable (firewall.GuardNames), and GuardedNames how many.
	Guarded      bool `json:"guarded,omitempty"`
	GuardedNames int  `json:"guarded_names,omitempty"`
	// Filter is the network filter; absent when the helper serves none.
	Filter *fwFilterMsg `json:"filter,omitempty"`
}

// fwFilterMsg says whether the filter is there and holds the rules in force.
type fwFilterMsg struct {
	Connected bool   `json:"connected"`
	State     string `json:"state"`
	Rules     bool   `json:"rules"`
}

// filterWords sets what the filter makes of the rules that name an app: one is
// enforced only while the filter is on and holds that very rule in its current
// table.
func filterWords(m *fwStateMsg, rules []firewall.Rule, hub *FilterHub) {
	s, table, missing := hub.snapshot()
	m.Filter = &fwFilterMsg{Connected: s.Connected, State: s.State, Rules: s.Current}
	if s.State != FilterOn {
		return
	}
	for i, r := range rules {
		out := &m.Rules[i]
		if r.App == nil || out.Reason != firewall.ReasonNeedsFilter {
			continue
		}
		switch {
		case !filterDoes(r.Kind) && !filterNamed(r.Kind):
			out.Reason = firewall.ReasonFilterKind
		case r.Action == firewall.Allow && r.App.TeamID == "" && !strings.HasPrefix(strings.ToLower(r.App.BundleID), "com.apple."):
			// Apple's code names no team, and such a rule does allow it.
			out.Reason = firewall.ReasonAllowNoTeam
		case r.Action == firewall.Block && slices.ContainsFunc(ownIdentifiers(), func(id string) bool { return strings.EqualFold(id, r.App.BundleID) }):
			out.Reason = firewall.ReasonOwnApp
		case filterNamed(r.Kind) && missing[r.ID] != "":
			out.Reason = missing[r.ID]
		case s.Current && table[r.ID] != "" && table[r.ID] == string(filterNameOf(r)):
			out.Enforced, out.Reason = true, firewall.ReasonBlocksSeen
			if r.Action == firewall.Allow {
				out.Reason = firewall.ReasonAllowsSeen
			}
		case s.Current && table[r.ID] != "" && table[r.ID] == string(filterRuleOf(r)):
			out.Enforced, out.Reason = true, ""
		}
	}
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
	return fwStateReply(req.ID, v, h.cfg.Filter)
}

// fwChange answers fw_change, fw_enable, fw_strict, fw_lists, fw_rule_set and
// the list ops that change the rules. Each takes the one slot of a firewall change,
// apart from the slot of a scan or a run, so a scan does not stop it and it
// does not stop a scan. A second change meanwhile is busy. The change does not
// follow the cancel of the job or the end of the connection: once started, pf
// is set to its end. The Touch ID check is the window's; the helper checks the
// signed app and the administrator, as for every op.
func (h *Handler) fwChange(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if h.cfg.Firewall == nil {
		return errReply(id, CodeUnsupported, fwUnavailableText)
	}
	// Strict mode with no filter that holds the rules would ask nothing and
	// look as if it did. Off always works.
	if req.Op == OpFwStrict && req.On && !h.cfg.Filter.ready() {
		return errReply(id, CodeFilterOff, "the network filter is not on with the current rules")
	}
	j, ctx, e := h.beginFw(c, req.Op, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	// A change does not follow a cancel once started, but one that came before
	// it began, or a closed connection, stops it.
	if ctx.Err() != nil {
		return errReply(id, CodeCancelled, cancelledText)
	}
	// Only a part that is not the last changes nothing: it follows the
	// connection, so that a closed one leaves no staging file.
	part := ctx
	ctx = context.WithoutCancel(ctx)
	if req.Last {
		part = ctx
	}
	fw := h.cfg.Firewall
	var v firewall.View
	var err error
	switch req.Op {
	case OpFwEnable:
		v, err = fw.Enable(ctx, req.On)
	case OpFwStrict:
		v, err = fw.SetStrict(ctx, req.On)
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
		v, _, done, err = fw.AddListPart(part, fmt.Sprintf("%p", c), req.Part, req.Last, req.Name, req.Action, req.Domains)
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
	return fwStateReply(id, v, h.cfg.Filter)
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
	case errors.Is(err, firewall.ErrNewer):
		return &Error{CodeBadRequest, firewall.TextNewer}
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
func fwStateReply(id string, v firewall.View, filter ...*FilterHub) []byte {
	status := make(map[string]firewall.RuleStatus, len(v.Status))
	for _, s := range v.Status {
		status[s.ID] = s
	}
	m := fwStateMsg{head: head{ID: id, Type: fwStateType}, Enabled: v.State.Enabled, Strict: v.State.Strict, Engine: "pf", Active: v.Active,
		Rules: make([]fwRuleMsg, 0, len(v.State.Rules)), Lists: []fwListMsg{}, Cut: v.Cut, Error: clip(v.ApplyError),
		Repaired: v.RepairedAt, RepairedFrom: v.RepairedFrom, RepairUnsaved: v.RepairUnsaved, Until: v.Until}
	for _, r := range v.State.Rules {
		s := status[r.ID]
		m.Rules = append(m.Rules, fwRuleMsg{ID: r.ID, Action: string(r.Action), Kind: string(r.Kind), Value: r.Value,
			Direction: string(r.Direction), App: r.App, Note: r.Note, Off: r.Off, Until: r.Until, Scope: r.Scope, Enforced: s.Enforced, Reason: s.Reason})
	}
	if len(filter) > 0 && filter[0] != nil {
		filterWords(&m, v.State.Rules, filter[0])
	}
	m.Guarded, m.GuardedNames = len(v.Guarded) > 0, len(v.Guarded)
	for i, c := range v.CutSources {
		if i == maxCutSources {
			break
		}
		m.CutSources = append(m.CutSources, fwCutMsg{ID: c.ID, Name: clip(c.Name), Kept: c.Kept, Dropped: c.Dropped, Reason: c.Reason})
	}
	for _, l := range firewall.Catalogue() {
		info := v.Lists[l.ID]
		reason := ""
		if v.State.ListOn(l.ID) && !info.Available {
			reason = firewall.ReasonWaitingData
			if info.Damaged {
				reason = firewall.ReasonDamagedData
			}
		}
		m.Lists = append(m.Lists, fwListMsg{ID: l.ID, Reason: reason, On: v.State.ListOn(l.ID), Available: info.Available, Name: info.Name,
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
	geo := v.GeoBlocked
	if len(geo) > maxGeoBlocked {
		m.GeoBlockedMore, m.GeoBlockedTotal = true, len(geo)
		geo = largestPlaces(geo, maxGeoBlocked)
	}
	for _, g := range geo {
		gm := fwGeoMsg{Kind: string(g.Kind), Code: g.Code, Value: g.Value, Name: g.Name, Country: g.Country, Partly: g.Partly}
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

// largestPlaces keeps the n places that block the most addresses, the larger
// first, ties by name (then by code or value), and gives them in their
// original order.
func largestPlaces(ps []firewall.GeoPlace, n int) []firewall.GeoPlace {
	idx := make([]int, len(ps))
	for i := range idx {
		idx[i] = i
	}
	key := func(p firewall.GeoPlace) string { return p.Name + "\x00" + p.Code + p.Value }
	sort.SliceStable(idx, func(a, b int) bool {
		x, y := ps[idx[a]], ps[idx[b]]
		if x.Size != y.Size {
			return x.Size > y.Size
		}
		return key(x) < key(y)
	})
	idx = idx[:n]
	sort.Ints(idx)
	out := make([]firewall.GeoPlace, 0, n)
	for _, i := range idx {
		out = append(out, ps[i])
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
