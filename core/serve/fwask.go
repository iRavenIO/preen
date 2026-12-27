package serve

import (
	"context"
	"errors"
	"net/netip"
)

// The questions of strict mode. The window polls fw_asks and answers with
// fw_answer; the engine relays both and checks what the helper sends. fw_strict
// goes the way of fw_enable. Nothing of a question goes to the diagnostics.

const (
	opFwStrict = "fw_strict"
	opFwAsks   = "fw_asks"
	opFwAnswer = "fw_answer"

	fwAnsweredType = "fw_answered"

	// The bounds of the helper's fw_asks.
	maxFwAsks    = 256
	maxFwAskName = 255
	maxFwAskHost = 253
	maxFwAskTeam = 10
	maxFwAskAddr = 45
	maxFwAskSecs = 60
	codeFwGone   = "gone"
	codeFwAway   = "not-at-screen"
	fwGoneText   = "That question has ended."
	fwAwayText   = "Only the person at the screen can answer."

	codeFwFilterOff = "filter-off"
	fwFilterOffText = "Turn on the network filter first."
)

func init() {
	replyTypes[opFwAsks] = []string{opFwAsks}
	replyTypes[opFwAnswer] = []string{"ok"}
}

// hwFwAsk is one open question, as the helper sends it and the window gets it.
type hwFwAsk struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	BundleID    string `json:"bundle_id,omitempty"`
	Team        string `json:"team,omitempty"`
	Host        string `json:"host,omitempty"`
	Address     string `json:"address"`
	Port        uint16 `json:"port"`
	Direction   string `json:"direction,omitempty"`
	Country     string `json:"country,omitempty"`
	CountryName string `json:"country_name,omitempty"`
	CanAlways   bool   `json:"can_always"`
	SecondsLeft int    `json:"seconds_left"`
}

type hwFwAsks struct {
	hwHead
	Strict *bool     `json:"strict"`
	Asks   []hwFwAsk `json:"asks"`
}

func (a *hwFwAsk) check() error {
	err := firstErr(netText("name", a.Name, maxFwAskName), netText("bundle_id", a.BundleID, maxFwAskName),
		netText("host", a.Host, maxFwAskHost), netText("country_name", a.CountryName, maxFwValue))
	if err != nil {
		return err
	}
	switch {
	case a.Name == "":
		return errors.New("a question names an app")
	case a.BundleID != "" && !askBundleText(a.BundleID):
		return errors.New("bundle_id is not a bundle id")
	// A helper from before the field sends none: the window reads that as "out".
	case a.Direction != "" && a.Direction != "in" && a.Direction != "out":
		return errors.New("direction is not in or out")
	case a.Team != "" && !askTeamText(a.Team):
		return errors.New("team is not a team id")
	case a.Country != "" && !countryCode(a.Country):
		return errors.New("country is not two upper-case letters")
	case a.CanAlways && (a.BundleID == "" || a.Team == ""):
		return errors.New("a rule needs a bundle id and a team")
	case a.SecondsLeft < 0 || a.SecondsLeft > maxFwAskSecs:
		return errors.New("seconds_left is out of range")
	}
	if a.Address != "" {
		ip, err := netip.ParseAddr(a.Address)
		if err != nil || ip.Zone() != "" || len(a.Address) > maxFwAskAddr {
			return errors.New("address is not an address")
		}
	}
	return nil
}

func askBundleText(s string) bool {
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func askTeamText(s string) bool {
	if len(s) != maxFwAskTeam {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func (m *hwFwAsks) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	switch {
	case m.Strict == nil || m.Asks == nil:
		return errors.New("strict or asks is missing")
	case len(m.Asks) > maxFwAsks:
		return errors.New("too many questions")
	case !*m.Strict && len(m.Asks) > 0:
		return errors.New("questions while strict mode is off")
	}
	// Oldest first, and the ids only grow, so this also refuses one twice.
	last := uint64(0)
	for i := range m.Asks {
		if m.Asks[i].ID <= last {
			return errors.New("the ids of the questions are not in order")
		}
		last = m.Asks[i].ID
		if err := m.Asks[i].check(); err != nil {
			return err
		}
	}
	return nil
}

type fwAsksEvent struct {
	Type      string    `json:"type"`
	RequestID string    `json:"request_id"`
	Strict    bool      `json:"strict"`
	Asks      []hwFwAsk `json:"asks"`
}

type fwAnsweredEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Question  uint64 `json:"question"`
}

func fwAskCheck(req request) (rootCallEvent, string) {
	if req.Change != "" || req.Rule != nil || req.RuleID != "" || req.List != "" || req.On != nil {
		return rootCallEvent{}, fwNotHereText
	}
	if req.Type == opFwAsks {
		if req.Question != nil || req.Answer != "" {
			return rootCallEvent{}, fwNotHereText
		}
		return rootCallEvent{}, ""
	}
	if req.Question == nil || *req.Question == 0 {
		return rootCallEvent{}, "a question is missing"
	}
	if req.Answer != "allow" && req.Answer != "block" {
		return rootCallEvent{}, "answer is allow or block"
	}
	return rootCallEvent{Question: *req.Question, Answer: req.Answer}, ""
}

// fwNoQuestions says whether a failed fw_asks only means that there is nobody
// to have questions from: the window asks twice a second, and no helper or one
// from before strict mode is no error.
func fwNoQuestions(end callEnd) bool {
	return end.code == rcNoHelper || end.code == "unsupported" || end.code == codeBadRequest && end.msg == helperUnknownOp
}

// fwQuestions answers fw_asks and fw_answer through the helper.
func (s *server) fwQuestions(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, req.Type)
	if !ok {
		return
	}
	ev, bad := fwAskCheck(req)
	if bad != "" {
		s.finish(id)
		s.sendError(id, codeBadRequest, bad)
		s.wg.Done()
		return
	}
	asks := req.Type == opFwAsks
	none := fwAsksEvent{Type: opFwAsks, RequestID: id, Asks: []hwFwAsk{}}
	if !s.relay.takes(req.Type) {
		s.finish(id)
		if asks {
			s.send(none)
		} else {
			s.sendError(id, codeFwNoHelper, fwNoHelperText)
		}
		s.wg.Done()
		return
	}
	go func() {
		defer s.wg.Done()
		call := s.relayBegin(req.Type, id, ev, s.relay.shortWait, nil, nil)
		// As a change, an answer once sent is waited for.
		if !asks {
			ctx = context.Background()
		}
		end := s.relayAwait(ctx, call)
		stopped := asks && ctx.Err() != nil
		s.finish(id)
		if end.failed() {
			switch {
			case asks && !stopped && fwNoQuestions(end):
				s.send(none)
			case end.code == codeFwGone:
				s.sendError(id, codeFwGone, fwGoneText)
			case end.code == codeFwAway:
				s.sendError(id, codeFwAway, fwAwayText)
			case end.code == "unsupported":
				s.sendError(id, codeFwNoHelper, fwNoHelperText)
			default:
				s.fwFailure(id, end, stopped)
			}
			return
		}
		if !asks {
			s.send(fwAnsweredEvent{Type: fwAnsweredType, RequestID: id, Question: ev.Question})
			return
		}
		m, good := end.reply.v.(*hwFwAsks)
		if !good {
			s.sendError(id, codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
			return
		}
		s.send(fwAsksEvent{Type: opFwAsks, RequestID: id, Strict: *m.Strict, Asks: m.Asks})
	}()
}
