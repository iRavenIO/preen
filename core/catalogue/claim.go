package catalogue

// Claim returns the entry that owns the path made of rel, the components
// below the home folder. An entry does not claim a path that one of its
// Excludes matches. When two entries still match, the one with the more
// specific pattern wins; if neither is more specific nothing is claimed.
func (c *Catalogue) Claim(rel []string) (Entry, bool) {
	best := -1
	var bestPat Pattern
	for i, e := range c.entries {
		if e.Scope == ScopeRoot {
			continue // the home is the person's; root's paths are absolute
		}
		p, ok := e.match(rel)
		if !ok {
			continue
		}
		switch {
		case best < 0:
			best, bestPat = i, p
		default:
			switch moreSpecific(p, bestPat) {
			case 1:
				best, bestPat = i, p
			case 0:
				return Entry{}, false
			}
		}
	}
	if best < 0 {
		return Entry{}, false
	}
	return c.entries[best].clone(), true
}

// match returns the pattern of e that matches rel, unless an exclude does.
func (e Entry) match(rel []string) (Pattern, bool) {
	for _, x := range e.Excludes {
		if x.Match(rel) {
			return Pattern{}, false
		}
	}
	for _, p := range e.Paths {
		if p.Match(rel) {
			return p, true
		}
	}
	return Pattern{}, false
}
