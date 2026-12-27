package helper

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
)

// The wire of the network filter. The other side is PreenFilterCore of the app,
// which fixes every name and bound here.

const (
	opFilterHello   = "filter_hello"
	opFilterState   = "filter_state"
	opFilterAsk     = "filter_ask"
	opFilterAskEnd  = "filter_ask_end"
	opFilterRecords = "filter_records"
	// What the helper says about questions.
	filterPresentType = "filter_present"
	filterAnswerType  = "filter_answer"
)

const (
	maxFilterRules      = 10_000
	maxFilterTableBytes = 4 << 20
	maxFilterRecords    = 200
	maxFilterName       = 255
	maxFilterHost       = 253
	maxFilterBuild      = 64
	// maxFilterDepth is the object, its list of records and one record.
	maxFilterDepth = 3
)

type filterHelloMsg struct {
	Type        string   `json:"type"`
	Team        string   `json:"team"`
	Identifiers []string `json:"identifiers"`
}

type filterRuleWire struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	Kind      string `json:"kind"`
	Value     string `json:"value"`
	Direction string `json:"direction"`
	BundleID  string `json:"bundle_id"`
	Team      string `json:"team,omitempty"`
}

type filterRulesMsg struct {
	Type       string            `json:"type"`
	Generation uint64            `json:"generation"`
	Part       int               `json:"part"`
	Last       bool              `json:"last"`
	Strict     bool              `json:"strict"`
	Ask        bool              `json:"ask"`
	Rules      []json.RawMessage `json:"rules"`
}

type filterPresentMsg struct {
	Type    string `json:"type"`
	Present bool   `json:"present"`
}

type filterAnswerMsg struct {
	Type     string `json:"type"`
	Question uint64 `json:"question"`
	Answer   string `json:"answer"`
}

// filterAskErrorMsg answers a filter_ask that is not kept. It names the
// question, so that the filter lets its flows go and keeps its records.
type filterAskErrorMsg struct {
	errorMsg
	Question uint64 `json:"question"`
}

type filterRecordsOKMsg struct {
	Type  string `json:"type"`
	Batch uint64 `json:"batch"`
}

// filterRuleOf is the rule as the filter takes it, or nil for one the filter
// does not hold: no app, off, not valid, or a kind it cannot do.
func filterRuleOf(r firewall.Rule) []byte {
	r, err := r.Normalized()
	if err != nil || r.App == nil || r.Off || r.Until != 0 || !filterDoes(r.Kind) {
		return nil
	}
	return marshal(filterRuleWire{ID: r.ID, Action: string(r.Action), Kind: string(r.Kind), Value: r.Value,
		Direction: string(r.Direction), BundleID: r.App.BundleID, Team: r.App.TeamID})
}

// filterDoes says whether the filter can do a rule of this kind.
func filterDoes(k firewall.Kind) bool {
	switch k {
	case firewall.KindApp, firewall.KindPort, firewall.KindIP, firewall.KindRange:
		return true
	}
	return false
}

// filterNamed says whether a rule for an app is about a name. The filter knows
// no names it could trust: many programs connect to an address alone. It gets
// the addresses the helper saw for the name instead.
func filterNamed(k firewall.Kind) bool {
	return k == firewall.KindDomain || k == firewall.KindHost
}

// filterNameOf is what a rule for an app and a name is known by in the table,
// or nil for any other rule. It is never sent.
func filterNameOf(r firewall.Rule) []byte {
	r, err := r.Normalized()
	if err != nil || r.App == nil || r.Off || r.Until != 0 || !filterNamed(r.Kind) {
		return nil
	}
	return marshal(filterRuleWire{ID: r.ID, Action: string(r.Action), Kind: string(r.Kind), Value: r.Value,
		Direction: string(r.Direction), BundleID: r.App.BundleID, Team: r.App.TeamID})
}

// maxNameAddresses is how many addresses all rules for an app and a name put
// in the table together. A table over the limits of the filter is not sent at
// all, so names never take the room of the rules that need none.
const maxNameAddresses = 4000

// filterTableSlack is kept free of names for the heads of the messages.
const filterTableSlack = 64 << 10

// filterAddrID is the id of the rule for one address of a rule about a name.
func filterAddrID(rule string, a netip.Addr) string {
	sum := sha256.Sum256([]byte(rule + " " + a.String()))
	return hex.EncodeToString(sum[:8])
}

// filterRules is the table for the filter.
type filterRules struct {
	// rules are sent, in the order of the firewall, those of the names last.
	rules [][]byte
	// table is each rule that counts, by its id in the firewall.
	table map[string]string
	// missing says why a rule about a name is not in the table.
	missing map[string]string
	// parents is the firewall's rule of each id made by filterAddrID.
	parents map[string]string
}

// filterTable is the table for the filter, empty while the firewall is off.
// names are the addresses seen for the rules about a name.
func filterTable(s firewall.State, names []firewall.AppName) filterRules {
	t := filterRules{table: map[string]string{}, missing: map[string]string{}, parents: map[string]string{}}
	if !s.Enabled {
		return t
	}
	for _, r := range s.Rules {
		b := filterRuleOf(r)
		// The filter refuses a whole table with an id twice.
		if _, twice := t.table[r.ID]; b == nil || twice {
			continue
		}
		t.table[r.ID] = string(b)
		t.rules = append(t.rules, b)
	}
	seen := make(map[string]firewall.AppName, len(names))
	for _, n := range names {
		seen[n.ID] = n
	}
	room, bytesLeft := min(maxNameAddresses, maxFilterRules-len(t.rules)), maxFilterTableBytes-filterTableSlack
	for _, b := range t.rules {
		bytesLeft -= len(b) + 1
	}
	for _, r := range s.Rules {
		b := filterNameOf(r)
		if _, twice := t.table[r.ID]; b == nil || twice {
			continue
		}
		r, _ = r.Normalized()
		n := seen[r.ID]
		if n.Kind != r.Kind || n.Value != r.Value || len(n.Addrs) == 0 {
			t.missing[r.ID] = firewall.ReasonNoAddress
			continue
		}
		// All of a name or nothing of it: a rule never holds in part unsaid.
		if len(n.Addrs) > room {
			t.missing[r.ID] = firewall.ReasonTooManyAddresses
			continue
		}
		part := make([][]byte, 0, len(n.Addrs))
		ids := make([]string, 0, len(n.Addrs))
		clash, size := false, 0
		for _, a := range n.Addrs {
			id := filterAddrID(r.ID, a)
			_, rule := t.table[id]
			_, addr := t.parents[id]
			clash = clash || rule || addr
			one := r
			one.ID, one.Kind, one.Value, one.Scope = id, firewall.KindIP, a.String(), ""
			w := filterRuleOf(one)
			clash = clash || w == nil
			size += len(w) + 1
			part, ids = append(part, w), append(ids, id)
		}
		if clash {
			t.missing[r.ID] = firewall.ReasonNoAddress
			continue
		}
		if size > bytesLeft {
			t.missing[r.ID] = firewall.ReasonTooManyAddresses
			continue
		}
		room, bytesLeft = room-len(n.Addrs), bytesLeft-size
		t.rules = append(t.rules, part...)
		for _, id := range ids {
			t.parents[id] = r.ID
		}
		t.table[r.ID] = string(b)
	}
	return t
}

// filterParts splits the table into messages of at most MaxMessage bytes. An
// empty table is one part.
func filterParts(generation uint64, strict, ask bool, rules [][]byte) ([][]byte, error) {
	if len(rules) > maxFilterRules {
		return nil, fmt.Errorf("more than %d rules name an app; the filter gets none of them", maxFilterRules)
	}
	msg := filterRulesMsg{Type: "filter_rules", Generation: generation, Part: maxFilterRules, Strict: strict, Ask: ask, Rules: []json.RawMessage{}}
	// Measured with the longest part number and "false".
	empty := len(marshal(msg))
	groups := [][]json.RawMessage{{}}
	size := empty
	for _, r := range rules {
		last := len(groups) - 1
		if size+len(r)+1 > MaxMessage && len(groups[last]) > 0 {
			groups = append(groups, []json.RawMessage{})
			last, size = last+1, empty
		}
		groups[last] = append(groups[last], r)
		size += len(r) + 1
	}
	var out [][]byte
	total := 0
	for i, g := range groups {
		msg.Part, msg.Last, msg.Rules = i, i == len(groups)-1, g
		b := marshal(msg)
		total += len(b)
		out = append(out, b)
	}
	if total > maxFilterTableBytes {
		return nil, errors.New("the rules that name an app are over 4 MiB; the filter gets none of them")
	}
	return out, nil
}

// filterRequest is a decoded, checked message of the filter.
type filterRequest struct {
	// question is the filter's own number of filter_ask and filter_ask_end,
	// ask what filter_ask says.
	question              uint64
	ask                   fwAsk
	op, state             string
	rules, batch, dropped uint64
	records               []FilterRecord
	// What cut_check asks about.
	check   uint64
	pid     int
	version uint32
}

// decodeFilter checks one message of the filter. Anything not fully right
// refuses all of it. The words name no byte of the message, because the filter
// refuses an answer that holds a control character.
func decodeFilter(raw []byte) (filterRequest, *Error) {
	var none filterRequest
	if len(raw) == 0 || len(raw) > MaxMessage {
		return none, bad("a message is 1 to %d bytes", MaxMessage)
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return none, bad("a message is one JSON object in UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := strictValue(dec, 0)
	if err != nil {
		return none, bad("a message has no key twice, no null and no deep nesting")
	}
	if _, err := dec.Token(); err != io.EOF {
		return none, bad("data after the object")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return none, bad("a message is one JSON object in UTF-8")
	}
	f := &fields{m: obj}
	r := filterRequest{op: f.text("op", 1, 32)}
	switch r.op {
	case opFilterHello:
		f.check(f.number("protocol", FilterProtocolVersion) == FilterProtocolVersion)
		f.text("build", 1, maxFilterBuild)
	case opFilterState:
		r.state = f.text("state", 1, 5)
		f.check(r.state == FilterOn || r.state == FilterFault)
		r.rules = f.number("rules", ^uint64(0))
	case opFilterAsk:
		r.question = f.number("question", ^uint64(0))
		a := &r.ask
		a.Name = f.text("name", 1, maxFilterName)
		f.optional("bundle_id", func() {
			a.BundleID = f.text("bundle_id", 1, maxFilterName)
			f.check(filterBundleText(a.BundleID))
		})
		f.optional("team", func() {
			a.Team = f.text("team", 10, 10)
			f.check(teamText(a.Team))
		})
		f.optional("host", func() { a.Host = f.text("host", 1, maxFilterHost) })
		a.Address = f.address("address")
		a.Port = uint16(f.number("port", 65535))
		a.Direction = f.text("direction", 2, 3)
		f.check(a.Direction == "in" || a.Direction == "out")
		// A rule needs both, so without them "Always" is not offered.
		a.CanAlways = f.boolean("can_always") && a.BundleID != "" && a.Team != ""
	case opCutsReady:
	case opCutCheck:
		r.check = f.number("id", ^uint64(0))
		r.pid = int(f.number("pid", 1<<31-1))
		r.version = uint32(f.number("version", 1<<32-1))
	case opFilterAskEnd:
		r.question = f.number("question", ^uint64(0))
	case opFilterRecords:
		r.batch = f.number("batch", ^uint64(0))
		r.dropped = f.number("dropped", ^uint64(0))
		list, ok := f.take("records").([]any)
		f.check(ok && len(list) <= maxFilterRecords)
		if f.failed {
			break
		}
		for _, x := range list {
			rec, ok := filterRecordOf(x)
			f.check(ok)
			r.records = append(r.records, rec)
		}
	default:
		return none, bad("%s", codeUnknownOpMessage)
	}
	if f.failed || len(f.m) > 0 {
		if r.op == opFilterAsk {
			none = filterRequest{op: r.op, question: r.question}
		}
		return none, bad("a field of the message is missing, not known or not valid")
	}
	return r, nil
}

func filterRecordOf(x any) (FilterRecord, bool) {
	m, ok := x.(map[string]any)
	if !ok {
		return FilterRecord{}, false
	}
	f := &fields{m: m}
	r := FilterRecord{Name: f.text("name", 1, maxFilterName), Address: f.address("address")}
	f.optional("bundle_id", func() {
		r.BundleID = f.text("bundle_id", 1, maxFilterName)
		f.check(filterBundleText(r.BundleID))
	})
	f.optional("team", func() {
		r.Team = f.text("team", 10, 10)
		f.check(teamText(r.Team))
	})
	f.optional("host", func() { r.Host = f.text("host", 1, maxFilterHost) })
	r.Port = uint16(f.number("port", 65535))
	r.Proto = f.text("proto", 1, 5)
	f.check(r.Proto == "tcp" || r.Proto == "udp" || r.Proto == "other")
	r.Direction = f.text("direction", 1, 3)
	f.check(r.Direction == "in" || r.Direction == "out")
	r.BytesIn = f.number("bytes_in", ^uint64(0))
	r.BytesOut = f.number("bytes_out", ^uint64(0))
	r.Blocked = f.boolean("blocked")
	f.optional("by", func() {
		r.By = f.text("by", 1, 32)
		switch r.By {
		case "answer", "no-answer", "too-many", "not-asked", "cut":
		default:
			f.check(firewall.IsRuleID(r.By))
		}
	})
	r.Time = int64(f.number("time", 1<<63-1))
	return r, !f.failed && len(f.m) == 0
}

func filterBundleText(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return len(s) > 0
}

// strictValue reads one value and refuses what the standard decoder lets pass.
func strictValue(dec *json.Decoder, depth int) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := t.(type) {
	case nil:
		return nil, errors.New("null")
	case json.Delim:
		if depth >= maxFilterDepth {
			return nil, errors.New("too deep")
		}
		if v == '[' {
			list := []any{}
			for dec.More() {
				x, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				list = append(list, x)
			}
			_, err = dec.Token()
			return list, err
		}
		obj := map[string]any{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := k.(string)
			if _, twice := obj[key]; !ok || twice {
				return nil, errors.New("a key twice")
			}
			if obj[key], err = strictValue(dec, depth+1); err != nil {
				return nil, err
			}
		}
		_, err = dec.Token()
		return obj, err
	}
	return t, nil
}

// fields takes each field of an object once, so that what is left was not
// expected.
type fields struct {
	m      map[string]any
	failed bool
}

func (f *fields) check(ok bool) { f.failed = f.failed || !ok }

func (f *fields) take(k string) any {
	v := f.m[k]
	delete(f.m, k)
	return v
}

func (f *fields) optional(k string, read func()) {
	if _, ok := f.m[k]; ok {
		read()
	}
}

// text is a string of low to high bytes with nothing that the engine's cleaner
// of shown text drops.
func (f *fields) text(k string, low, high int) string {
	s, ok := f.take(k).(string)
	f.check(ok && len(s) >= low && len(s) <= high && datafile.IsCleanText(s))
	return s
}

func (f *fields) number(k string, high uint64) uint64 {
	s, ok := f.take(k).(json.Number)
	n, err := strconv.ParseUint(string(s), 10, 64)
	f.check(ok && err == nil && n <= high)
	return n
}

func (f *fields) boolean(k string) bool {
	b, ok := f.take(k).(bool)
	f.check(ok)
	return b
}

// address may be empty: a flow can name a host whose address is not known yet.
func (f *fields) address(k string) string {
	s := f.text(k, 0, 45)
	if s == "" {
		return s
	}
	a, err := netip.ParseAddr(s)
	f.check(err == nil && a.Zone() == "")
	return s
}
