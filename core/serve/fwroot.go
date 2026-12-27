package serve

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
)

// The firewall. The window's four requests have
// the names of the helper's ops. The engine checks each request, relays it, and
// checks the helper's fw_state strictly before the window sees it. A change is
// never cancelled half way: pf is the helper's, and the helper sets it to its
// end.

const (
	opFwList   = "fw_list"
	opFwChange = "fw_change"
	opFwEnable = "fw_enable"
	opFwLists  = "fw_lists"

	// maxFwReply is the most bytes of the helper's fw_state.
	maxFwReply = 512 << 10
	// The bounds of the helper's fw_state, as the store keeps them.
	maxFwRules    = firewall.MaxRules
	maxFwLists    = 60
	maxGeoBlocked = 400
	// maxGeoTotal is the most places a cut list may say there are: every
	// country and every city a rule or list can name.
	maxGeoTotal    = 1 << 20
	maxFwValue     = 512
	maxFwNote      = 256
	maxFwReason    = 256
	maxFwError     = 512
	fwEngine       = "pf"
	fwStateMsgType = "fw_state"
)

// Codes of the firewall requests.
const (
	codeFwNoHelper = "fw-no-helper"
	codeFwFailed   = "fw-failed"
)

// The sentences of the firewall requests.
const (
	fwNoHelperText = "The firewall needs Preen's helper. Switch it on in Settings."
	fwBusyText     = "Preen's helper is busy. Try again in a moment."
	fwFailedText   = "The firewall did not answer: "
	fwNotHereText  = "a field does not belong to this request"
)

// fwPlaceholderID stands in for the id of a new rule while it is normalized:
// Normalized wants an id, and the helper gives a new rule its own.
const fwPlaceholderID = "0000000000000000"

func init() {
	for _, op := range []string{opFwList, opFwChange, opFwEnable, opFwStrict, opFwLists} {
		replyTypes[op] = []string{fwStateMsgType}
	}
}

// hwFwRule is one rule of the helper's fw_state.
type hwFwRule struct {
	ID        string        `json:"id"`
	Action    string        `json:"action"`
	Kind      string        `json:"kind"`
	Value     string        `json:"value"`
	Direction string        `json:"direction"`
	App       *firewall.App `json:"app"`
	Note      string        `json:"note"`
	Off       bool          `json:"off"`
	Until     int64         `json:"until"`
	Scope     string        `json:"scope"`
	Enforced  bool          `json:"enforced"`
	Reason    string        `json:"reason"`
}

type hwFwList struct {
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
	Country   string `json:"country"`
	Reason    string `json:"reason"`
}

// maxFwListText is the longest name, source or licence of a list, in characters.
const maxFwListText = 200

// check refuses a list whose count is out of range, whose texts are too long
// or hold a control or format character, that has no data but still names some,
// or that is on, says it has data and shows none.
func (l *hwFwList) check() error {
	if l.Reason != "" && (l.Reason != firewall.ReasonWaitingData && l.Reason != firewall.ReasonDamagedData || !l.On || l.Available) {
		return errors.New("a list gives a reason only when it is on and waits for data")
	}
	if !firewall.IsCategory(l.Category) {
		return errors.New("category is not one the firewall knows")
	}
	if l.Action != firewall.ListBlock && l.Action != firewall.ListAllow {
		return errors.New("action is not block or allow")
	}
	if l.Country != "" && l.Category != firewall.CategoryGeography {
		return errors.New("only a geography list names a country")
	}
	most := datafile.MaxBlocklistDomains
	if l.Builtin {
		// A built-in list is one of the catalogue, with its category and
		// default, and it blocks.
		spec, ok := catalogueSpec(l.ID)
		if !ok {
			return errors.New("not a list of the catalogue")
		}
		if l.Category != spec.Category || l.Default != spec.Default || l.Action != firewall.ListBlock {
			return errors.New("the category, default or action is not the catalogue's")
		}
		if l.Category == firewall.CategoryGeography {
			// A geography list blocks one country and has no names.
			if !countryCode(l.Country) || l.ID != "geo-"+strings.ToLower(l.Country) || l.Country != spec.Country {
				return errors.New("a geography list names its country by two upper-case letters, and its id is geo- and the code")
			}
			if l.Domains != 0 || l.Version != 0 || l.Source != "" || l.Licence != "" {
				return errors.New("a geography list has no names, source, licence or version")
			}
			// Its name is the catalogue's; a list with no data may have none.
			if l.Name != spec.Name && !(l.Name == "" && !l.Available) {
				return errors.New("a geography list is named as the catalogue names it")
			}
		}
	} else {
		if !firewall.IsUserListID(l.ID) {
			return errors.New("not the id of your own list")
		}
		if l.Category != firewall.CategoryCustom || !l.Available || l.Source != "" || l.Licence != "" {
			return errors.New("your own list has the category custom, data, and no source or licence")
		}
		if utf8.RuneCountInString(l.Name) > firewall.MaxUserListName {
			return fmt.Errorf("name is over %d characters", firewall.MaxUserListName)
		}
		most = firewall.MaxUserListNames
	}
	if l.Domains < 0 || l.Domains > most {
		return fmt.Errorf("domains is not between 0 and %d", most)
	}
	if l.Version < 0 {
		return errors.New("version is below 0")
	}
	for _, t := range []struct{ name, s string }{{"name", l.Name}, {"source", l.Source}, {"licence", l.Licence}} {
		if utf8.RuneCountInString(t.s) > maxFwListText {
			return fmt.Errorf("%s is over %d characters", t.name, maxFwListText)
		}
		if err := netText(t.name, t.s, 4*maxFwListText); err != nil {
			return err
		}
	}
	// A list that is on and says it has data, with no text and no names, is a
	// helper that has not read its data yet: the answer is not ready.
	if l.On && l.Available && l.Name == "" && l.Source == "" && l.Licence == "" && l.Domains == 0 {
		return errors.New("not ready: a list is on and has no text and no names")
	}
	if !l.Available && (l.Name != "" || l.Source != "" || l.Licence != "" || l.Domains != 0 || l.Version != 0) {
		return errors.New("a list without data names some")
	}
	return nil
}

// hwFwState is the one reply of the four firewall ops.
type hwFwState struct {
	hwHead
	Enabled bool `json:"enabled"`
	// Strict is nil from a helper without strict mode.
	Strict *bool      `json:"strict"`
	Engine string     `json:"engine"`
	Active bool       `json:"active"`
	Rules  []hwFwRule `json:"rules"`
	Lists  []hwFwList `json:"lists"`
	Cut    bool       `json:"cut"`
	// CutSources are the rules and lists that lost addresses to a table's
	// limit; absent when nothing was cut.
	CutSources []hwFwCut `json:"cut_sources"`
	Truncated  bool      `json:"truncated"`
	Error      string    `json:"error"`
	// Repaired and RepairedFrom say that the helper replaced a damaged rule
	// file.
	Repaired      int64  `json:"repaired"`
	RepairedFrom  string `json:"repaired_from"`
	RepairUnsaved bool   `json:"repair_unsaved"`
	Until         string `json:"until"`
	// GeoBlocked is the places the firewall blocks, while it is on.
	GeoBlocked []hwGeoPlace `json:"geo_blocked"`
	// GeoBlockedMore says the list is cut, and GeoBlockedTotal how many
	// places are blocked; the helper sends them only for a cut list.
	GeoBlockedMore  bool `json:"geo_blocked_more"`
	GeoBlockedTotal int  `json:"geo_blocked_total"`
	// Guarded says that a rule or list would have blocked an update host that
	// stayed reachable, and GuardedNames how many hosts.
	Guarded      bool `json:"guarded"`
	GuardedNames int  `json:"guarded_names"`
	// Filter is the network filter; an older helper sends none.
	Filter *hwFwFilter `json:"filter"`
}

// hwFwFilter is the network filter as the helper sees it.
type hwFwFilter struct {
	Connected bool   `json:"connected"`
	State     string `json:"state"`
	Rules     bool   `json:"rules"`
}

// check refuses a state the engine does not know.
func (f *hwFwFilter) check() error {
	switch f.State {
	case "off", "on", "fault", "no-rules":
		return nil
	}
	return errors.New("the state of the filter is not one the helper sends")
}

// hwFwCut is one rule or list of cut_sources.
type hwFwCut struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kept    int    `json:"kept"`
	Dropped int    `json:"dropped"`
	Reason  string `json:"reason"`
}

// fwCutBody is one rule or list the window is told lost addresses.
type fwCutBody struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kept    int    `json:"kept"`
	Dropped int    `json:"dropped"`
	Reason  string `json:"reason,omitempty"`
}

// maxFwCut is the most entries cut_sources may hold.
const maxFwCut = 200

// check refuses a cut entry with no id, a count below zero, a count that is
// over the most a table holds, or a reason the engine does not know.
func (c *hwFwCut) check() error {
	if err := firstErr(netText("id", c.ID, maxFwValue), netText("name", c.Name, maxFwValue)); err != nil {
		return err
	}
	if c.ID == "" {
		return errors.New("a cut entry has an id")
	}
	if c.Kept < 0 || c.Dropped < 1 || c.Kept > firewall.MaxTableEntries || c.Dropped > maxFwCutDropped {
		return errors.New("a cut entry counts are out of range")
	}
	if c.Reason != "" && c.Reason != firewall.CutTooLarge {
		return errors.New("the reason of a cut entry is not one the firewall knows")
	}
	return nil
}

// maxFwCutDropped is the most addresses one entry may say it lost.
const maxFwCutDropped = 1 << 28

// hwGeoPlace is one place of geo_blocked: a country by its code, or a city
// by its CC/Name value, with its point when the city table has one.
type hwGeoPlace struct {
	Kind    string   `json:"kind"`
	Code    string   `json:"code"`
	Value   string   `json:"value"`
	Name    string   `json:"name"`
	Country string   `json:"country"`
	Lon     *float64 `json:"lon"`
	Lat     *float64 `json:"lat"`
	// Partly is set on a place of which some addresses pass. Left out when
	// the whole place is blocked.
	Partly bool `json:"partly,omitempty"`
}

// geographyNameOf says whether name is the name the catalogue gives to the
// geography list of the country code.
func geographyNameOf(code, name string) bool {
	for _, l := range firewall.Catalogue() {
		if l.Category == firewall.CategoryGeography && l.Country == code && l.Name == name {
			return true
		}
	}
	return false
}

// countryCode says whether s is two upper-case ASCII letters.
func countryCode(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

// check refuses a place of an unknown kind, a code that is not two upper-case
// letters, a city value not in the form of a city rule, a name that is not
// the city's, or a point out of range.
func (g *hwGeoPlace) check() error {
	switch firewall.Kind(g.Kind) {
	case firewall.KindCountry:
		if !countryCode(g.Code) {
			return errors.New("a country is two upper-case letters")
		}
		if g.Value != "" || g.Country != "" || g.Lon != nil || g.Lat != nil {
			return errors.New("a country has a code and a name only")
		}
		if utf8.RuneCountInString(g.Name) > maxFwListText {
			return fmt.Errorf("name is over %d characters", maxFwListText)
		}
		// A country is named only by a geography list of the catalogue, so
		// its name is that list's, or none.
		if g.Name != "" && !geographyNameOf(g.Code, g.Name) {
			return errors.New("a country is named as the catalogue's geography list names it")
		}
		return netText("name", g.Name, 4*maxFwListText)
	case firewall.KindCity:
		cc, name, ok := firewall.ParseCityValue(g.Value)
		if !ok {
			return errors.New("a city is CC/Name")
		}
		if g.Code != "" || g.Country != cc || g.Name != name {
			return errors.New("the country and name of a city are those of its value")
		}
		if (g.Lon == nil) != (g.Lat == nil) {
			return errors.New("a point has both lon and lat")
		}
		if g.Lon != nil && !(*g.Lon >= -180 && *g.Lon <= 180 && *g.Lat >= -90 && *g.Lat <= 90) {
			return errors.New("the point is out of range")
		}
		return nil
	}
	return errors.New("kind is not country or city")
}

func (m *hwFwState) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	if m.Filter != nil {
		if err := m.Filter.check(); err != nil {
			return err
		}
	}
	if m.Engine != fwEngine {
		return errors.New("engine is not pf")
	}
	if m.Rules == nil {
		return errors.New("rules is missing")
	}
	if m.Lists == nil {
		return errors.New("lists is missing")
	}
	if len(m.Rules) > maxFwRules {
		return fmt.Errorf("rules holds more than %d entries", maxFwRules)
	}
	if len(m.Lists) > maxFwLists {
		return fmt.Errorf("lists holds more than %d entries", maxFwLists)
	}
	if len(m.CutSources) > maxFwCut {
		return fmt.Errorf("cut_sources holds more than %d entries", maxFwCut)
	}
	for i := range m.CutSources {
		if err := m.CutSources[i].check(); err != nil {
			return fmt.Errorf("cut_sources %d: %w", i, err)
		}
	}
	switch {
	case m.Until != "" && m.Until != firewall.UntilRestart && m.Until != firewall.UntilHelper:
		return errors.New("the value of until is not known")
	case m.Repaired == 0 && m.RepairedFrom == "":
	case m.Repaired > 0 && (m.RepairedFrom == firewall.RepairedCopy || m.RepairedFrom == firewall.RepairedDefault ||
		m.RepairedFrom == firewall.RepairedNewer):
	default:
		return errors.New("repaired and repaired_from do not agree")
	}
	if len(m.GeoBlocked) > maxGeoBlocked {
		return fmt.Errorf("geo_blocked holds more than %d entries", maxGeoBlocked)
	}
	if m.GuardedNames < 0 || m.GuardedNames > len(firewall.GuardNames()) || m.Guarded != (m.GuardedNames > 0) {
		return errors.New("guarded and guarded_names do not agree")
	}
	// A cut list is full and says how many places there are; an uncut one
	// says neither.
	if m.GeoBlockedMore != (m.GeoBlockedTotal != 0) {
		return errors.New("geo_blocked_more and geo_blocked_total do not agree")
	}
	if m.GeoBlockedMore && (len(m.GeoBlocked) != maxGeoBlocked || m.GeoBlockedTotal <= maxGeoBlocked || m.GeoBlockedTotal > maxGeoTotal) {
		return errors.New("geo_blocked_total does not fit a cut list")
	}
	for i := range m.GeoBlocked {
		if err := m.GeoBlocked[i].check(); err != nil {
			return fmt.Errorf("geo_blocked %d: %w", i, err)
		}
	}
	ids := make(map[string]bool, len(m.Rules))
	for i := range m.Rules {
		if err := m.Rules[i].check(); err != nil {
			return fmt.Errorf("rule %d: %w", i, err)
		}
		if ids[m.Rules[i].ID] {
			return fmt.Errorf("rule %d: the id is given twice", i)
		}
		ids[m.Rules[i].ID] = true
	}
	seen := map[string]bool{}
	for i := range m.Lists {
		l := &m.Lists[i]
		// A helper of an earlier build names built-in lists only, without
		// category, action, builtin and default: they are the catalogue's.
		if spec, ok := catalogueSpec(l.ID); ok && l.Category == "" && l.Action == "" && !l.Builtin && !l.Default {
			l.Category, l.Action, l.Builtin, l.Default = spec.Category, firewall.ListBlock, true, spec.Default
		}
		if seen[l.ID] {
			return fmt.Errorf("list %d: the id is given twice", i)
		}
		seen[l.ID] = true
		if err := m.Lists[i].check(); err != nil {
			return fmt.Errorf("list %d: %w", i, err)
		}
	}
	return netText("error", m.Error, maxFwError)
}

func (r *hwFwRule) check() error {
	if err := plainID("id", r.ID, true); err != nil {
		return err
	}
	switch firewall.Action(r.Action) {
	case firewall.Block, firewall.Allow:
	default:
		return errors.New("action is not one the firewall knows")
	}
	switch firewall.Kind(r.Kind) {
	case firewall.KindDomain, firewall.KindHost, firewall.KindIP, firewall.KindRange, firewall.KindPort,
		firewall.KindCountry, firewall.KindCity, firewall.KindApp:
	default:
		return errors.New("kind is not one the firewall knows")
	}
	switch firewall.Direction(r.Direction) {
	case firewall.Out, firewall.In, firewall.Both:
	default:
		return errors.New("direction is not one the firewall knows")
	}
	if err := firstErr(netText("value", r.Value, maxFwValue), netText("note", r.Note, maxFwNote),
		netText("reason", r.Reason, maxFwReason)); err != nil {
		return err
	}
	rule := r.rule()
	n, err := rule.Normalized()
	if err != nil {
		return errors.New("the rule is not one the firewall keeps")
	}
	if !reflect.DeepEqual(n, rule) {
		return errors.New("the rule is not in its normalized form")
	}
	return nil
}

// rule is the rule without what the rule set made of it.
func (r *hwFwRule) rule() firewall.Rule {
	return firewall.Rule{ID: r.ID, Action: firewall.Action(r.Action), Kind: firewall.Kind(r.Kind), Value: r.Value,
		Direction: firewall.Direction(r.Direction), App: r.App, Note: r.Note, Off: r.Off, Until: r.Until, Scope: r.Scope}
}

// fwRuleBody is one rule the window shows.
type fwRuleBody struct {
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

type fwListBody struct {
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
	Reason    string `json:"reason,omitempty"`
}

// geoPlaceBody is one place the firewall blocks, as the window gets it.
type geoPlaceBody struct {
	Kind    string   `json:"kind"`
	Code    string   `json:"code,omitempty"`
	Value   string   `json:"value,omitempty"`
	Name    string   `json:"name"`
	Country string   `json:"country,omitempty"`
	Lon     *float64 `json:"lon,omitempty"`
	Lat     *float64 `json:"lat,omitempty"`
}

// fwStateEvent answers each of the four firewall requests.
type fwStateEvent struct {
	Type      string       `json:"type"`
	RequestID string       `json:"request_id"`
	Enabled   bool         `json:"enabled"`
	Strict    *bool        `json:"strict,omitempty"`
	Engine    string       `json:"engine"`
	Active    bool         `json:"active"`
	Rules     []fwRuleBody `json:"rules"`
	Lists     []fwListBody `json:"lists"`
	Cut       bool         `json:"cut"`
	// CutSources are the rules and lists that lost addresses to a table's
	// limit; absent when nothing was cut.
	CutSources []fwCutBody `json:"cut_sources,omitempty"`
	Truncated  bool        `json:"truncated"`
	Error      string      `json:"error,omitempty"`
	// Repaired and RepairedFrom say that a damaged rule file was replaced.
	Repaired      int64  `json:"repaired,omitempty"`
	RepairedFrom  string `json:"repaired_from,omitempty"`
	RepairUnsaved bool   `json:"repair_unsaved,omitempty"`
	Until         string `json:"until,omitempty"`
	// GeoBlocked is the places the firewall blocks while it is on.
	GeoBlocked []geoPlaceBody `json:"geo_blocked,omitempty"`
	// GeoBlockedMore and GeoBlockedTotal are set when geo_blocked is cut.
	GeoBlockedMore  bool `json:"geo_blocked_more,omitempty"`
	GeoBlockedTotal int  `json:"geo_blocked_total,omitempty"`
	// Guarded and GuardedNames say that update hosts were kept reachable
	// although a rule or list names them.
	Guarded      bool `json:"guarded,omitempty"`
	GuardedNames int  `json:"guarded_names,omitempty"`
	// Kept and Skipped are the names an fw_list_import took and the lines
	// it skipped; only that answer has them.
	Filter  *hwFwFilter `json:"filter,omitempty"`
	Kept    *int        `json:"kept,omitempty"`
	Skipped *int        `json:"skipped,omitempty"`
	// SkippedNames counts the names with letters outside ASCII that an
	// import could not read, and SkippedExamples holds up to five of them,
	// cleaned. Only that answer has them, and only when the count is not 0.
	SkippedNames    *int     `json:"skipped_names,omitempty"`
	SkippedExamples []string `json:"skipped_examples,omitempty"`
}

// fwCheck checks a firewall request before any relay and gives the fields of
// the call, or the words of a bad request.
func fwCheck(req request) (rootCallEvent, string) {
	has := map[string]bool{"change": req.Change != "", "rule": req.Rule != nil, "rule_id": req.RuleID != "",
		"list": req.List != "", "on": req.On != nil,
		"question": req.Question != nil, "answer": req.Answer != ""}
	allowed := map[string][]string{
		opFwList:   {},
		opFwChange: {"change", "rule", "rule_id"},
		opFwEnable: {"on"},
		opFwStrict: {"on"},
		opFwLists:  {"list", "on"},
	}[req.Type]
	for f, given := range has {
		if given && !containsString(allowed, f) {
			return rootCallEvent{}, fwNotHereText
		}
	}
	switch req.Type {
	case opFwEnable, opFwStrict:
		if req.On == nil {
			return rootCallEvent{}, "on is missing"
		}
		on := *req.On
		return rootCallEvent{On: &on}, ""
	case opFwLists:
		if req.List == "" || req.On == nil {
			return rootCallEvent{}, "a list and on are needed"
		}
		on := *req.On
		return rootCallEvent{List: req.List, On: &on}, ""
	case opFwChange:
		switch req.Change {
		case "add", "replace":
			if req.RuleID != "" {
				return rootCallEvent{}, fwNotHereText
			}
			if req.Rule == nil {
				return rootCallEvent{}, "a rule is missing"
			}
			r := *req.Rule
			add := req.Change == "add"
			if add {
				if r.ID != "" {
					return rootCallEvent{}, "a new rule has no id"
				}
				r.ID = fwPlaceholderID
			}
			n, err := r.Normalized()
			if err != nil {
				return rootCallEvent{}, strings.TrimPrefix(err.Error(), "firewall: ")
			}
			if add {
				n.ID = ""
			}
			return rootCallEvent{Change: req.Change, Rule: &n}, ""
		case "remove":
			if req.Rule != nil {
				return rootCallEvent{}, fwNotHereText
			}
			if req.RuleID == "" {
				return rootCallEvent{}, "a rule id is missing"
			}
			return rootCallEvent{Change: req.Change, RuleID: req.RuleID}, ""
		}
		return rootCallEvent{}, "change is add, replace or remove"
	}
	return rootCallEvent{}, ""
}

// firewall answers fw_list, fw_change, fw_enable, fw_strict and fw_lists through the
// helper. fw_list follows a cancel; a change, once relayed, does not: the
// engine waits for the helper's reply up to the limit and sends it.
func (s *server) firewall(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, req.Type)
	if !ok {
		return
	}
	ev, bad := fwCheck(req)
	if bad != "" {
		s.finish(id)
		s.sendError(id, codeBadRequest, bad)
		s.wg.Done()
		return
	}
	if !s.relay.ready() {
		s.finish(id)
		s.sendError(id, codeFwNoHelper, fwNoHelperText)
		s.wg.Done()
		return
	}
	go func() {
		defer s.wg.Done()
		var end callEnd
		if req.Type == opFwList {
			call := s.relayBegin(req.Type, id, ev, s.relay.shortWait, nil, nil)
			end = s.relayAwait(ctx, call)
		} else {
			call := s.relayBegin(req.Type, id, ev, s.relay.changeWait, nil, nil)
			// No cancel reaches the helper: only the end of the app ends the wait.
			end = s.relayAwait(context.Background(), call)
		}
		stopped := req.Type == opFwList && ctx.Err() != nil
		s.finish(id)
		if end.failed() {
			s.fwFailure(id, end, stopped)
			return
		}
		m, good := end.reply.v.(*hwFwState)
		if !good {
			s.sendError(id, codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
			return
		}
		s.noteFwLists(m)
		s.send(s.fwStateEvent(id, m))
	}()
}

// fwFailure sends the error of a firewall request that did not end with a
// reply.
func (s *server) fwFailure(id string, end callEnd, stopped bool) {
	code, msg := fwFailureOf(end, stopped)
	s.sendError(id, code, msg)
}

// fwFailureOf is the code and words of a firewall call that did not end
// with a reply.
func fwFailureOf(end callEnd, stopped bool) (string, string) {
	switch {
	case stopped:
		return codeCancelled, "the request was cancelled"
	case end.code == rcNoHelper || end.code == "unsupported":
		return codeFwNoHelper, fwNoHelperText
	case end.code == "busy":
		return codeBusy, fwBusyText
	// A helper from before strict mode does not know its ops.
	case end.code == codeBadRequest && end.msg == helperUnknownOp:
		return codeFwNoHelper, fwNoHelperText
	case end.code == codeFwFilterOff:
		return codeFwFilterOff, fwFilterOffText
	case end.code == codeBadRequest && end.msg != "":
		// The helper refused the person's rule: its words are about the rule.
		return codeBadRequest, end.msg
	default:
		return codeFwFailed, fwFailedText + reasonText(end.code, end.msg)
	}
}

// fwStateEvent is fwStateEventOf for an fw_state of the helper, after the
// check that no place is blocked while the firewall is off. A helper that
// names places then is wrong: the relay empties the list and says so once.
func (s *server) fwStateEvent(id string, m *hwFwState) fwStateEvent {
	if !m.Enabled && (len(m.GeoBlocked) > 0 || m.GeoBlockedMore || m.GeoBlockedTotal != 0) {
		s.diag("fw_state: the helper named %d blocked places while the firewall is off, showing none", len(m.GeoBlocked))
		m.GeoBlocked, m.GeoBlockedMore, m.GeoBlockedTotal = nil, false, 0
	}
	return fwStateEventOf(id, m)
}

func fwStateEventOf(id string, m *hwFwState) fwStateEvent {
	ev := fwStateEvent{Type: fwStateMsgType, RequestID: id, Enabled: m.Enabled, Engine: m.Engine, Active: m.Active,
		Rules: make([]fwRuleBody, 0, len(m.Rules)), Lists: make([]fwListBody, 0, len(m.Lists)), Cut: m.Cut,
		Truncated: m.Truncated, Error: m.Error, Strict: m.Strict,
		Repaired: m.Repaired, RepairedFrom: m.RepairedFrom, RepairUnsaved: m.RepairUnsaved, Until: m.Until}
	for _, r := range m.Rules {
		ev.Rules = append(ev.Rules, fwRuleBody{ID: r.ID, Action: r.Action, Kind: r.Kind, Value: r.Value,
			Direction: r.Direction, App: r.App, Note: r.Note, Off: r.Off, Until: r.Until, Scope: r.Scope, Enforced: r.Enforced, Reason: r.Reason})
	}
	for _, l := range m.Lists {
		ev.Lists = append(ev.Lists, fwListBody{ID: l.ID, On: l.On, Available: l.Available, Name: l.Name,
			Source: l.Source, Licence: l.Licence, Domains: l.Domains, Version: l.Version, Category: l.Category,
			Action: l.Action, Builtin: l.Builtin, Default: l.Default, Country: l.Country, Reason: l.Reason})
	}
	for _, c := range m.CutSources {
		ev.CutSources = append(ev.CutSources, fwCutBody{ID: c.ID, Name: c.Name, Kept: c.Kept, Dropped: c.Dropped, Reason: c.Reason})
	}
	ev.GeoBlockedMore, ev.GeoBlockedTotal = m.GeoBlockedMore, m.GeoBlockedTotal
	ev.Guarded, ev.GuardedNames = m.Guarded, m.GuardedNames
	for _, g := range m.GeoBlocked {
		ev.GeoBlocked = append(ev.GeoBlocked, geoPlaceBody{Kind: g.Kind, Code: g.Code, Value: g.Value, Name: g.Name,
			Country: g.Country, Lon: g.Lon, Lat: g.Lat})
	}
	ev.Filter = m.Filter
	return ev
}
