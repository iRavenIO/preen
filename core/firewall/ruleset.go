package firewall

import (
	"math"
	"net/netip"
	"slices"
	"sort"
	"strings"

	"github.com/iRavenIO/preen/core/geo"
)

// MaxTableEntries is the most entries the two tables get together. pf counts
// all tables of the Mac against one limit, taken to be 200,000, so room is left
// for the tables of other programs.
const MaxTableEntries = 190000

// Table names.
const (
	TableOut = "preen_block_out"
	TableIn  = "preen_block_in"
)

// ReasonWaitingData is why a country rule or a list is on and does not block:
// its data is not on this Mac. It blocks by itself once the data is installed.
const ReasonWaitingData = "Waiting for data. Sign in to get it."

// ReasonDamagedData is that reason when the data file is there and cannot be
// used.
const ReasonDamagedData = "The data file is damaged. Sign in to get it anew."

// Status reasons shown in the window.
const (
	reasonOff          = "The firewall is off."
	reasonNeedsFilter  = "Needs the network filter. Turn it on in the Firewall screen."
	reasonNoAddress    = "No address seen yet."
	reasonBlocksSeen   = "Blocks the addresses seen so far."
	reasonAllowsSeen   = "Allows the addresses seen so far."
	reasonNoRanges     = "No ranges known for this country."
	reasonNoCity       = "No ranges known for this city."
	reasonCancelled    = "An allow rule cancels it."
	reasonCancels      = "Cancels the matching block rule."
	reasonPartlyOpened = "An allow rule opens part of it."
	reasonTooLarge     = "Too many ranges for the firewall to load."
	reasonInvalid      = "The rule is not valid."
	reasonExpired      = "Its end time has passed."
	reasonAnswersToo   = "Answers from these addresses are dropped too."
)

// The reasons the helper changes by what the network filter says.
const (
	ReasonNeedsFilter = reasonNeedsFilter
	ReasonFilterKind  = "The network filter cannot do this kind of rule."
	// Anybody can write an identifier into a program, so the filter lets an allow
	// without a team count only for code by Apple.
	ReasonAllowNoTeam = "Without the developer's team id this rule allows nothing."
	// ReasonOwnApp is that of a block of Preen itself, which the filter never carries out.
	ReasonOwnApp     = "Preen's own connections are never blocked."
	ReasonNoAddress  = reasonNoAddress
	ReasonBlocksSeen = reasonBlocksSeen
	ReasonAllowsSeen = reasonAllowsSeen
	// ReasonTooManyAddresses is that of a rule for one app and a name with more
	// addresses than the filter's table has room for.
	ReasonTooManyAddresses = "This name has too many addresses for the network filter."
)

const anchorHead = "# Preen firewall. Written by Preen; do not edit.\n" +
	"table <" + TableOut + "> persist\n" +
	"table <" + TableIn + "> persist\n" +
	"block drop out quick on ! lo0 from any to <" + TableOut + ">\n" +
	// Only new TCP connections are dropped, so that the answers to what the
	// Mac opens itself still arrive. Every other kind that carries data is dropped.
	"block drop in quick on ! lo0 proto tcp from <" + TableIn + "> to any flags S/SA\n" +
	"block drop in quick on ! lo0 proto { udp icmp icmp6 gre esp ah sctp ipv6 ipencap } from <" + TableIn + "> to any\n"

// Inputs are what Generate needs besides the rule file.
type Inputs struct {
	// Country gives the ranges of a country; nil gives none.
	Country func(code string) []netip.Prefix
	// CountryDamaged says that Country is nil because the table is damaged.
	CountryDamaged bool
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
	// CutSources says, for each rule or list that lost addresses, how many it
	// kept and how many it lost, because a table passed MaxTableEntries or the
	// rule's own count passed it. Empty when nothing was cut.
	CutSources []CutSource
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
	// Guarded names the guard names (guard.go) that a block rule or a list
	// would have blocked and that stayed reachable, sorted. Empty when none.
	Guarded []string
	// Ports are the port lines of the anchor, as pf gets them: the block port
	// rules that no allow port rule cancels, in the order of the anchor.
	Ports []PortLine
	// AppNames are the rules for one app and a name that are on, in the order of
	// the rules, with the addresses seen for the name. pf cannot carry them out;
	// the network filter gets the addresses for that app. It is not part of
	// sameSet.
	AppNames []AppName
}

// AppName is a rule for one app and a name, and the addresses seen for the
// name, sorted, each once. Kind and Value are those of the rule, so that
// addresses of an earlier value are never taken for a new one.
type AppName struct {
	ID    string
	Kind  Kind
	Value string
	Addrs []netip.Addr
}

// PortLine is one "block drop <dir> quick ... port" line of the anchor. For
// Out the port is the port of the remote end; for In it is the port of this
// Mac, as pf matches the destination of an incoming packet. By says which rule
// made the line.
type PortLine struct {
	Dir       Direction
	Proto     string
	Low, High int
	By        BlockedBy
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
	// Size is how many addresses the place blocks, as the largest of its
	// blocking rules or lists counts them. The window never sees it; it
	// orders the places when there are too many to send.
	Size float64
	// Partly says that pf lets some addresses of the place through.
	Partly bool
}

// RuleStatus says whether pf carries out a rule, and why not.
type RuleStatus struct {
	ID       string
	Enforced bool
	Reason   string
}

// subtractPorts gives what is left of lo..hi when the holes (ports an allow
// rule names) are taken out, in order.
func subtractPorts(lo, hi int, holes [][2]int) [][2]int {
	sort.Slice(holes, func(i, j int) bool { return holes[i][0] < holes[j][0] })
	var out [][2]int
	at := lo
	for _, h := range holes {
		if h[0] > at {
			out = append(out, [2]int{at, min(h[0]-1, hi)})
		}
		if h[1]+1 > at {
			at = h[1] + 1
		}
		if at > hi {
			return out
		}
	}
	if at <= hi {
		out = append(out, [2]int{at, hi})
	}
	return out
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
	// block and allow hold, per prefix, the sources that put it there.
	block map[netip.Prefix][]int
	allow map[netip.Prefix][]int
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
		Out: {block: map[netip.Prefix][]int{}, allow: map[netip.Prefix][]int{}},
		In:  {block: map[netip.Prefix][]int{}, allow: map[netip.Prefix][]int{}},
	}
	// srcs are the rules and lists that put entries in the tables, in the
	// order they first did.
	var srcs []source
	srcIndex := map[string]int{}
	src := func(id, name string, tier int) int {
		if i, ok := srcIndex[id]; ok {
			return i
		}
		srcs = append(srcs, source{id: id, name: name, tier: tier})
		srcIndex[id] = len(srcs) - 1
		return len(srcs) - 1
	}
	// tooLarge are the sources left out whole because their own count passes
	// the limit of a table.
	var tooLarge []CutSource
	// labels holds, per direction, the label of each blocked prefix. A name
	// label (domain or host rule) wins over a list id, which wins over a value.
	labels := map[Direction]map[netip.Prefix]labelOf{Out: {}, In: {}}
	// rulePs are the prefixes each block rule put in the tables, by source.
	rulePs := map[int][]netip.Prefix{}
	add := func(a Action, d Direction, ps []netip.Prefix, l labelOf, from int) {
		if a == Block && srcs[from].tier == tierRule {
			rulePs[from] = ps
		}
		for _, dd := range dirs(d) {
			t := tables[dd]
			for _, p := range ps {
				if a == Allow {
					t.allow[p] = appendSource(t.allow[p], from)
				} else {
					t.block[p] = appendSource(t.block[p], from)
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
	// placePs holds the prefixes a place blocks, per direction, and sizes how
	// many addresses that is.
	placePs := map[string]map[Direction][]netip.Prefix{}
	sizes := map[string]float64{}
	mark := func(a Action, key string, d Direction, ps []netip.Prefix) {
		m := blockedDirs
		if a == Allow {
			m = allowedDirs
		}
		if m[key] == nil {
			m[key] = map[Direction]bool{}
		}
		for _, x := range dirs(d) {
			m[key][x] = true
			if a == Block {
				if placePs[key] == nil {
					placePs[key] = map[Direction][]netip.Prefix{}
				}
				placePs[key][x] = append(placePs[key][x], ps...)
			}
		}
		if a == Block {
			n := 0.0
			for _, p := range ps {
				n += math.Ldexp(1, p.Addr().BitLen()-p.Bits())
			}
			if n > sizes[key] {
				sizes[key] = n
			}
		}
	}

	// gin is the input with the addresses of the guard names kept too. A block
	// uses it only when its name reaches a guard name (inFor); any other block
	// uses in, so an address a DNS server adds to a guard answer is not kept
	// out of a block that names no guard. A person's own rule for exactly one
	// guard name uses in as it came. guardedSet names the guard names a block
	// reached.
	gin := withGuards(in)
	inFor := func(name string, subdomains bool) Inputs {
		if len(guardHits(name, subdomains)) > 0 {
			return gin
		}
		return in
	}
	guardedSet := map[string]bool{}
	reach := func(name string, subdomains bool) {
		for _, g := range guardHits(name, subdomains) {
			guardedSet[g] = true
		}
	}
	// nameAddrs gives the addresses a domain or host rule counts for.
	nameAddrs := func(r Rule) []netip.Prefix {
		ri := gin
		if r.Action == Block {
			if isGuardName(r.Value) {
				ri = in // the person's own choice
			} else {
				reach(r.Value, r.Subdomains())
				ri = inFor(r.Value, r.Subdomains())
			}
		}
		return resolved(ri, r.Value, r.Subdomains(), r.Action == Block)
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

	// Port lines. An allow port rule opens the ports it names: they are taken
	// out of every block port rule of the same direction and protocol, so a
	// narrower allow inside a blocked range splits the block line around it.
	// The anchor never holds a pass line, so an allow opens only what it names
	// and never an address an earlier line drops.
	blockLines := map[portLine][]int{} // line -> rules that make it
	partly := map[int]bool{}           // block rules an allow opened in part
	keptDirs := map[int]int{}          // block rule -> directions with a line left
	cancels := map[int]bool{}          // allow rules that open a blocked port
	allows := map[portLine][]int{}     // allow rules per direction and protocol
	for i, r := range rules {
		if !valid[i] || r.App != nil || r.Kind != KindPort || r.Action != Allow {
			continue
		}
		p, _ := parsePort(r.Value)
		for _, d := range dirs(r.Direction) {
			k := portLine{d, port{proto: p.proto}}
			allows[k] = append(allows[k], i)
		}
	}
	for i, r := range rules {
		if !valid[i] || r.App != nil || r.Kind != KindPort || r.Action != Block {
			continue
		}
		p, _ := parsePort(r.Value)
		for _, d := range dirs(r.Direction) {
			var holes [][2]int
			for _, j := range allows[portLine{d, port{proto: p.proto}}] {
				q, _ := parsePort(rules[j].Value)
				if q.high >= p.low && q.low <= p.high {
					holes = append(holes, [2]int{q.low, q.high})
					cancels[j] = true
				}
			}
			segs := subtractPorts(p.low, p.high, holes)
			if len(holes) > 0 {
				partly[i] = true
			}
			if len(segs) == 0 {
				continue
			}
			keptDirs[i]++
			for _, sg := range segs {
				l := portLine{d, port{p.proto, sg[0], sg[1]}}
				blockLines[l] = append(blockLines[l], i)
			}
		}
	}

	for i, r := range rules {
		st := RuleStatus{ID: r.ID}
		self := func() int { return src(r.ID, r.Value, tierRule) }
		switch {
		case !valid[i] && r.Off:
		case !valid[i] && r.Expired(now):
			st.Reason = reasonExpired
		case !valid[i]:
			st.Reason = reasonInvalid
		case r.App != nil:
			st.Reason = reasonNeedsFilter
			if r.Kind == KindDomain || r.Kind == KindHost {
				n := AppName{ID: r.ID, Kind: r.Kind, Value: r.Value}
				for _, p := range nameAddrs(r) {
					n.Addrs = append(n.Addrs, p.Addr())
				}
				slices.SortFunc(n.Addrs, netip.Addr.Compare)
				n.Addrs = slices.Compact(n.Addrs)
				out.AppNames = append(out.AppNames, n)
			}
		case r.Kind == KindIP:
			a := netip.MustParseAddr(r.Value)
			add(r.Action, r.Direction, []netip.Prefix{netip.PrefixFrom(a, a.BitLen())}, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue}, self())
			st.Enforced = true
		case r.Kind == KindRange:
			add(r.Action, r.Direction, []netip.Prefix{netip.MustParsePrefix(r.Value)}, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue}, self())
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
				if in.Country == nil {
					st.Reason = ReasonWaitingData
					if in.CountryDamaged {
						st.Reason = ReasonDamagedData
					}
				}
				break
			}
			if n := tableCount(ps); n > MaxTableEntries {
				tooLarge = append(tooLarge, CutSource{ID: r.ID, Name: r.Value, Dropped: n, Reason: CutTooLarge})
				st.Reason = reasonTooLarge
				break
			}
			add(r.Action, r.Direction, ps, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue}, self())
			st.Enforced = true
			mark(r.Action, "country:"+r.Value, r.Direction, ps)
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
			if n := tableCount(ps); n > MaxTableEntries {
				tooLarge = append(tooLarge, CutSource{ID: r.ID, Name: r.Value, Dropped: n, Reason: CutTooLarge})
				st.Reason = reasonTooLarge
				break
			}
			add(r.Action, r.Direction, ps, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankValue}, self())
			st.Enforced = true
			mark(r.Action, "city:"+r.Value, r.Direction, ps)
			if r.Action == Block {
				cities[r.Value] = true
			}
		case r.Kind == KindDomain || r.Kind == KindHost:
			ps := nameAddrs(r)
			if len(ps) == 0 {
				st.Reason = reasonNoAddress
				break
			}
			add(r.Action, r.Direction, ps, labelOf{BlockedBy{Text: r.Value, Rule: r.ID}, rankName}, self())
			st.Enforced = true
			st.Reason = reasonBlocksSeen
			if r.Action == Allow {
				st.Reason = reasonAllowsSeen
			}
		case r.Kind == KindPort && r.Action == Block:
			st.Enforced = keptDirs[i] > 0
			switch {
			case !st.Enforced:
				st.Reason = reasonCancelled
			case partly[i]:
				st.Reason = reasonPartlyOpened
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
			if n := tableCount(ps); n > MaxTableEntries {
				tooLarge = append(tooLarge, CutSource{ID: l.ID, Name: l.Name, Dropped: n, Reason: CutTooLarge})
				continue
			}
			if len(ps) > 0 {
				add(Block, Both, ps, labelOf{BlockedBy{Text: l.Name + " (" + l.ID + ")", List: l.ID}, rankValue}, src(l.ID, l.Name, listTier(l.Category, false)))
				countries[l.Country] = l.Name
				mark(Block, "country:"+l.Country, Both, ps)
			}
			continue
		}
		for _, h := range hits(in.ListSets[l.ID], in.Lists[l.ID]) {
			reach(h, true)
			add(Block, Out, resolved(inFor(h, true), h, true, true), labelOf{BlockedBy{Text: h + " (" + l.ID + ")", List: l.ID}, rankList}, src(l.ID, nameOr(l.Name, l.ID), listTier(l.Category, false)))
		}
	}
	for _, l := range in.UserLists {
		if !IsUserListID(l.ID) || !s.ListOn(l.ID) {
			continue
		}
		switch l.Action {
		case ListBlock:
			for _, h := range hits(in.UserSets[l.ID], l.Domains) {
				reach(h, true)
				add(Block, Out, resolved(inFor(h, true), h, true, true), labelOf{BlockedBy{Text: h + " (" + l.Name + ")", List: l.ID}, rankList}, src(l.ID, l.Name, listTier(CategoryCustom, true)))
			}
		case ListAllow:
			for _, h := range hits(in.UserSets[l.ID], l.Domains) {
				add(Allow, Both, resolved(in, h, true, false), labelOf{}, src(l.ID, l.Name, listTier(CategoryCustom, true)))
			}
		}
	}

	out.Tables = map[string][]string{}
	out.Labels = map[string]map[netip.Prefix]BlockedBy{}
	cutCounts := make([]cutCount, len(srcs))
	entries, cut := tableEntries([]*tableSet{tables[Out], tables[In]}, srcs, cutCounts)
	out.Cut = cut
	for n, d := range []Direction{Out, In} {
		name := TableOut
		if d == In {
			name = TableIn
		}
		out.Tables[name] = entries[n]
		ls := make(map[netip.Prefix]BlockedBy, len(labels[d]))
		for p, l := range labels[d] {
			ls[p] = l.by
		}
		out.Labels[name] = ls
	}

	out.CutSources = cutSources(srcs, cutCounts, tooLarge)
	for g := range guardedSet {
		out.Guarded = append(out.Guarded, g)
	}
	sort.Strings(out.Guarded)

	// A place is open when every blocked direction is allowed by a rule of the
	// same place, or when pf drops none of the addresses of its ranges: the
	// entries are cancelled or covered by longer allow entries. A place of
	// which some addresses pass is listed as partly blocked. A cut table is not
	// known well enough to say, so the place stays listed, not as partly.
	var idx map[Direction]*tableIndex
	index := func(d Direction) *tableIndex {
		if idx == nil {
			idx = map[Direction]*tableIndex{
				Out: newTableIndex(out.Tables[TableOut]),
				In:  newTableIndex(out.Tables[TableIn]),
			}
		}
		return idx[d]
	}
	// A block rule says so when the tables do not drop what it names. out.Status
	// has one entry per rule, in order.
	for i, r := range rules {
		from, ok := srcIndex[r.ID]
		if !ok || !valid[i] || r.Action != Block || rulePs[from] == nil {
			continue
		}
		dropped, passed := false, false
		for _, d := range dirs(r.Direction) {
			for _, p := range rulePs[from] {
				if dropped && passed {
					break
				}
				a, b := index(d).covers(p.Masked())
				dropped, passed = dropped || a, passed || b
			}
		}
		st, lost := &out.Status[i], cutCounts[from]
		switch {
		case !dropped && lost.kept == 0 && lost.dropped > 0:
			st.Enforced, st.Reason = false, reasonTooLarge
		case !dropped:
			st.Enforced, st.Reason = false, reasonCancelled
		case passed && lost.dropped == 0:
			st.Enforced, st.Reason = true, reasonPartlyOpened
		case r.Direction == In && st.Reason == "":
			st.Reason = reasonAnswersToo
		}
	}
	placePartly := map[string]bool{}
	open := func(key string) bool {
		dropped, passed := false, false
		for d := range blockedDirs[key] {
			if allowedDirs[key][d] {
				continue
			}
			if out.Cut {
				return false
			}
			for _, p := range placePs[key][d] {
				a, b := index(d).covers(p.Masked())
				dropped, passed = dropped || a, passed || b
				if dropped && passed {
					placePartly[key] = true
					return false
				}
			}
		}
		return !dropped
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
	out.Places = places(countries, cities, sizes, in)
	for i, g := range out.Places {
		out.Places[i].Partly = placePartly[string(g.Kind)+":"+g.Code+g.Value]
	}

	var lines []portLine
	for l := range blockLines {
		lines = append(lines, l)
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
			" from any to any port " + l.p.pf())
		if l.dir == In && l.p.proto == "tcp" {
			sb.WriteString(" flags S/SA")
		}
		sb.WriteString("\n")
		by := BlockedBy{Text: l.p.String()}
		if ix := blockLines[l]; len(ix) > 0 {
			by = BlockedBy{Text: rules[ix[0]].Value, Rule: rules[ix[0]].ID}
		}
		out.Ports = append(out.Ports, PortLine{Dir: l.dir, Proto: l.p.proto, Low: l.p.low, High: l.p.high, By: by})
	}
	out.Anchor = sb.String()
	return out
}

// places gives the places of Output.Places: countries by code, then cities
// by value.
func places(countries map[string]string, cities map[string]bool, sizes map[string]float64, in Inputs) []GeoPlace {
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
		out = append(out, GeoPlace{Kind: KindCountry, Code: c, Name: countries[c], Size: sizes["country:"+c]})
	}
	for _, v := range values {
		cc, name, _ := ParseCityValue(v)
		p := GeoPlace{Kind: KindCity, Value: v, Name: name, Country: cc, Size: sizes["city:"+v]}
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
		if a.IsLoopback() || a.IsUnspecified() || (block && neverByName(in.Keep, a)) {
			continue
		}
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out
}

// nat64 is the range in which a network with only IPv6 gives IPv4 hosts.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// neverByName says whether a block made from a name may not take a. An address
// of nat64 is judged by the IPv4 address in its last four bytes.
func neverByName(keep []netip.Addr, a netip.Addr) bool {
	if kept(keep, a) {
		return true
	}
	if nat64.Contains(a) {
		b := a.As16()
		a = netip.AddrFrom4([4]byte(b[12:]))
		return geo.Local(a) || kept(keep, a)
	}
	return geo.Local(a)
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

// The tiers of a source. A full table drops the entries of the highest tier
// first, so the lower the tier, the longer its entries stay.
const (
	tierAllow    = iota // an allow: never cut before a block
	tierRule            // the person's own rules
	tierSecurity        // the security lists
	tierOwnList         // the person's own lists
	tierOther           // every other built-in list
)

// listTier is the one place that says in which order lists are cut: after the
// person's own rules come the security lists (malware, phishing,
// cryptomining), then the person's own lists, then the other built-in lists.
// The last are cut first.
func listTier(category string, own bool) int {
	switch {
	case own:
		return tierOwnList
	case category == CategorySecurity:
		return tierSecurity
	}
	return tierOther
}

// source is a rule or list that puts entries in the tables.
type source struct {
	id, name string
	tier     int
}

// cutCount is what one source kept and lost, as the largest of its tables.
type cutCount struct{ kept, dropped int }

// CutTooLarge is the reason of a rule or list whose own ranges pass the limit
// of a table: it is not loaded at all.
const CutTooLarge = "too-large"

// CutSource is a rule or list that lost addresses to the limit of a table.
type CutSource struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kept    int    `json:"kept"`
	Dropped int    `json:"dropped"`
	Reason  string `json:"reason,omitempty"`
}

func appendSource(l []int, i int) []int {
	if len(l) > 0 && l[len(l)-1] == i {
		return l
	}
	return append(l, i)
}

// tableCount is how many table entries the prefixes make.
func tableCount(ps []netip.Prefix) int {
	if len(ps) <= MaxTableEntries {
		return len(ps)
	}
	seen := make(map[netip.Prefix]struct{}, len(ps))
	for _, p := range ps {
		seen[p.Masked()] = struct{}{}
	}
	return len(seen)
}

// cutSources makes the list of CutSource: the sources that lost entries, the
// first cut first, then the ones left out whole.
func cutSources(srcs []source, counts []cutCount, tooLarge []CutSource) []CutSource {
	var out []CutSource
	order := make([]int, 0, len(srcs))
	for i := range srcs {
		if counts[i].dropped > 0 {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := srcs[order[a]], srcs[order[b]]
		if x.tier != y.tier {
			return x.tier > y.tier
		}
		return x.id < y.id
	})
	for _, i := range order {
		out = append(out, CutSource{ID: srcs[i].id, Name: srcs[i].name, Kept: counts[i].kept, Dropped: counts[i].dropped})
	}
	sort.SliceStable(tooLarge, func(a, b int) bool { return tooLarge[a].ID < tooLarge[b].ID })
	return append(out, tooLarge...)
}

// tableEntries gives the sorted entries of each table: allowed prefixes
// negated, blocked prefixes that are not also allowed plain. At MaxTableEntries
// over all tables it stops and says it cut. Allows stay first; blocks stay by the tier of their best
// source (the person's own rules, security lists, own lists, other lists),
// and by address within a tier. The entries left out are counted into counts
// for each source that wanted them.
func tableEntries(tables []*tableSet, srcs []source, counts []cutCount) ([][]string, bool) {
	type entry struct {
		p    netip.Prefix
		neg  bool
		tier int
		from []int
		tab  int
	}
	var es []entry
	for tab, t := range tables {
		for p, from := range t.allow {
			es = append(es, entry{p, true, tierAllow, from, tab})
		}
		for p, from := range t.block {
			if _, allowed := t.allow[p]; allowed {
				continue
			}
			tier := tierOther
			for _, i := range from {
				tier = min(tier, srcs[i].tier)
			}
			es = append(es, entry{p, false, tier, from, tab})
		}
	}
	less := func(a, b entry) bool {
		if c := a.p.Addr().Compare(b.p.Addr()); c != 0 {
			return c < 0
		}
		return a.p.Bits() < b.p.Bits()
	}
	sort.Slice(es, func(i, j int) bool {
		if es[i].tier != es[j].tier {
			return es[i].tier < es[j].tier
		}
		if es[i].p != es[j].p {
			return less(es[i], es[j])
		}
		return es[i].tab < es[j].tab
	})
	cut := false
	if len(es) > MaxTableEntries {
		cut = true
		kept := make([][]int, len(tables))
		lost := make([][]int, len(tables))
		for tab := range tables {
			kept[tab], lost[tab] = make([]int, len(counts)), make([]int, len(counts))
		}
		for n, e := range es {
			for _, i := range e.from {
				if n < MaxTableEntries {
					kept[e.tab][i]++
				} else {
					lost[e.tab][i]++
				}
			}
		}
		for tab := range tables {
			for i := range counts {
				counts[i].kept = max(counts[i].kept, kept[tab][i])
				counts[i].dropped = max(counts[i].dropped, lost[tab][i])
			}
		}
		es = es[:MaxTableEntries]
	}
	sort.Slice(es, func(i, j int) bool { return less(es[i], es[j]) })
	out := make([][]string, len(tables))
	for tab := range out {
		out[tab] = []string{}
	}
	for _, e := range es {
		s := e.p.String()
		if e.p.Bits() == e.p.Addr().BitLen() {
			s = e.p.Addr().String()
		}
		if e.neg {
			s = "!" + s
		}
		out[e.tab] = append(out[e.tab], s)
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

// nameOr gives name, or fallback when a catalogue entry has no name of its own.
func nameOr(name, fallback string) string {
	if name != "" {
		return name
	}
	return fallback
}
