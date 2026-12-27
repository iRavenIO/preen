package rules

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// PreenEntry mirrors one line of Preen's malware data file. The data package
// has its own copy with the same checks; this one is what the matcher reads.
type PreenEntry struct {
	ID       string   `json:"id"`
	Family   string   `json:"family"`
	Severity string   `json:"severity"`
	Desc     string   `json:"desc"`
	Hash     string   `json:"hash,omitempty"`
	Team     string   `json:"team,omitempty"`
	CDHash   string   `json:"cdhash,omitempty"`
	Name     string   `json:"name,omitempty"`
	Path     string   `json:"path,omitempty"`
	Bytes    []string `json:"bytes,omitempty"`

	Patterns []PreenPattern `json:"patterns,omitempty"`
	Type     string         `json:"type,omitempty"` // script or macho, with Patterns
	MaxSize  int64          `json:"max_size,omitempty"`
	Source   string         `json:"source,omitempty"`
}

// PreenPattern is one byte pattern, as text or as lower-case hex.
type PreenPattern struct {
	Text   string `json:"text,omitempty"`
	Hex    string `json:"hex,omitempty"`
	NoCase bool   `json:"nocase,omitempty"` // ASCII letters only
}

// MaxPatternRules bounds the rules with Patterns: each one costs every scan.
const MaxPatternRules = 200

type bytePattern struct {
	b      []byte // lower-case when nocase
	nocase bool
}

var (
	teamRE   = regexp.MustCompile(`^[0-9A-Z]{10}$`)
	hexSHA   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hexCD    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	hexBytes = regexp.MustCompile(`^(?:[0-9a-f]{2}){4,256}$`)
)

// FromPreen compiles Preen's entries. An entry that is malformed is an error:
// the data file has already been checked, so a bad one here means a bug.
func FromPreen(entries []PreenEntry) (*Set, error) {
	s := newSet()
	ids := map[string]bool{}
	patternRules := 0
	for i, e := range entries {
		r, err := compilePreen(e)
		if err != nil {
			return nil, fmt.Errorf("rules: entry %d (%q): %w", i, e.ID, err)
		}
		if ids[e.ID] {
			return nil, fmt.Errorf("rules: entry %d: id %q is used twice", i, e.ID)
		}
		ids[e.ID] = true
		if len(e.Patterns) > 0 {
			if patternRules++; patternRules > MaxPatternRules {
				return nil, fmt.Errorf("rules: entry %d (%q): more than %d pattern rules", i, e.ID, MaxPatternRules)
			}
		}
		r.ord = len(s.pre)
		s.pre = append(s.pre, r)
	}
	s.index()
	return s, nil
}

func compilePreen(e PreenEntry) (*Rule, error) {
	if e.ID == "" || e.Family == "" {
		return nil, errors.New("id and family are required")
	}
	sev := Severity(e.Severity)
	if sev != Malware && sev != Adware && sev != PUP && sev != Suspicious {
		return nil, fmt.Errorf("unknown severity %q", e.Severity)
	}
	r := &Rule{ID: e.ID, Family: e.Family, Desc: e.Desc, Severity: sev, Source: SourcePreen}
	n := 0
	if e.Hash != "" {
		n++
		if !hexSHA.MatchString(e.Hash) {
			return nil, errors.New("hash must be 64 lower-case hex digits")
		}
		b, _ := hex.DecodeString(e.Hash)
		copy(r.hash[:], b)
		r.kind = kHash
	}
	if e.Team != "" {
		n++
		if !teamRE.MatchString(e.Team) {
			return nil, errors.New("team must be a 10 character Team ID")
		}
		r.kind, r.text = kTeam, e.Team
	}
	if e.CDHash != "" {
		n++
		if !hexCD.MatchString(e.CDHash) {
			return nil, errors.New("cdhash must be 40 lower-case hex digits")
		}
		r.kind, r.text = kCDHash, e.CDHash
	}
	if e.Name != "" {
		n++
		r.kind, r.text = kName, e.Name
	}
	if e.Path != "" {
		n++
		g, err := compileGlob(e.Path)
		if err != nil {
			return nil, err
		}
		r.kind, r.glob = kPath, g
	}
	if len(e.Bytes) > 0 {
		n++
		if len(e.Bytes) > 4 {
			return nil, errors.New("at most 4 byte patterns")
		}
		for _, p := range e.Bytes {
			if !hexBytes.MatchString(p) {
				return nil, errors.New("a byte pattern must be 4 to 256 bytes of lower-case hex")
			}
			b, _ := hex.DecodeString(p)
			r.patterns = append(r.patterns, bytePattern{b: b})
		}
		r.kind = kBytes
	}
	if len(e.Patterns) > 0 {
		n++
		if err := r.compilePatterns(e); err != nil {
			return nil, err
		}
	} else if e.Type != "" || e.MaxSize != 0 {
		return nil, errors.New("type and max_size belong to patterns")
	}
	if n != 1 {
		return nil, errors.New("exactly one rule field must be set")
	}
	return r, nil
}

func (r *Rule) compilePatterns(e PreenEntry) error {
	if len(e.Patterns) > 4 {
		return errors.New("at most 4 patterns")
	}
	if e.Type != "script" && e.Type != "macho" {
		return errors.New("type must be script or macho")
	}
	if e.MaxSize < 0 || e.MaxSize > YaraMax {
		return errors.New("max_size is not valid")
	}
	for _, p := range e.Patterns {
		if (p.Text == "") == (p.Hex == "") {
			return errors.New("a pattern is either text or hex")
		}
		b := []byte(p.Text)
		if p.Hex != "" {
			if !hexBytes.MatchString(p.Hex) {
				return errors.New("a hex pattern must be 4 to 256 bytes of lower-case hex")
			}
			b, _ = hex.DecodeString(p.Hex)
		}
		if len(b) < 4 || len(b) > 256 {
			return errors.New("a pattern must be 4 to 256 bytes")
		}
		if p.NoCase {
			b = lowerASCII(b)
		}
		r.patterns = append(r.patterns, bytePattern{b: b, nocase: p.NoCase})
	}
	r.kind, r.fileType, r.maxSize = kBytes, e.Type, e.MaxSize
	return nil
}

// lowerASCII gives a copy with A to Z made small and every other byte as it is.
func lowerASCII(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out
}

// compileGlob turns a pattern into path segments. "~/" means any home.
func compileGlob(p string) ([]string, error) {
	if strings.HasPrefix(p, "~/") {
		p = "/Users/*/" + p[2:]
	}
	if !strings.HasPrefix(p, "/") {
		return nil, errors.New("a path rule must be absolute or start with ~/")
	}
	if strings.ContainsRune(p, 0) {
		return nil, errors.New("path has a NUL")
	}
	segs := splitPath(p)
	stars := 0
	for _, sg := range segs {
		if sg == "**" {
			stars++
			continue
		}
		if _, err := filepath.Match(sg, ""); err != nil {
			return nil, fmt.Errorf("bad path pattern %q: %w", sg, err)
		}
	}
	if stars > 2 {
		return nil, errors.New("at most two ** in a path rule")
	}
	return segs, nil
}

func splitPath(p string) []string {
	p = filepath.Clean(p)
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// globSegs matches path segments against pattern segments. A "**" segment
// matches any number of segments, including none; every other segment follows
// filepath.Match.
func globSegs(pat, p []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 0 && pat[0] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(p); i++ {
				if globSegs(pat, p[i:]) {
					return true
				}
			}
			return false
		}
		if len(p) == 0 {
			return false
		}
		if ok, _ := filepath.Match(pat[0], p[0]); !ok {
			return false
		}
		pat, p = pat[1:], p[1:]
	}
	return len(p) == 0
}

func bytesContains(h, p []byte) bool { return len(p) > 0 && bytes.Contains(h, p) }

// matchBytes adds the byte rules that match head, the start of a Mach-O or a
// script. The small-letter copy of head is made once, and only when a rule
// that ignores case gets that far.
func (s *Set) matchBytes(c *ectx, head []byte, size int64, add func([]*Rule)) {
	mach, script := isMachO(head), bytes.HasPrefix(head, []byte("#!"))
	if !mach && !script {
		return
	}
	var low []byte
rules:
	for _, r := range s.byts {
		if (r.fileType == "script" && !script) || (r.fileType == "macho" && !mach) ||
			(r.maxSize > 0 && size > r.maxSize) || len(r.patterns) == 0 {
			continue
		}
		// One that is not in the file is known from one pass over it. A pass
		// that the time cut short says nothing: the bytes are then searched.
		for _, p := range r.patterns {
			if !c.mayContain(p.b) && !c.timedOut {
				continue rules
			}
		}
		for _, p := range r.patterns {
			h := head
			if p.nocase {
				if low == nil {
					low = lowerASCII(head)
				}
				h = low
			}
			if !bytesContains(h, p.b) {
				continue rules
			}
		}
		add([]*Rule{r})
	}
}
