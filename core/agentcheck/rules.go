package agentcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rule is one entry of the agent-rules data file. Exactly one of Literal,
// Regex and Check is set.
type Rule struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
	Literal  string `json:"literal,omitempty"`
	Regex    string `json:"regex,omitempty"`
	Check    string `json:"check,omitempty"`
	// Kinds are the file kinds the rule applies to, and "job" for the commands
	// of jobs; empty means all files and no job.
	Kinds []string `json:"kinds,omitempty"`
}

var checkNames = map[string]bool{
	"hidden-unicode": true, "html-comment-instruction": true, "base64-blob": true,
	"mcp-temp-command": true, "mcp-unpinned-package": true, "mcp-plain-http": true, "mcp-env-secret": true,
	"permission-bypass": true, "hook-download-run": true, "job-temp-command": true,
	"base-url": true, "notify-temp": true, "hook-http": true, "job-loads-code": true,
}

var fileKinds = map[string]bool{"memory": true, "instructions": true, "settings": true, "mcp": true, "hook": true, "prompt": true, "task": true}

type crule struct {
	Rule
	lit string
	re  *regexp.Regexp
	// needs holds lower-case strings of which a match must contain one; the
	// regular expression is only run on text that holds one of them.
	needs []string
}

// ParseRules reads a JSON array of rules. Unknown fields, a bad regular
// expression or a rule with no or two matchers refuse the whole set.
func ParseRules(data []byte) ([]Rule, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var rules []Rule
	if err := dec.Decode(&rules); err != nil {
		return nil, fmt.Errorf("agentcheck: rules: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("agentcheck: rules: data after the array")
	}
	if _, err := compile(rules); err != nil {
		return nil, err
	}
	return rules, nil
}

func compile(rules []Rule) ([]crule, error) {
	out := make([]crule, 0, len(rules))
	ids := map[string]bool{}
	for i, r := range rules {
		bad := func(msg string) error { return fmt.Errorf("agentcheck: rule %d (%q): %s", i, r.ID, msg) }
		if r.ID == "" || r.Kind == "" || r.Reason == "" {
			return nil, bad("id, kind and reason are required")
		}
		if ids[r.ID] {
			return nil, bad("duplicate id")
		}
		ids[r.ID] = true
		switch r.Severity {
		case "high", "medium", "low":
		default:
			return nil, bad("severity must be high, medium or low")
		}
		n := 0
		for _, s := range []string{r.Literal, r.Regex, r.Check} {
			if s != "" {
				n++
			}
		}
		if n != 1 {
			return nil, bad("exactly one of literal, regex and check is required")
		}
		for _, k := range r.Kinds {
			if !fileKinds[k] && k != jobKind {
				return nil, bad("unknown file kind " + k)
			}
		}
		c := crule{Rule: r}
		switch {
		case r.Literal != "":
			c.lit = lowerSame(r.Literal)
		case r.Regex != "":
			re, err := regexp.Compile(r.Regex)
			if err != nil {
				return nil, bad("regex: " + err.Error())
			}
			c.re = re
			if p, err := syntax.Parse(r.Regex, syntax.Perl); err == nil {
				c.needs, _ = requiredLiterals(p.Simplify())
			}
		default:
			if !checkNames[r.Check] {
				return nil, bad("unknown check " + r.Check)
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func (r *crule) applies(kind string) bool {
	if len(r.Kinds) == 0 {
		return kind != jobKind
	}
	for _, k := range r.Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// lowerSame is s in small letters with every byte in its place: a letter whose
// small form has another length, and a byte that is not UTF-8, stay as they are.
func lowerSame(s string) string {
	out := []byte(s)
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if l := unicode.ToLower(r); l != r && utf8.RuneLen(l) == w {
			utf8.EncodeRune(out[i:], l)
		}
		i += w
	}
	return string(out)
}

// find returns the byte range of the first match of a literal or regex rule in s.
func (r *crule) find(s string) (int, int, bool) {
	if r.re != nil {
		loc := r.re.FindStringIndex(s)
		if loc == nil {
			return 0, 0, false
		}
		return loc[0], loc[1], true
	}
	if r.lit == "" {
		return 0, 0, false
	}
	i := strings.Index(lowerSame(s), r.lit)
	if i < 0 {
		return 0, 0, false
	}
	return i, i + len(r.lit), true
}

// requiredLiterals returns a set of lower-case strings such that every match
// of the expression contains at least one of them, or false when there is none.
func requiredLiterals(re *syntax.Regexp) ([]string, bool) {
	switch re.Op {
	case syntax.OpLiteral:
		s := lowerSame(string(re.Rune))
		return []string{s}, len(s) >= 3
	case syntax.OpCapture, syntax.OpPlus:
		return requiredLiterals(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min >= 1 {
			return requiredLiterals(re.Sub[0])
		}
	case syntax.OpConcat:
		var best []string
		bestLen := 0
		for _, sub := range re.Sub {
			if set, ok := requiredLiterals(sub); ok {
				m := len(set[0])
				for _, s := range set {
					if len(s) < m {
						m = len(s)
					}
				}
				if m > bestLen {
					best, bestLen = set, m
				}
			}
		}
		return best, best != nil
	case syntax.OpAlternate:
		var all []string
		for _, sub := range re.Sub {
			set, ok := requiredLiterals(sub)
			if !ok {
				return nil, false
			}
			all = append(all, set...)
		}
		return all, len(all) > 0
	}
	return nil, false
}

// mayMatch says whether low (lower-cased text) can hold a match of the rule.
func (r *crule) mayMatch(low string) bool {
	// (?i) takes the Kelvin sign for k and the long s for s, which no lower
	// form shows: the expression decides then.
	if r.re == nil || len(r.needs) == 0 || strings.ContainsAny(low, "\u212a\u017f") {
		return true
	}
	for _, s := range r.needs {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}
