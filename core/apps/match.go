package apps

import (
	"regexp"
	"sort"
	"strings"

	"gitlab.com/koushamad/preen/core/catalogue"
)

// How an entry was tied to an app. See design section 5.
const (
	// MatchID: the entry's name, without the form's suffix, is the app's id.
	MatchID = "id"
	// MatchContainer: the container's own metadata names the app's id.
	MatchContainer = "container"
	// MatchName: the weaker claim, an exact unique app name, or an id that
	// many apps ship unchanged (Part.Generic). Never ticked for the person.
	MatchName = "name"
)

// Candidate is one entry the caller found one level deep in a location.
type Candidate struct {
	Name string
	// IsDir is true for a real folder and IsFile for a regular file. A link,
	// or any other kind of entry, has both false and so matches nothing: the
	// caller must not follow a link to decide. Which kind a form needs is
	// fixed by the matcher (see kindWanted).
	IsDir  bool
	IsFile bool
	// ContainerID is the id the container's metadata names, read by
	// ReadContainerID, empty when the folder has no metadata file or the
	// location is not Containers. ContainerErr is true when the metadata
	// exists and could not be read. Such an entry has no container match and
	// is never a leftover.
	ContainerID  string
	ContainerErr bool
}

// Listing is what the caller found in one location. The matcher never touches
// the disk. The location is looked up in the catalogue's table by its path;
// the table's row (part, forms, leftover flag) is the one that counts, so a
// caller cannot invent a form. A listing of a location that is not in the table
// is ignored.
type Listing struct {
	Location catalogue.AppLocation
	Entries  []Candidate
}

// Part is one entry tied to one or more apps.
type Part struct {
	// Location is the table's location path, Name the entry's name and Part
	// the location's part (support, container, ...).
	Location string
	Name     string
	Part     string
	// Match is MatchID, MatchContainer or MatchName.
	Match string
	// ID is the matched id as the first bundle that carries it wrote it. It is
	// empty for a plain name match.
	ID string
	// Apps are the positions in Index.Apps() of every app that carries the id,
	// ascending. More than one only when Shared.
	Apps []int
	// Shared is true when more than one bundle carries the id (design section
	// 5, rule 4).
	Shared bool
	// Generic is true when the id is on the catalogue's list of ids that many
	// apps ship unchanged. Match is then MatchName.
	Generic bool
}

// Leftover is an entry that looks like the data of an app that is gone. It is
// a candidate by the id rules only, the ones that need no disk. Two rules of
// design section 5 are NOT applied here and belong to later steps: the age
// rule (nothing inside changed in the last 30 days, measured in full) and the
// check made again, through Launch Services, when the plan is made and right
// before the item is moved.
type Leftover struct {
	Location string
	Name     string
	Part     string
	// ID is the id the entry's name carries, without the form's suffix.
	ID string
	// Protected is the catalogue's protected kind when the id (or, for a
	// container, the id its metadata names) is on that list, empty otherwise.
	Protected string
}

// Why a leftover candidate was held back.
const (
	// HeldNoEvidence: no entry of container, scripts or saved-state part
	// carries the id, so nothing shows the id ever belonged to an app. Command
	// line tools and libraries leave folders in Application Support, HTTPStorages
	// and WebKit; the system makes the three evidence locations only for apps and
	// their extensions.
	HeldNoEvidence = "no-evidence"
	// HeldNoIDApp: an installed app without a bundle id has a word of its file
	// name in the id. Such an app (a game wrapper) cannot be tied to its data by
	// id, so data that looks like its own is not offered as a leftover.
	HeldNoIDApp = "no-id-app"
)

// Held is a leftover candidate that was not offered, and why.
type Held struct {
	Location string
	Name     string
	ID       string
	// Reason is HeldNoEvidence or HeldNoIDApp. Detail is the file name of the
	// app without an id for HeldNoIDApp, empty otherwise.
	Reason string
	Detail string
}

// Result is what Match found.
type Result struct {
	Parts     []Part
	Leftovers []Leftover
	// HeldBack lists the candidates that passed every leftover rule and were
	// held back by the evidence rule or the apps-without-id rule, in the same
	// order as Leftovers. Like Leftovers it is empty when the index is not
	// complete.
	HeldBack []Held
	// LeftoversOff says why the leftover search gives nothing: the reasons the
	// index is incomplete. Empty when the search ran.
	LeftoversOff []string
	// Unreadable lists the names of containers whose metadata could not be
	// read.
	Unreadable []string
}

var (
	// leftoverIDRE is the shape of a bundle id as the catalogue checks it. A
	// leftover needs at least three parts of it.
	leftoverIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+$`)
)

const appleIDPrefix = "com.apple."

// idWordStop lists the words of an app's file name that never hold a leftover
// back: filler words of product names that appear in many ids. Only words of at
// least four characters are used at all, so the short ones here are listed for
// the reader, not for the code.
var idWordStop = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "game": true, "edition": true,
	"total": true, "mac": true, "app": true, "pro": true, "lite": true, "free": true,
	"plus": true, "desktop": true,
}

// idWords splits a file name into words at anything that is not an ASCII letter
// or digit, lower-cases them and keeps those of at least four characters that
// are not on idWordStop.
func idWords(name string) []string {
	var words []string
	var cur []byte
	flush := func() {
		if w := string(cur); len(w) >= 4 && !idWordStop[w] {
			words = append(words, w)
		}
		cur = cur[:0]
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9':
			cur = append(cur, c)
		case 'A' <= c && c <= 'Z':
			cur = append(cur, c+'a'-'A')
		default:
			flush()
		}
	}
	flush()
	return words
}

// foldASCII lower-cases the ASCII letters of s and leaves every other byte
// alone. The matcher compares with it, never with a Unicode fold: names and
// ids that differ in a non-ASCII byte are different. That can miss a match
// (safe) and can never create one. It folds case even where the file system
// does not: on a case-sensitive home COM.FOO.APP and com.foo.app are two
// folders and both match the app, which is right, since Launch Services and
// the preference system treat bundle ids as case-insensitive.
func foldASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; 'A' <= c && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if 'A' <= b[j] && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func hasSuffixASCII(name, suffix string) bool {
	return len(name) > len(suffix) && foldASCII(name[len(name)-len(suffix):]) == foldASCII(suffix)
}

func isApple(id string) bool {
	return strings.HasPrefix(foldASCII(id), appleIDPrefix)
}

// reduceASCII keeps only the ASCII letters and digits of s, in lower case. It
// is the key of a crude guard against names that differ from an app's name only
// by non-ASCII characters; see matcher.reduced.
func reduceASCII(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9':
			b = append(b, c)
		case 'A' <= c && c <= 'Z':
			b = append(b, c+'a'-'A')
		}
	}
	return string(b)
}

// groupOrTeamID reports whether the first part of id is "group" (any case) or
// has the shape of a team id: exactly ten characters, each an upper-case
// letter or a digit. Application Scripts and Containers carry such prefixes
// (group.net.whatsapp.WhatsApp.shared, 57T9237FN3.desktop.WhatsApp), and a
// team id is shared by every app of a vendor, so they hide their owner from
// the id rules and are never leftovers.
func groupOrTeamID(id string) bool {
	first, _, _ := strings.Cut(id, ".")
	if foldASCII(first) == "group" {
		return true
	}
	if len(first) != 10 {
		return false
	}
	for i := 0; i < len(first); i++ {
		if c := first[i]; !('A' <= c && c <= 'Z') && !('0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

// idParts is how many dot-separated parts id has, 0 when one is empty.
func idParts(id string) int {
	parts := strings.Split(id, ".")
	for _, p := range parts {
		if p == "" {
			return 0
		}
	}
	return len(parts)
}

// kindWanted says what an entry must be for the form that gave its id:
//
//   - the plain forms (id, name, container metadata) need a folder;
//   - the suffix form .savedState needs a folder (a saved window state is a
//     folder);
//   - every other suffix form (.plist, .binarycookies) needs a regular file.
//
// An entry of the other kind is no match and no leftover.
func kindWanted(suffix string) (dir bool) {
	return suffix == "" || foldASCII(suffix) == ".savedstate"
}

func (c Candidate) kindOK(dir bool) bool {
	if dir {
		return c.IsDir
	}
	return c.IsFile
}

// eligible says whether an app gets parts: it has a bundle id, is not one of
// Apple's system apps and its id is not com.apple.*. Apps that are not
// Offerable still get parts.
func eligible(a App) bool {
	return a.BundleID != "" && !a.System && !isApple(a.BundleID)
}

type matcher struct {
	ix  *Index
	cat *catalogue.Catalogue
	// ids maps a folded id to the positions of every app that carries it, as
	// its own id or as a nested id, whatever kind of app that is. written is
	// the id as the first of them wrote it.
	ids     map[string][]int
	written map[string]string
	// names maps a folded name to the positions of every app that has it as
	// file name, bundle name or display name.
	names map[string][]int
	// reduced holds the ASCII letters and digits, in lower case, of every app
	// name (file name, bundle name, display name) that has a non-ASCII byte. A
	// name match is refused when the entry's name reduces to one of them: the
	// names may be the same name written with look-alike characters, which the
	// ASCII fold cannot tell. It is a crude guard that can only refuse.
	reduced   map[string]bool
	protected []catalogue.ProtectedApp
	// evidence is the set of folded ids carried by an entry of a location whose
	// part is container, scripts or saved-state, over every listing given.
	evidence map[string]bool
	// noID lists the installed apps that have no bundle id and are not system
	// apps, with the words of their file names.
	noID []noIDApp
	// gone caches the Launch Services and index answers per folded id.
	// Launch Services compares ids without case, so the answer asked for the
	// first spelling met serves every later spelling.
	gone map[string]bool
}

func newMatcher(ix *Index, cat *catalogue.Catalogue) *matcher {
	m := &matcher{
		ix: ix, cat: cat,
		ids:       map[string][]int{},
		written:   map[string]string{},
		names:     map[string][]int{},
		gone:      map[string]bool{},
		reduced:   map[string]bool{},
		protected: cat.ProtectedApps(),
	}
	addID := func(id string, pos int) {
		if id == "" {
			return
		}
		k := foldASCII(id)
		if _, ok := m.written[k]; !ok {
			m.written[k] = id
		}
		for _, p := range m.ids[k] {
			if p == pos {
				return
			}
		}
		m.ids[k] = append(m.ids[k], pos)
	}
	addName := func(n string, pos int) {
		if n == "" {
			return
		}
		k := foldASCII(n)
		for _, p := range m.names[k] {
			if p == pos {
				return
			}
		}
		m.names[k] = append(m.names[k], pos)
	}
	for i, a := range ix.apps {
		if a.BundleID == "" && !a.System {
			if w := idWords(a.Name); len(w) > 0 {
				m.noID = append(m.noID, noIDApp{name: a.Name, words: w})
			}
		}
		addID(a.BundleID, i)
		for _, n := range a.NestedIDs {
			addID(n, i)
		}
		addName(a.Name, i)
		addName(a.BundleName, i)
		addName(a.DisplayName, i)
		for _, n := range []string{a.Name, a.BundleName, a.DisplayName} {
			if !isASCII(n) {
				if r := reduceASCII(n); r != "" {
					m.reduced[r] = true
				}
			}
		}
	}
	return m
}

// carriers returns the apps that carry id, nil when id is not an id match
// candidate (fewer than two parts) or nobody carries it.
func (m *matcher) carriers(id string) []int {
	if idParts(id) < 2 {
		return nil
	}
	return m.ids[foldASCII(id)]
}

// idPart makes the part for an entry whose id is carried by the given apps. It
// returns false when the entry is claimed but gets no part: one of the carriers
// is a system app, Apple's, or has no bundle id of its own.
func (m *matcher) idPart(loc catalogue.AppLocation, name, id, kind string, carriers []int) (Part, bool) {
	if isApple(id) {
		return Part{}, false
	}
	for _, i := range carriers {
		if !eligible(m.ix.apps[i]) {
			return Part{}, false
		}
	}
	p := Part{
		Location: loc.Location, Name: name, Part: loc.Part, Match: kind,
		ID:     m.written[foldASCII(id)],
		Apps:   append([]int(nil), carriers...),
		Shared: len(carriers) > 1,
	}
	if m.cat.GenericID(id) {
		p.Match = MatchName
		p.Generic = true
	}
	return p, true
}

// cheapOrphan is the part of the leftover test for one id that costs nothing:
// the id has at least three parts of bundle id shape, is not Apple's, a group
// or a team id, is not on the catalogue's lists, no app claims it, the index
// does not hold it or an owner that is its leading part, and it is not a
// leading part of an installed id. Launch Services is not asked here: that is
// goneID, which runs last, only for an id that passed everything else.
func (m *matcher) cheapOrphan(id string) bool {
	switch {
	case !leftoverIDRE.MatchString(id) || idParts(id) < 3,
		isApple(id),
		groupOrTeamID(id),
		m.cat.NeverLeftover(id),
		m.cat.GenericID(id),
		len(m.ids[foldASCII(id)]) > 0:
		return false
	}
	if m.indexOwns(id) {
		return false
	}
	// An id that is a leading part of an installed id (com.foo.bar while
	// com.foo.bar.helper is installed) is shared vendor data. Launch Services
	// cannot answer this direction, so the index is asked.
	return !m.ix.IsPrefixOfInstalled(id)
}

// indexOwns is the part of Index.Installed and Index.HasPrefixOwner that needs
// no Launch Services: the id, or a leading part of it that ends at a dot, is a
// bundle id, a nested id or the id of a running program.
func (m *matcher) indexOwns(id string) bool {
	if _, ok := m.ix.owned[foldASCII(id)]; ok {
		return true
	}
	for i := len(id) - 1; i > 0; i-- {
		if id[i] == '.' {
			if _, ok := m.ix.owned[foldASCII(id[:i])]; ok {
				return true
			}
		}
	}
	return false
}

// goneID asks the index and Launch Services whether nothing installed has the
// id or a leading part of it. It is the only place that asks Launch Services,
// and it is asked last, so that the many names that fail a cheap test cost
// nothing. The answer is cached per folded id. Complete() is read by the caller
// after the last lookup.
func (m *matcher) goneID(id string) bool {
	k := foldASCII(id)
	gone, ok := m.gone[k]
	if !ok {
		gone = !m.ix.Installed(id)
		if gone {
			_, owned := m.ix.HasPrefixOwner(id)
			gone = !owned
		}
		m.gone[k] = gone
	}
	return gone
}

type noIDApp struct {
	name  string
	words []string
}

type work struct {
	idx int
	loc catalogue.AppLocation
	c   Candidate
	// conflict is true when the listings held several copies of this name in
	// this location and the copies differ in any field. Such an entry is
	// claimed, gives no part and no leftover. anyErr is true when any copy had
	// ContainerErr.
	conflict bool
	anyErr   bool
}

// Match ties the entries of the locations to the installed apps and finds the
// leftovers of apps that are gone. It is a pure function of its arguments,
// except that it asks the index (and, through it, Launch Services) about ids
// for the leftover search. The output order is by location in the order of the
// catalogue's table, then by entry name.
//
// The rules are those of design section 5:
//
//   - id match: the name, without the form's suffix, equals an app's bundle id
//     or nested id, compared case-insensitively over ASCII; at least two parts.
//     No prefix, no "contains", no partial match.
//   - container match: the container's metadata id equals an app's id. When
//     the name is an id match of one app and the metadata names another id, the
//     entry is claimed and gives no part to anyone; with the same id, or no
//     metadata, it stays the id match.
//   - name match: only where the location lists the form name, only an ASCII
//     name of at least five characters, equal to the file name, bundle name or
//     display name of exactly one app in the whole index, and only for an entry
//     no app claims by id. It is refused when an app's name with non-ASCII
//     characters reduces to the same ASCII letters and digits.
//   - shared: an id carried by two or more bundles gives one part with all of
//     them.
//   - generic ids: reported as name matches and never leftovers.
//   - system and com.apple.* apps: their entries are claimed, so they are never
//     leftovers and never anyone's name match, but they produce no part.
//   - leftovers: see Leftover and the conditions of design section 5 that need
//     no disk, then two holds (HeldBack): an id with no evidence of an app, and
//     an id that holds a word of an installed app's name when that app has no
//     bundle id. Plus three more: the first part of the id is not "group" or a
//     team id, the id is not a leading part of an installed id, and an
//     entry listed twice with different fields is no leftover. They are given
//     only when the index is complete after the last lookup.
func Match(ix *Index, cat *catalogue.Catalogue, listings []Listing) Result {
	var res Result
	if ix == nil || cat == nil {
		res.LeftoversOff = []string{"no app index or no catalogue"}
		return res
	}
	table := cat.AppLocations()
	pos := map[string]int{}
	for i, l := range table {
		pos[foldASCII(l.Location)] = i
	}
	// Listings of one location are merged, and entries with the same name (by
	// the ASCII fold) inside a location are collapsed. Identical copies are one
	// entry. Copies that differ in any field make the entry a conflict, so a
	// caller's mistake can lose a match and never make one.
	type key struct {
		idx  int
		name string
	}
	groups := map[key][]Candidate{}
	for _, l := range listings {
		i, ok := pos[foldASCII(l.Location.Location)]
		if !ok {
			continue
		}
		for _, c := range l.Entries {
			if c.Name == "" || strings.HasPrefix(c.Name, ".") || strings.ContainsAny(c.Name, "/\x00") {
				continue
			}
			k := key{i, foldASCII(c.Name)}
			groups[k] = append(groups[k], c)
		}
	}
	var items []work
	for k, cs := range groups {
		w := work{idx: k.idx, loc: table[k.idx], c: cs[0]}
		for _, c := range cs {
			if c != cs[0] {
				w.conflict = true
			}
			if c.ContainerErr {
				w.anyErr = true
			}
			if c.Name < w.c.Name {
				w.c.Name = c.Name
			}
		}
		items = append(items, w)
	}
	sort.SliceStable(items, func(a, b int) bool {
		x, y := items[a], items[b]
		switch {
		case x.idx != y.idx:
			return x.idx < y.idx
		}
		// Names within a location are distinct by the fold, hence by bytes.
		return x.c.Name < y.c.Name
	})

	m := newMatcher(ix, cat)
	// Evidence that an id was an app: an entry of the three parts the system
	// makes only for apps and their extensions. A container counts by its
	// name's id, never by its metadata id. Entries listed twice with differing
	// fields are not trusted.
	m.evidence = map[string]bool{}
	for _, w := range items {
		if w.conflict {
			continue
		}
		switch w.loc.Part {
		case catalogue.PartContainer, catalogue.PartScripts, catalogue.PartSavedState:
			if id, dir, ok := derive(w.loc, w.c.Name); ok && w.c.kindOK(dir) {
				m.evidence[foldASCII(id)] = true
			}
		}
	}
	// An index that is incomplete before the first lookup needs no lookups.
	search := ix.Complete()
	for _, w := range items {
		if w.anyErr {
			res.Unreadable = append(res.Unreadable, w.c.Name)
		}
		if w.conflict {
			continue
		}
		part, claimed := m.one(w)
		if part != nil {
			res.Parts = append(res.Parts, *part)
		}
		if claimed || !search || !w.loc.Leftovers || w.c.ContainerErr {
			continue
		}
		if lo, h, ok := m.leftover(w); ok {
			if h != nil {
				res.HeldBack = append(res.HeldBack, *h)
			} else {
				res.Leftovers = append(res.Leftovers, lo)
			}
		}
	}
	// Complete is read after the last lookup: a Launch Services failure met by
	// a later lookup drops every leftover decided so far.
	if !ix.Complete() {
		res.Leftovers = nil
		res.HeldBack = nil
		res.LeftoversOff = ix.Incomplete()
	}
	return res
}

func hasForm(loc catalogue.AppLocation, kind string) bool {
	for _, f := range loc.Forms {
		if f.Kind == kind {
			return true
		}
	}
	return false
}

// derive gives the id an entry's name carries by the forms of the location and
// what kind of entry that form needs. A suffix form that fits wins over the
// plain form, so that x.binarycookies is the id x as a file and never the id
// "x.binarycookies" as a folder.
func derive(loc catalogue.AppLocation, name string) (id string, dir, ok bool) {
	for _, f := range loc.Forms {
		if f.Kind == catalogue.FormIDSuffix && hasSuffixASCII(name, f.Suffix) {
			return name[:len(name)-len(f.Suffix)], kindWanted(f.Suffix), true
		}
	}
	if hasForm(loc, catalogue.FormID) {
		return name, true, true
	}
	return "", false, false
}

// one decides what an entry is to the installed apps. part is non-nil when it
// is a part of some apps. claimed is true when an app claims the entry by id,
// container or name, whether or not that gives a part: a claimed entry is never
// a leftover.
func (m *matcher) one(w work) (part *Part, claimed bool) {
	c := w.c
	// Rule 1: id match.
	if id, dir, ok := derive(w.loc, c.Name); ok && c.kindOK(dir) {
		if cs := m.carriers(id); len(cs) > 0 {
			// A container named after one app whose metadata names another id
			// belongs to nobody for certain: claimed, no part.
			if hasForm(w.loc, catalogue.FormContainerMetadata) && !c.ContainerErr &&
				c.ContainerID != "" && foldASCII(c.ContainerID) != foldASCII(id) {
				return nil, true
			}
			if p, ok := m.idPart(w.loc, c.Name, id, MatchID, cs); ok {
				return &p, true
			}
			return nil, true
		}
	}
	// Rule 2: container match. An entry with unreadable metadata has none.
	if hasForm(w.loc, catalogue.FormContainerMetadata) && c.IsDir && !c.ContainerErr && c.ContainerID != "" {
		if cs := m.carriers(c.ContainerID); len(cs) > 0 {
			if p, ok := m.idPart(w.loc, c.Name, c.ContainerID, MatchContainer, cs); ok {
				return &p, true
			}
			return nil, true
		}
	}
	// Rule 3: name match. Every app's name counts against uniqueness,
	// Apple's and the ones that are not offered included.
	if hasForm(w.loc, catalogue.FormName) && c.IsDir && isASCII(c.Name) && len(c.Name) >= 5 {
		if m.reduced[reduceASCII(c.Name)] {
			return nil, true
		}
		if owners := m.names[foldASCII(c.Name)]; len(owners) > 0 {
			if len(owners) == 1 && eligible(m.ix.apps[owners[0]]) {
				return &Part{
					Location: w.loc.Location, Name: c.Name, Part: w.loc.Part, Match: MatchName,
					Apps: []int{owners[0]},
				}, true
			}
			return nil, true
		}
	}
	return nil, false
}

// leftover decides an entry no app claims. The location's leftover flag and the
// index's completeness are checked by the caller. The tests run from the
// cheapest to the dearest, and Launch Services is asked last, only for an id
// that passed all the others:
//
//  1. the cheap tests (cheapOrphan) on the name's id and, for a container, on
//     the id its metadata names;
//  2. the two holds, the apps without an id first (it names the app) and the
//     evidence rule next; an entry that fails one is returned as held back;
//  3. Launch Services and the index (goneID) for the name's id and, for a
//     container, the metadata id.
//
// It returns the leftover and, when it was held back, the Held record.
// Because a held-back entry is not asked about, it may be an id that Launch
// Services knows as installed; it is not offered either way.
func (m *matcher) leftover(w work) (Leftover, *Held, bool) {
	c := w.c
	id, dir, ok := derive(w.loc, c.Name)
	if !ok || !c.kindOK(dir) || !m.cheapOrphan(id) {
		return Leftover{}, nil, false
	}
	// A container is a leftover only when the id its metadata names passes the
	// same tests as its name.
	cid := ""
	if hasForm(w.loc, catalogue.FormContainerMetadata) && c.ContainerID != "" {
		cid = c.ContainerID
		if !m.cheapOrphan(cid) {
			return Leftover{}, nil, false
		}
	}
	lo := Leftover{Location: w.loc.Location, Name: c.Name, Part: w.loc.Part, ID: id, Protected: m.protectedKind(id)}
	if lo.Protected == "" && cid != "" {
		lo.Protected = m.protectedKind(cid)
	}
	if h, held := m.holdBack(lo, cid); held {
		return lo, &h, true
	}
	if !m.goneID(id) || (cid != "" && !m.goneID(cid)) {
		return Leftover{}, nil, false
	}
	return lo, nil, true
}

// protectedKind gives the protected kind of an id: the id is a protected id, or
// starts with one followed by a dot (a helper or extension of a password
// manager holds the same kind of data). Empty when it is neither.
func (m *matcher) protectedKind(id string) string {
	low := foldASCII(id)
	for _, p := range m.protected {
		pid := foldASCII(p.ID)
		if low == pid || strings.HasPrefix(low, pid+".") {
			return p.Kind
		}
	}
	return ""
}

// holdBack applies the two holds to a leftover candidate. The precedence is
// fixed: the rule about apps without an id is tried first, since it names the
// app, and the evidence rule next, so an entry that fails both is reported as
// no-id-app. containerID is the id a container's metadata names, or empty.
func (m *matcher) holdBack(lo Leftover, containerID string) (Held, bool) {
	held := Held{Location: lo.Location, Name: lo.Name, ID: lo.ID}
	ids := []string{lo.ID}
	if containerID != "" {
		ids = append(ids, containerID)
	}
	for _, id := range ids {
		var squashed []byte
		for _, b := range []byte(foldASCII(id)) {
			if 'a' <= b && b <= 'z' || '0' <= b && b <= '9' {
				squashed = append(squashed, b)
			}
		}
		for _, a := range m.noID {
			for _, word := range a.words {
				if strings.Contains(string(squashed), word) {
					held.Reason, held.Detail = HeldNoIDApp, a.name
					return held, true
				}
			}
		}
	}
	if !m.evidence[foldASCII(lo.ID)] {
		held.Reason = HeldNoEvidence
		return held, true
	}
	return Held{}, false
}

// IsAppleID reports whether id is one of Apple's: it starts with "com.apple.",
// compared without regard to case.
func IsAppleID(id string) bool { return isApple(id) }

// IDParts is how many dot-separated parts id has, and 0 when one is empty.
func IDParts(id string) int { return idParts(id) }
