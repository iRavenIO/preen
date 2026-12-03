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
	for i, e := range entries {
		r, err := compilePreen(e)
		if err != nil {
			return nil, fmt.Errorf("rules: entry %d (%q): %w", i, e.ID, err)
		}
		if ids[e.ID] {
			return nil, fmt.Errorf("rules: entry %d: id %q is used twice", i, e.ID)
		}
		ids[e.ID] = true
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
	if sev != Malware && sev != Adware && sev != PUP {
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
			r.patterns = append(r.patterns, b)
		}
		r.kind = kBytes
	}
	if n != 1 {
		return nil, errors.New("exactly one rule field must be set")
	}
	return r, nil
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
