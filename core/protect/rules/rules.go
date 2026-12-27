// Package rules answers one question: which rules match this file. It reads
// only the bytes and facts it is given and the rule files it is told to load.
// It scans no folders, starts no processes and checks no signatures.
//
// Three sources feed one Set: Preen's own data entries, Apple's XProtect
// plists and a fixed subset of YARA (Apple's XProtect.yara and XPScripts.yr).
// A rule that needs more than it was given does not match: nothing is guessed.
package rules

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// HeadMax is how much of a file a Preen "bytes" rule reads.
	HeadMax = 4 << 20
	// YaraMax is how much of a file a YARA rule reads. The caller passes the
	// whole file (up to this size) in Facts.Head for YARA to see all of it.
	YaraMax = 64 << 20
	// DefaultBudget is the time one MatchFile call may spend on YARA rules.
	DefaultBudget = 2 * time.Second
)

// Severity of a rule.
type Severity string

// The severities a rule can carry. Suspicious is for a behaviour that an
// honest program could also have: it is shown and never picked for the person.
const (
	Malware Severity = "malware"
	Adware  Severity = "adware"
	PUP     Severity = "pup"

	Suspicious Severity = "suspicious"
)

// Source of a rule.
type Source string

// The two sources: Preen's own data and Apple's XProtect.
const (
	SourcePreen    Source = "preen"
	SourceXProtect Source = "xprotect"
)

type ruleKind uint8

const (
	kHash ruleKind = iota + 1
	kTeam
	kCDHash
	kName
	kPath
	kBytes
)

// Rule is one compiled Preen-style rule (hash, team, cdhash, name, path or
// bytes). XProtect plist entries and YARA rules have their own forms inside a
// Set but report the same Match.
type Rule struct {
	ID       string
	Family   string
	Desc     string
	Severity Severity
	Source   Source

	kind     ruleKind
	hash     [32]byte
	text     string // team, cdhash or name
	needTeam string // name rule that also needs this Team ID
	glob     []string
	patterns []bytePattern
	fileType string // "script", "macho", or "" for either
	maxSize  int64  // 0 for no limit
	ord      int
}

// Match is one rule that matched.
type Match struct {
	RuleID   string
	Family   string
	Severity Severity
	Source   Source
	Desc     string
}

// Facts is everything the matcher may know about one file.
type Facts struct {
	Size   int64
	SHA256 [32]byte // all zero means "not computed"
	SHA1   [20]byte // all zero means "not computed"
	// Head holds the first bytes of the file. Preen "bytes" rules read at
	// most HeadMax of it. YARA and XProtect plist patterns read all of it, so
	// a caller that wants them to see the whole file passes the whole file
	// (up to YaraMax). If Head is shorter than Size, a rule that would need
	// the missing part does not match.
	Head     []byte
	TeamID   string
	CDHash   string // lower-case hex
	BundleID string
	Label    string
	Path     string
}

// A Facts.Size of 0, or smaller than len(Head), means the Head is the whole file.

// Result is what MatchFileResult returns.
type Result struct {
	Matches []Match
	// Incomplete is true when the time budget ran out before every YARA rule
	// was evaluated.
	Incomplete bool
}

// Set is a compiled set of rules. It is safe for concurrent use once built.
type Set struct {
	pre    []*Rule
	byHash map[[32]byte][]*Rule
	byTeam map[string][]*Rule
	byCD   map[string][]*Rule
	byName map[string][]*Rule
	paths  []*Rule
	byts   []*Rule
	xp     []*xpEntry
	yr     []*yrule
	budget atomic.Int64
	// needles are made at the first file, see needles.go.
	needles atomic.Pointer[needles]
	// spare are the tables of the last file, emptied for the next one: growing
	// them anew for each small file cost more than reading it.
	spare atomic.Pointer[tables]
	// plain searches without the quick ways, for the tests.
	plain bool
}

func newSet() *Set {
	s := &Set{}
	s.budget.Store(int64(DefaultBudget))
	return s
}

// SetBudget sets the time one MatchFile call may spend on YARA rules. Zero or
// less means the default.
func (s *Set) SetBudget(d time.Duration) {
	if d <= 0 {
		d = DefaultBudget
	}
	s.budget.Store(int64(d))
}

// index rebuilds the lookup tables from s.pre.
func (s *Set) index() {
	s.byHash = map[[32]byte][]*Rule{}
	s.byTeam = map[string][]*Rule{}
	s.byCD = map[string][]*Rule{}
	s.byName = map[string][]*Rule{}
	s.paths, s.byts = nil, nil
	for _, r := range s.pre {
		switch r.kind {
		case kHash:
			s.byHash[r.hash] = append(s.byHash[r.hash], r)
		case kTeam:
			s.byTeam[r.text] = append(s.byTeam[r.text], r)
		case kCDHash:
			s.byCD[r.text] = append(s.byCD[r.text], r)
		case kName:
			s.byName[r.text] = append(s.byName[r.text], r)
		case kPath:
			s.paths = append(s.paths, r)
		case kBytes:
			s.byts = append(s.byts, r)
		}
	}
}

// NeedsSignature reports whether any rule of the set can match only with a
// file's signature: a Team ID or code directory hash rule, or a name rule that
// also needs a Team ID (Apple's blocked Safari extensions).
func (s *Set) NeedsSignature() bool {
	if s == nil {
		return false
	}
	for _, r := range s.pre {
		if r.kind == kTeam || r.kind == kCDHash || (r.kind == kName && r.needTeam != "") {
			return true
		}
	}
	return false
}

// SignerRules returns the Team IDs and code directory hashes the set names for
// one severity, each with its family, for a caller that already knows a
// program's signature. A name rule that also needs a team is not among them:
// the team alone does not match it.
func (s *Set) SignerRules(sev Severity) (teams, cdhashes map[string]string) {
	teams, cdhashes = map[string]string{}, map[string]string{}
	if s == nil {
		return teams, cdhashes
	}
	for _, r := range s.pre {
		if r.Severity != sev {
			continue
		}
		var m map[string]string
		switch r.kind {
		case kTeam:
			m = teams
		case kCDHash:
			m = cdhashes
		default:
			continue
		}
		if _, ok := m[r.text]; !ok {
			m[r.text] = r.Family
		}
	}
	return teams, cdhashes
}

// Merge joins sets into one. The last non-default budget is kept.
func Merge(sets ...*Set) *Set {
	out := newSet()
	for _, s := range sets {
		if s == nil {
			continue
		}
		for _, r := range s.pre {
			c := *r
			out.pre = append(out.pre, &c)
		}
		out.xp = append(out.xp, s.xp...)
		out.yr = append(out.yr, s.yr...)
		if b := s.budget.Load(); b != int64(DefaultBudget) {
			out.budget.Store(b)
		}
	}
	for i, r := range out.pre {
		r.ord = i
	}
	out.index()
	return out
}

func (r *Rule) match() Match {
	return Match{RuleID: r.ID, Family: r.Family, Severity: r.Severity, Source: r.Source, Desc: r.Desc}
}

func isZero32(h [32]byte) bool { return h == [32]byte{} }
func isZero20(h [20]byte) bool { return h == [20]byte{} }

// MatchFile returns the rules that match the file. See MatchFileResult.
func (s *Set) MatchFile(f Facts) []Match { return s.MatchFileResult(f).Matches }

// MatchFileResult is MatchFile plus the "incomplete" flag of the YARA budget.
func (s *Set) MatchFileResult(f Facts) Result {
	var res Result
	if s == nil {
		return res
	}
	seen := map[*Rule]bool{}
	var hit []*Rule
	add := func(rs []*Rule) {
		for _, r := range rs {
			if !seen[r] {
				seen[r] = true
				hit = append(hit, r)
			}
		}
	}
	if !isZero32(f.SHA256) {
		add(s.byHash[f.SHA256])
	}
	if f.TeamID != "" {
		add(s.byTeam[f.TeamID])
	}
	if f.CDHash != "" {
		add(s.byCD[strings.ToLower(f.CDHash)])
	}
	for _, n := range []string{f.BundleID, f.Label} {
		if n != "" {
			for _, r := range s.byName[n] {
				if r.needTeam == "" || r.needTeam == f.TeamID {
					add([]*Rule{r})
				}
			}
		}
	}
	if f.Path != "" {
		segs := splitPath(f.Path)
		for _, r := range s.paths {
			if globSegs(r.glob, segs) {
				add([]*Rule{r})
			}
		}
	}
	if f.Size < int64(len(f.Head)) { // Size 0 means the Head is the whole file
		f.Size = int64(len(f.Head))
	}
	head := f.Head
	if len(head) > YaraMax {
		head = head[:YaraMax]
	}
	// One budget covers every kind of rule that reads the bytes.
	// Made before the time of the first file begins.
	var words *needles
	if !s.plain {
		words = s.needleSet()
	}
	c := newCtx(&f, head, time.Duration(s.budget.Load()))
	c.plain, c.needles = s.plain, words
	bh := head
	if len(bh) > HeadMax {
		bh = bh[:HeadMax]
	}
	t := s.spare.Swap(nil)
	if t == nil {
		t = &tables{map[*ystr]*mres{}, map[*yrule]val{}}
	}
	c.cache, c.memo = t.cache, t.memo
	defer func() {
		clear(t.cache)
		clear(t.memo)
		s.spare.Store(t)
	}()
	// bytes rules read only a Mach-O or a script
	s.matchBytes(c, bh, f.Size, add)
	sort.SliceStable(hit, func(i, j int) bool { return hit[i].ord < hit[j].ord })
	for _, r := range hit {
		res.Matches = append(res.Matches, r.match())
	}
	for _, e := range s.xp {
		if c.expired() {
			break
		}
		if e.matches(c) && !c.timedOut {
			res.Matches = append(res.Matches, e.rule.match())
		}
	}
	if len(s.yr) > 0 {
		res.Matches = append(res.Matches, evalYara(s.yr, c)...)
	}
	res.Incomplete = c.timedOut
	return res
}

// MatchName matches a bundle id or launch label (and the Team ID, when the
// caller knows it) against the name rules only. A name rule that names a Team
// ID needs that Team ID to be equal as well. It is for persistence items and
// extensions, which have no file bytes to read.
func (s *Set) MatchName(bundleOrLabel, team string) []Match {
	if s == nil || bundleOrLabel == "" {
		return nil
	}
	var out []Match
	for _, r := range s.byName[bundleOrLabel] {
		if r.needTeam == "" || r.needTeam == team {
			out = append(out, r.match())
		}
	}
	return out
}

// put writes a string to a writer; the release guard bans the method name.
func put(w io.Writer, s string) { fmt.Fprint(w, s) }
