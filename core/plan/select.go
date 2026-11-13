package plan

import (
	"path/filepath"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Selection says what the command line asks for.
type Selection struct {
	AllSafe bool     // plain --apply: every item of risk safe
	Named   []string // item ids, or exact absolute paths
}

// Select turns a selection into item ids. A name picks an item only when it
// is that item's id, or a path equal to exactly one scanned item's path. A
// path above or inside scanned items, or one that fits several items, names
// nothing and is returned in unmatched. Select never confirms anything.
func Select(s *scanner.Session, sel Selection) (ids []string, unmatched []string) {
	items := s.Items()
	picked := map[string]bool{}
	add := func(id string) {
		if !picked[id] {
			picked[id] = true
			ids = append(ids, id)
		}
	}

	if sel.AllSafe {
		for _, it := range items {
			if it.Risk == catalogue.RiskSafe {
				add(it.ID)
			}
		}
	}

	for _, name := range sel.Named {
		if _, ok := s.Item(name); ok {
			add(name)
			continue
		}
		if filepath.IsAbs(name) {
			var match []string
			for _, it := range items {
				if paths.Relate(it.Path, name) == paths.Equal {
					match = append(match, it.ID)
				}
			}
			if len(match) == 1 {
				add(match[0])
				continue
			}
		}
		unmatched = append(unmatched, name)
	}
	return ids, unmatched
}
