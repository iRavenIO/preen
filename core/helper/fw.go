package helper

import (
	"context"
	"errors"
	"strings"

	"gitlab.com/koushamad/preen/core/firewall"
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
	Enforced  bool          `json:"enforced"`
	Reason    string        `json:"reason,omitempty"`
}

// fwListMsg is one built-in list: whether it is on, and its data. Without
// data, available is false, the texts are empty and the numbers 0.
type fwListMsg struct {
	ID        string `json:"id"`
	On        bool   `json:"on"`
	Available bool   `json:"available"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	Licence   string `json:"licence"`
	Domains   int    `json:"domains"`
	Version   int64  `json:"version"`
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

// fwChange answers fw_change, fw_enable and fw_lists. Each takes the one slot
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
			Direction: string(r.Direction), App: r.App, Note: r.Note, Enforced: s.Enforced, Reason: s.Reason})
	}
	for _, l := range firewall.ListIDs() {
		info := v.Lists[l]
		m.Lists = append(m.Lists, fwListMsg{ID: l, On: v.State.Lists[l], Available: info.Available, Name: info.Name,
			Source: info.Source, Licence: info.Licence, Domains: info.Domains, Version: info.Version})
	}
	out := marshal(m)
	for len(out) > MaxNetReplyBytes && len(m.Rules) > 0 {
		m.Rules = m.Rules[:len(m.Rules)/2]
		m.Truncated = true
		out = marshal(m)
	}
	return out
}
