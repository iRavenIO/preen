package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/protect/rules"
)

func sha256Of(b []byte) [32]byte { return sha256.Sum256(b) }
func hexOf(h [32]byte) string    { return hex.EncodeToString(h[:]) }

// The reasons of section 3, in plain words.
const (
	reasonNoSig   = "It has no valid signature."
	reasonLogin   = "It starts by itself: at login, on a timer or when a file changes."
	reasonHidden  = "It sits in a hidden folder or in a temporary folder."
	reasonGone    = "Its file is gone while it is still running."
	reasonImitate = "Its name imitates an Apple name."
)

// MinReasons is how many reasons make a program suspicious when no rule
// matches it.
const MinReasons = 2

func severityRank(s rules.Severity) int {
	switch s {
	case rules.Malware:
		return 0
	case rules.Adware:
		return 1
	case rules.Suspicious:
		return 3
	}
	return 2
}

func sourceName(s rules.Source) string {
	if s == rules.SourceXProtect {
		return SourceXProtect
	}
	return SourcePreen
}

func noValidSignature(c *cand) bool {
	sig := c.sig
	if !c.bundle && (c.info == nil || !c.info.macho) {
		return false // scripts are never signed
	}
	if sig == nil || sig.Kind == codesig.Unknown {
		return false
	}
	return !sig.Valid || sig.Kind == codesig.AdHoc || sig.Kind == codesig.Unsigned || sig.Kind == codesig.Broken
}

func imitatesApple(c *cand) bool {
	if c.sig != nil && c.sig.Kind == codesig.Apple {
		return false
	}
	for _, n := range []string{c.label, c.bundleID, filepath.Base(c.path)} {
		l := strings.ToLower(n)
		if strings.HasPrefix(l, "com.apple.") || strings.HasPrefix(l, "apple") {
			return true
		}
	}
	return false
}

// reasons lists why a program with no rule match looks wrong. strong says
// whether one of them is a strong reason (login, file gone, imitation): no
// signature and a hidden or temporary folder alone are never enough.
func reasons(c *cand) (r []string, strong bool) {
	if (c.gone && c.running) || noValidSignature(c) {
		r = append(r, reasonNoSig)
	}
	if c.atLogin {
		r = append(r, reasonLogin)
		strong = true
	}
	if riskyPlace(c.path) {
		r = append(r, reasonHidden)
	}
	if c.gone && c.running {
		r = append(r, reasonGone)
		strong = true
	}
	if imitatesApple(c) {
		r = append(r, reasonImitate)
		strong = true
	}
	return r, strong
}

func (s *scanner) findings() []Finding {
	paths := make([]string, 0, len(s.cands))
	for p := range s.cands {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var out []Finding
	for _, p := range paths {
		c := s.cands[p]
		f := Finding{Path: c.path, NoFile: c.noFile, Running: c.running, PIDs: c.pids, User: c.user, Parent: c.parent,
			StartedBy: strings.Join(c.startedBy, "; ")}
		if c.info != nil {
			f.Size, f.SHA256, f.Seen = c.info.size, c.info.sha, c.info.seen
			if f.SHA256 != "" {
				f.HashOf = c.info.hashOf
			}
		} else {
			f.Seen = c.seen
		}
		if c.sig != nil {
			f.Signature = string(c.sig.Kind)
		} else if c.gone {
			f.Signature = "none (file gone)"
		}
		if len(c.matches) > 0 {
			m := worst(c.matches)
			f.Family, f.Severity, f.Source, f.RuleID, f.Desc = m.Family, string(m.Severity), sourceName(m.Source), m.RuleID, m.Desc
			switch m.Severity {
			case rules.Malware:
				f.Group = GroupMalware
			case rules.Suspicious:
				// A plan never takes these unless the person picks them.
				f.Group, f.Reasons = GroupSuspicious, []string{m.Desc}
			default:
				f.Group = GroupAdware
			}
		} else {
			if !c.forced {
				continue
			}
			rs, strong := reasons(c)
			if len(rs) < MinReasons || !strong {
				continue
			}
			f.Group, f.Severity, f.Reasons = GroupSuspicious, "suspicious", rs
		}
		f.ID = findingID(p, f.RuleID)
		if f.SHA256 == "" || c.noFile {
			// The kind of object is part of the key, so a key kept for a folder
			// never hides a file that takes its place.
			if kind := s.kindOf(c); kind != "" {
				f.Key = keyOf(kind, f.RuleID, p)
			}
		}
		out = append(out, f)
	}
	return out
}

// findingID names the finding of one thing and rule within a scan.
func findingID(key, ruleID string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + ruleID))
	return hex.EncodeToString(sum[:8])
}

// keyOf makes the key of a finding that has no hash or no file: a hash of its
// parts, each with its length in front, so no separator can make two findings
// share a key.
func keyOf(parts ...string) string {
	var b []byte
	for _, p := range parts {
		b = append(b, strconv.Itoa(len(p))...)
		b = append(b, ':')
		b = append(b, p...)
	}
	sum := sha256.Sum256(b)
	return "k1:" + hex.EncodeToString(sum[:])
}

// kindOf says what a finding with no hash is: "nofile" (an extension with no
// file or folder), "dir" (a folder), or "" for anything else, such as a file
// that could not be read. Only the first two can be kept by key.
func (s *scanner) kindOf(c *cand) string {
	if c.noFile {
		return "nofile"
	}
	if st, err := os.Lstat(s.disk(c.path)); err == nil && st.IsDir() {
		return "dir"
	}
	return ""
}
