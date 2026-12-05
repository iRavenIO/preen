package firewall

import (
	"net/netip"
	"slices"
	"sort"
	"strings"

	"gitlab.com/koushamad/preen/core/geo"
)

// MaxTableEntries is the most entries one pf table gets.
const MaxTableEntries = 200000

// Table names.
const (
	TableOut = "preen_block_out"
	TableIn  = "preen_block_in"
)

// Status reasons shown in the window.
const (
	reasonOff         = "The firewall is off."
	reasonNeedsFilter = "Needs the network filter. Turn it on in Settings."
	reasonNoAddress   = "No address seen yet."
	reasonBlocksSeen  = "Blocks the addresses seen so far."
	reasonAllowsSeen  = "Allows the addresses seen so far."
	reasonNoRanges    = "No ranges known for this country."
	reasonNoCity      = "No ranges known for this city."
	reasonCancelled   = "An allow rule cancels it."
	reasonCancels     = "Cancels the matching block rule."
	reasonInvalid     = "The rule is not valid."
	reasonExpired     = "Its end time has passed."
)

const anchorHead = "# Preen firewall. Written by Preen; do not edit.\n" +
	"table <" + TableOut + "> persist\n" +
	"table <" + TableIn + "> persist\n" +
	"block drop out quick on ! lo0 from any to <" + TableOut + ">\n" +
	"block drop in quick on ! lo0 from <" + TableIn + "> to any\n"

// Inputs are what Generate needs besides the rule file.
type Inputs struct {
	// Country gives the ranges of a country; nil gives none.
	Country func(code string) []netip.Prefix
	// City gives the ranges of a city, by its country and its name exactly as
	// the city table has it; nil gives none.
	City func(country, name string) []netip.Prefix
	// CityPoint gives the point of a city for geo_blocked; nil gives none.
	CityPoint func(country, name string) (lon, lat float64, ok bool)
	// Resolved gives the addresses the helper learned for a name, with its
	// subdomains when asked; nil gives none.
	Resolved func(name string, subdomains bool) []netip.Addr
	// Lists maps a built-in list id to its domains; may be nil.
	Lists map[string][]string
	// ListSets maps a built-in list id to the set of its domains in canonical
	// form, made once per data version (ListSet). With Names set, a list that
	// has a set is matched by walking the names that hold addresses instead of
	// every domain of the list; the tables are the same.
	ListSets map[string]map[string]struct{}
	// Names gives every name Resolved may give an address for with subdomains:
	// each name seen and each parent of it, and each name kept with its
	// subdomains. nil makes each list walk all its domains.
	Names func() []string
	// UserLists are the person's own lists, in the order they were added; the
	// rule file says which are on. UserSets maps a list's id to the set of its
	// names (ListSet); a list without a set walks all its names.
	UserLists []UserList
	UserSets  map[string]map[string]struct{}
	// Keep holds addresses a name may never block: the DNS servers and the
	// gateway of this Mac. A DNS answer is the word of whoever runs the
	// blocked name, so it may not point a block at them.
	Keep []netip.Addr
	// Now is the time in seconds since 1970 a timed rule is judged by; 0 asks
	// the package's clock.
	Now int64
}

// Output is the pf rule set made from a rule file.
type Output struct {
	Anchor string
	Tables map[string][]string
	Status []RuleStatus
	Cut    bool
	// Labels says, per table, why each blocked prefix is in it: the domain or
	// host of the first rule that blocks it, else the domain and the first
	// list as "name (id)" for a built-in list and "name (list name)" for a
	// person's own, else the value of the first rule; with the id of that
	// rule or list. It is not loaded into pf and is not part of sameSet.
	Labels map[string]map[netip.Prefix]BlockedBy
	// Places are the places blocked now: by a block rule that is on and
	// enforced (country or city, any direction, no app) or by a geography
	// list that is on and has ranges. Each once, countries first by code,
	// then cities by value. Empty when the firewall is off.
	Places []GeoPlace
}

// GeoPlace is one place of geo_blocked. A country has Code and Name (the
// catalogue's name for a geography list, else ""). A city has Value
// ("CC/Name"), Name, Country and, when the city table gives one, its point.
type GeoPlace struct {
	Kind     Kind
	Code     string
	Value    string
	Name     string
	Country  string
	Lon, Lat float64
	HasPoint bool
}

// RuleStatus says whether pf carries out a rule, and why not.
type RuleStatus struct {
	ID       string
	Enforced bool
	Reason   string
}

// portLine is one pf block rule for a port.
type portLine struct {
	dir Direction // Out or In
	p   port
}

// The ranks of a label: the lower wins when two rules or lists block the same
// prefix.
const (
	rankName = iota
	rankList
	rankValue
)

// labelOf is the label of a blocked prefix and its rank.
type labelOf struct {
	by   BlockedBy
	rank int
}

// tableSet collects the entries of one table.
type tableSet struct {
	block map[netip.Prefix]bool
	allow map[netip.Prefix]bool
}

func dirs(d Direction) []Direction {
	switch d {
	case Out:
		return []Direction{Out}
	case In:
		return []Direction{In}
	}
	return []Direction{Out, In}
}

// Generate makes the pf anchor text and table contents from a rule file. It
// is pure: the same input gives the same bytes. Only checked values reach the
// output; no note, app name or other free text does.
func Generate(s State, in Inputs) Output {
	out := Output{Status: make([]RuleStatus, 0, len(s.Rules))}
	if !s.Enabled {
		out.Tables = map[string][]string{}
		for _, r := range s.Rules {
			st := RuleStatus{ID: r.ID, Reason: reasonOff}
			if r.Off {
				st.Reason = ""
			}
			out.Status = append(out.Status, st)
		}
		return out
	}
	tables := map[Direction]*tableSet{
		Out: {block: map[netip.Prefix]bool{}, allow: map[netip.Prefix]bool{}},
		In:  {block: map[netip.Prefix]bool{}, allow: map[netip.Prefix]bool{}},
	}
	// labels holds, per direction, the label of each blocked prefix. A name
	// label (domain or host rule) wins over a list id, which wins over a value.
	labels := map[Direction]map[netip.Prefix]labelOf{Out: {}, In: {}}
	add := func(a Action, d Direction, ps []netip.Prefix, l labelOf) {
		for _, dd := range dirs(d) {
			t := tables[dd]
			for _, p := range ps {
				if a == Allow {
					t.allow[p] = true
				} else {
					t.block[p] = true
					k := p.Masked()
					if old, ok := labels[dd][k]; !ok || l.rank < old.rank {
						labels[dd][k] = l
					}
				}
			}
		}
	}

	// places holds the countries and cities blocked now, by code or value.
	countries := map[string]string{}
	cities := map[string]bool{}
	// blockedDirs and allowedDirs hold, per place ("country:SE", "city:SE/Stockholm"),
	// the directions that are blocked and those an allow rule of the same
	// place opens again. A place whose every blocked direction is allowed is
	// not blocked, so it is not listed.
	blockedDirs := map[string]map[Direction]bool{}
	allowedDirs := map[string]map[Direction]bool{}
	mark := func(a Action, key string, d Direction) {
		m := blockedDirs
		if a == Allow {
			m = allowedDirs
		}
		if m[key] == nil {
			m[key] = map[Direction]bool{}
		}
		for _, x := range dirs(d) {
			m[key][x] = true
		}
	}

	// An off rule is left out of every table and port line: valid is false
	// for it and its status has no reason.
	// A timed rule past its end time is left out the same way, even when it
	// is still in memory.
	now := in.Now
	if now == 0 {
		now = nowUnix()
	}
	rules := make([]Rule, len(s.Rules))
	valid := make([]bool, len(s.Rules))
	for i, r := range s.Rules {
		n, err := r.Normalized()
		rules[i], valid[i] = n, err == nil && !r.Off && !n.Expired(now)
		if err != nil {
			rules[i] = Rule{ID: r.ID}
		}
	}

	// Port lines: blocks first, then the allows that cancel them.
	blockLines := map[portLine][]int{} // line -> rules that make it
	for i, r := range rules {
		if !valid[i] || r.App != nil || r.Kind != KindPort || r.Action != Block {
			continue
		}
		p, _ := parsePort(r.Value)
		for _, d := range dirs(r.Direction) {
			l := portLine{d, p}
			blockLines[l] = append(blockLines[l], i)
		}
	}
	cancelled := map[portLine]bool{}
	cancels := map[int]bool{}
	for i, r := range rules {
		if !valid[i] || r.App != nil || r.Kind != KindPort || r.Action != Allow {
			continue
		}
		p, _ := parsePort(r.Value)
		for _, d := range dirs(r.Direction) {
			l := portLine{d, p}
			if len(blockLines[l]) > 0 {
				cancelled[l] = true
				cancels[i] = true
			}
		}
	}

	for i, r := range rules {
		st := RuleStatus{ID: r.ID}
		switch {
		case !valid[i] && r.Off:
		case !valid[i] && r.Expired(now):
			st.Reason = reasonExpired
		case !valid[i]:
			st.Reason = reasonInvalid
		case r.App != nil:
			st.Reason = reasonNeedsFilter
		case r.Kind == KindIP:
			a := netip.MustParseAddr(r.Value)
			add(r.Action, r.Direction, []netip.Prefix{netip.PrefixFrom(a, a.BitLen())}, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue})
			st.Enforced = true
		case r.Kind == KindRange:
			add(r.Action, r.Direction, []netip.Prefix{netip.MustParsePrefix(r.Value)}, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue})
			st.Enforced = true
		case r.Kind == KindCountry:
			var ps []netip.Prefix
			if in.Country != nil {
				for _, p := range in.Country(r.Value) {
					ps = append(ps, withoutLocal(p)...)
				}
			}
			if len(ps) == 0 {
				st.Reason = reasonNoRanges
				break
			}
			add(r.Action, r.Direction, ps, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue})
			st.Enforced = true
			mark(r.Action, "country:"+r.Value, r.Direction)
			if r.Action == Block {
				if _, ok := countries[r.Value]; !ok {
					countries[r.Value] = ""
				}
			}
		case r.Kind == KindCity:
			cc, name, _ := ParseCityValue(r.Value)
			var ps []netip.Prefix
			if in.City != nil {
				for _, p := range in.City(cc, name) {
					ps = append(ps, withoutLocal(p)...)
				}
			}
			if len(ps) == 0 {
				st.Reason = reasonNoCity
				break
			}
			add(r.Action, r.Direction, ps, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue})
			st.Enforced = true
			mark(r.Action, "city:"+r.Value, r.Direction)
			if r.Action == Block {
				cities[r.Value] = true
			}
		case r.Kind == KindDomain || r.Kind == KindHost:
			ps := resolved(in, r.Value, r.Kind == KindDomain, r.Action == Block)
			if len(ps) == 0 {
				st.Reason = reasonNoAddress
				break
			}
			add(r.Action, r.Direction, ps, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankName})
			st.Enforced = true
			st.Reason = reasonBlocksSeen
			if r.Action == Allow {
				st.Reason = reasonAllowsSeen
			}
		case r.Kind == KindPort && r.Action == Block:
			p, _ := parsePort(r.Value)
			for _, d := range dirs(r.Direction) {
				if !cancelled[portLine{d, p}] {
					st.Enforced = true
				}
			}
			if !st.Enforced {
				st.Reason = reasonCancelled
			}
		case r.Kind == KindPort && r.Action == Allow:
			st.Enforced = cancels[i]
			st.Reason = reasonCancels
			if !st.Enforced {
				st.Reason = reasonNeedsFilter
			}
		default:
			st.Reason = reasonNeedsFilter
		}
		out.Status = append(out.Status, st)
	}

	// Lists that are on, built-in ones in catalogue order, then the person's
	// own in the order added. A block list blocks the addresses of each of
	// its names going out, with the guards of resolved. An allow list puts
	// the addresses of each of its names where an allow domain rule puts
	// them, in both directions, so it wins over every block of the same or a
	// wider target.
	var names []string
	hits := func(set map[string]struct{}, domains []string) []string {
		if set != nil && in.Names != nil {
			// A list of 300,000 names: only the names that can give an
			// address are looked up, in the order of the list.
			if names == nil {
				names = in.Names()
				if names == nil {
					names = []string{}
				}
			}
			return listHits(set, names)
		}
		hs := make([]string, 0, len(domains))
		for _, d := range domains {
			if h, ok := canonicalHost(d); ok {
				hs = append(hs, h)
			}
		}
		return hs
	}
	for _, l := range catalogue {
		if !s.ListOn(l.ID) {
			continue
		}
		if l.Category == CategoryGeography {
			// A geography list blocks its country both ways, as a country
			// rule with direction both does. Its rank is that of a rule's
			// value, so a rule that blocks the same range keeps its label.
			var ps []netip.Prefix
			if in.Country != nil {
				for _, p := range in.Country(l.Country) {
					ps = append(ps, withoutLocal(p)...)
				}
			}
			if len(ps) > 0 {
				add(Block, Both, ps, labelOf{BlockedBy{Text: l.Name + " (" + l.ID + ")", List: l.ID}, rankValue})
				countries[l.Country] = l.Name
				mark(Block, "country:"+l.Country, Both)
			}
			continue
		}
		for _, h := range hits(in.ListSets[l.ID], in.Lists[l.ID]) {
			add(Block, Out, resolved(in, h, true, true), labelOf{BlockedBy{Text: h + " (" + l.ID + ")", List: l.ID}, rankList})
		}
	}
	for _, l := range in.UserLists {
		if !IsUserListID(l.ID) || !s.ListOn(l.ID) {
			continue
		}
		switch l.Action {
		case ListBlock:
			for _, h := range hits(in.UserSets[l.ID], l.Domains) {
				add(Block, Out, resolved(in, h, true, true), labelOf{BlockedBy{Text: h + " (" + l.Name + ")", List: l.ID}, rankList})
			}
		case ListAllow:
			for _, h := range hits(in.UserSets[l.ID], l.Domains) {
				add(Allow, Both, resolved(in, h, true, false), labelOf{})
			}
		}
	}

	out.Tables = map[string][]string{}
	out.Labels = map[string]map[netip.Prefix]BlockedBy{}
	for _, d := range []Direction{Out, In} {
		name := TableOut
		if d == In {
			name = TableIn
		}
		entries, cut := tables[d].entries()
		out.Tables[name] = entries
		out.Cut = out.Cut || cut
		ls := make(map[netip.Prefix]BlockedBy, len(labels[d]))
		for p, l := range labels[d] {
			ls[p] = l.by
		}
		out.Labels[name] = ls
	}

	open := func(key string) bool {
		for d := range blockedDirs[key] {
			if !allowedDirs[key][d] {
				return false
			}
		}
		return true
	}
	for c := range countries {
		if open("country:" + c) {
			delete(countries, c)
		}
	}
	for v := range cities {
		if open("city:" + v) {
			delete(cities, v)
		}
	}
	out.Places = places(countries, cities, in)

	var lines []portLine
	for l := range blockLines {
		if !cancelled[l] {
			lines = append(lines, l)
		}
	}
	sort.Slice(lines, func(i, j int) bool {
		a, b := lines[i], lines[j]
		if a.dir != b.dir {
			return a.dir == Out
		}
		if a.p.proto != b.p.proto {
			return a.p.proto < b.p.proto
		}
		if a.p.low != b.p.low {
			return a.p.low < b.p.low
		}
		return a.p.high < b.p.high
	})
	var sb strings.Builder
	sb.WriteString(anchorHead)
	for _, l := range lines {
		sb.WriteString("block drop " + string(l.dir) + " quick on ! lo0 proto " + l.p.proto +
			" from any to any port " + l.p.pf() + "\n")
	}
	out.Anchor = sb.String()
	return out
}

// places gives the places of Output.Places: countries by code, then cities
// by value.
func places(countries map[string]string, cities map[string]bool, in Inputs) []GeoPlace {
	codes := make([]string, 0, len(countries))
	for c := range countries {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	values := make([]string, 0, len(cities))
	for v := range cities {
		values = append(values, v)
	}
	sort.Strings(values)
	out := make([]GeoPlace, 0, len(codes)+len(values))
	for _, c := range codes {
		out = append(out, GeoPlace{Kind: KindCountry, Code: c, Name: countries[c]})
	}
	for _, v := range values {
		cc, name, _ := ParseCityValue(v)
		p := GeoPlace{Kind: KindCity, Value: v, Name: name, Country: cc}
		if in.CityPoint != nil {
			if lon, lat, ok := in.CityPoint(cc, name); ok {
				p.Lon, p.Lat, p.HasPoint = lon, lat, true
			}
		}
		out = append(out, p)
	}
	return out
}

// ListSet makes the set of a list's domains in canonical form, for
// Inputs.ListSets. A domain that is not valid is left out, as Generate leaves
// it out of the list.
func ListSet(domains []string) map[string]struct{} {
	set := make(map[string]struct{}, len(domains))
	for _, d := range domains {
		if h, ok := canonicalHost(d); ok {
			set[h] = struct{}{}
		}
	}
	return set
}

// listHits gives the names that are in set, sorted, each once: the order a
// sorted list asks for them.
func listHits(set map[string]struct{}, names []string) []string {
	var hit []string
	for _, n := range names {
		if _, ok := set[n]; ok {
			hit = append(hit, n)
		}
	}
	sort.Strings(hit)
	return slices.Compact(hit)
}

// resolved gives the addresses learned for a name as host prefixes, leaving
// out loopback and unspecified addresses always, and every address geo.Local
// calls local and every address of in.Keep when block is set: a block made
// from a DNS answer never reaches the local network, a DNS server or the
// gateway.
func resolved(in Inputs, name string, subdomains, block bool) []netip.Prefix {
	if in.Resolved == nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range in.Resolved(name, subdomains) {
		if !a.IsValid() {
			continue
		}
		a = a.Unmap().WithZone("")
		if a.IsLoopback() || a.IsUnspecified() || (block && (geo.Local(a) || kept(in.Keep, a))) {
			continue
		}
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out
}

// localNets cover every address geo.Local calls local.
var localNets = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("::ffff:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

// withoutLocal gives the parts of a prefix that hold no local address.
func withoutLocal(p netip.Prefix) []netip.Prefix {
	if !p.IsValid() {
		return nil
	}
	p = p.Masked()
	if p.Addr().Is4In6() || p.Addr().Zone() != "" {
		return nil
	}
	for _, l := range localNets {
		if !l.Overlaps(p) {
			continue
		}
		if l.Bits() <= p.Bits() {
			return nil
		}
		lo, hi := halves(p)
		return append(withoutLocal(lo), withoutLocal(hi)...)
	}
	return []netip.Prefix{p}
}

// halves splits a prefix into its two halves.
func halves(p netip.Prefix) (netip.Prefix, netip.Prefix) {
	b := p.Addr().AsSlice()
	n := p.Bits()
	lo, _ := netip.AddrFromSlice(b)
	b[n/8] |= 1 << (7 - n%8)
	hi, _ := netip.AddrFromSlice(b)
	return netip.PrefixFrom(lo, n+1), netip.PrefixFrom(hi, n+1)
}

// entries gives the sorted table entries: allowed prefixes negated, blocked
// prefixes that are not also allowed plain. At MaxTableEntries it stops,
// keeping the negated entries first, and says it cut.
func (t *tableSet) entries() ([]string, bool) {
	type entry struct {
		p   netip.Prefix
		neg bool
	}
	var es []entry
	for p := range t.allow {
		es = append(es, entry{p, true})
	}
	for p := range t.block {
		if !t.allow[p] {
			es = append(es, entry{p, false})
		}
	}
	less := func(a, b entry) bool {
		if c := a.p.Addr().Compare(b.p.Addr()); c != 0 {
			return c < 0
		}
		return a.p.Bits() < b.p.Bits()
	}
	sort.Slice(es, func(i, j int) bool {
		if es[i].neg != es[j].neg {
			return es[i].neg
		}
		return less(es[i], es[j])
	})
	cut := false
	if len(es) > MaxTableEntries {
		es, cut = es[:MaxTableEntries], true
	}
	sort.Slice(es, func(i, j int) bool { return less(es[i], es[j]) })
	out := make([]string, 0, len(es))
	for _, e := range es {
		s := e.p.String()
		if e.p.Bits() == e.p.Addr().BitLen() {
			s = e.p.Addr().String()
		}
		if e.neg {
			s = "!" + s
		}
		out = append(out, s)
	}
	return out, cut
}

// kept says whether a is one of the addresses a name may never block.
func kept(keep []netip.Addr, a netip.Addr) bool {
	for _, k := range keep {
		if k.IsValid() && k.Unmap().WithZone("") == a {
			return true
		}
	}
	return false
}
