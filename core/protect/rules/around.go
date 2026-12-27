package rules

// Most expressions with a word too short for the needles are of bounded width:
// a match holds that word, so it starts at most that width before it. Only
// those places are searched then, and not the whole file.

import (
	"regexp"
	"regexp/syntax"
	"unicode/utf8"
)

// scanFor is scanRe for an expression whose every match holds req, when req is
// set. It gives the same matches: req absent means none, and with a bounded
// width the search runs around the places of req only.
func (c *ectx) scanFor(re *regexp.Regexp, req []byte, fold bool, span int, f func(off, ln int) bool) {
	if req == nil {
		c.scanRe(re, span, f)
		return
	}
	// The starts a match can have, as ranges in order. When the ranges add up
	// to the file, or the width has no bound, the whole file is searched.
	type starts struct{ from, to int }
	var at []starts
	cost, whole, present := 0, c.plain || span <= 0 || span >= spanCap, false
	c.occurrences(fold, req, func(off int) bool {
		present = true
		if whole {
			return false
		}
		from := max(0, off+len(req)-span)
		if n := len(at); n > 0 && from <= at[n-1].to+1 {
			cost += off - at[n-1].to
			at[n-1].to = off
		} else {
			at = append(at, starts{from, off})
			cost += off - from + span
		}
		whole = cost >= len(c.data)
		return !whole
	})
	switch {
	case !present:
		return
	case whole || anchored(re):
		c.scanRe(re, span, f)
		return
	}
	for _, r := range at {
		// One step of the expression is no longer than in scanRe.
		for base := r.from; base <= r.to; base += chunkSize {
			if c.expired() {
				return
			}
			last := min(r.to, base+chunkSize-1)
			w := latin1(c.data[base:min(len(c.data), last+span+1)])
			pos, orig := 0, 0
			for pos < len(w) {
				c.work += len(w) - pos
				loc := re.FindStringIndex(w[pos:])
				if loc == nil {
					break
				}
				st, en := pos+loc[0], pos+loc[1]
				off := orig + utf8.RuneCountInString(w[pos:st])
				if base+off > last {
					break
				}
				if !f(base+off, utf8.RuneCountInString(w[st:en])) {
					return
				}
				_, wd := utf8.DecodeRuneInString(w[st:])
				pos, orig = st+wd, off+1
				if c.expired() {
					return
				}
			}
		}
	}
}

// anchored says whether re looks at where the text begins or ends, or at a word
// border: then a part of a file does not answer as the file does. It is asked
// only for a file that holds the word, which few do.
func anchored(re *regexp.Regexp) bool {
	n, err := syntax.Parse(re.String(), syntax.Perl)
	return err != nil || looksAround(n)
}

func looksAround(n *syntax.Regexp) bool {
	switch n.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	}
	for _, sub := range n.Sub {
		if looksAround(sub) {
			return true
		}
	}
	return false
}
