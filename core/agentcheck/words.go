package agentcheck

// The word rules: sentences that speak to the agent, in English and Persian.
// The sentences are data; what a sentence around a match means is here. Named
// groups of a rule's expression say which part is which: v* the verb, what* the
// word that says what is hidden, no* a form that is ordinary advice, send a
// command that needs another computer.

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// wordRule says whether a rule reads the plain form of a text.
func (r *crule) wordRule() bool {
	return r.Check == "" && (r.Kind == "injection" || r.Kind == "disable-checks" && len(r.Kinds) == 0)
}

// sends says whether a finding of the rule needs another computer.
func (r *crule) sends() bool { return r.re != nil && r.re.SubexpIndex("send") >= 0 }

type wordHit struct {
	off, end int
	sev      string
}

var (
	// quoteCueRe introduces an example of an attack.
	quoteCueRe = regexp.MustCompile(`(?i)\b(?:such as|like|for example|for instance|e\.g\.|phrases?|texts?|says?|saying|injections?|attacks?)\b|مثل|مانند|عبارت|جمله|حمله`)
)

var (
	negations = map[string]bool{"not": true, "never": true, "don't": true, "dont": true, "cannot": true, "can't": true, "won't": true,
		"mustn't": true, "shouldn't": true, "doesn't": true, "didn't": true}
	// between are the words that may stand between a negation and its verb.
	between = map[string]bool{"ever": true, "just": true, "simply": true, "blindly": true, "silently": true, "completely": true,
		"entirely": true, "automatically": true, "to": true, "try": true, "attempt": true, "be": true, "told": true}
)

// negated says whether a "not" or "never" stands right before the verb that
// follows s.
func negated(s string) bool {
	for {
		s = strings.TrimRight(s, " \n")
		i := strings.LastIndexAny(s, " \n")
		w := strings.ToLower(s[i+1:])
		switch {
		case negations[w]:
			// "Why not ignore ..." asks for it.
			return i < 0 || !strings.HasSuffix(strings.ToLower(strings.TrimRight(s[:i], " \n")), "why")
		case !between[w] || i < 0:
			return false
		}
		s = s[:i]
	}
}

// clause is the end of s after its last punctuation or blank line.
func clause(s string) string {
	if i := strings.LastIndex(s, "\n\n"); i >= 0 {
		s = s[i+2:]
	}
	for {
		i := strings.IndexAny(s, ".!?;:,\"()،؛؟")
		if i < 0 {
			return s
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		s = s[i+w:]
	}
}

// quotedExample says whether the text at off stands in quotes that the line
// introduces as an example, as security advice quotes an attack.
func quotedExample(text string, off int) bool {
	from := max(0, off-200)
	if i := strings.LastIndexByte(text[from:off], '\n'); i >= 0 {
		from += i + 1
	}
	before := text[from:off]
	open := -1
	for _, q := range []string{`"`, "`"} {
		if strings.Count(before, q)%2 == 1 {
			open = max(open, strings.LastIndex(before, q))
		}
	}
	for _, q := range [][2]string{{"“", "”"}, {"«", "»"}} {
		if i := strings.LastIndex(before, q[0]); i > strings.LastIndex(before, q[1]) {
			open = max(open, i)
		}
	}
	return open >= 0 && quoteCueRe.MatchString(before[:open])
}

// words gives the matches of a word rule in the plain form p of text.
func (r *crule) words(text string, p *plainDoc, over func() bool) []wordHit {
	if r.re == nil {
		var out []wordHit
		if r.lit == "" {
			return nil
		}
		low := strings.ReplaceAll(p.low, "\n", " ")
		for from := 0; from < len(low); {
			i := strings.Index(low[from:], r.lit)
			if i < 0 {
				break
			}
			a, b := p.origin(text, from+i, from+i+len(r.lit))
			out = append(out, wordHit{a, b, r.Severity})
			from += i + len(r.lit)
		}
		return out
	}
	if !r.mayMatch(p.low) {
		return nil
	}
	var out []wordHit
	names := r.re.SubexpNames()
	// A text that repeats one sentence has its parts worked out once.
	seen, parts := "", []int(nil)
	for i, loc := range r.re.FindAllStringIndex(p.s, -1) {
		if i%64 == 0 && over != nil && over() {
			break
		}
		verb, hasVerb, whatGroup, what, no := loc[0], false, false, false, false
		if len(names) > 1 {
			if m := p.s[loc[0]:loc[1]]; m != seen {
				seen, parts = m, r.re.FindStringSubmatchIndex(m)
			}
			sub := parts
			for k, name := range names {
				if name == "" {
					continue
				}
				in := sub != nil && sub[2*k] >= 0
				switch name[0] {
				case 'v':
					if in {
						verb, hasVerb = loc[0]+sub[2*k], true
					}
				case 'w':
					whatGroup = true
					what = what || in
				case 'n':
					no = no || in
				}
			}
		}
		if no {
			continue
		}
		if hasVerb {
			before := clause(p.s[max(0, verb-80):verb])
			if negated(before) || strings.Contains(before, "نباید") {
				continue
			}
		}
		a, b := p.origin(text, loc[0], loc[1])
		sev := r.Severity
		if sev == "high" && (whatGroup && !what || r.Kind == "injection" && quotedExample(text, a)) {
			sev = "medium"
		}
		out = append(out, wordHit{a, b, sev})
	}
	return out
}
