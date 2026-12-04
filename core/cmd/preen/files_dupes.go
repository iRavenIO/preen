package main

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The duplicate groups of the Files module on the command line (design part 7
// sections 7.2 and 7.3): each group with its copy count and what removing the
// other copies would free, each copy indented, the suggested one marked.

// dupGroupView is one group of equal files as the scan found it.
type dupGroupView struct {
	id      string
	copies  []scanner.Item // the suggested copy first, then the others by path
	frees   int64          // what removing every copy but the suggested one gives back
	atLeast bool           // a figure was not known
	shared  bool           // removing the other copies frees nothing
}

// dupGroupsOf collects the groups from the items. A copy may be listed in the
// Downloads group as well, so the group field is not used.
func dupGroupsOf(items []scanner.Item) []dupGroupView {
	byID := map[string]*dupGroupView{}
	var order []string
	for _, it := range items {
		if !scanner.IsFiles(it) || it.DupGroup == "" {
			continue
		}
		g, ok := byID[it.DupGroup]
		if !ok {
			g = &dupGroupView{id: it.DupGroup}
			byID[it.DupGroup] = g
			order = append(order, it.DupGroup)
		}
		g.copies = append(g.copies, it)
	}
	var out []dupGroupView
	for _, id := range order {
		g := byID[id]
		sort.SliceStable(g.copies, func(i, j int) bool {
			a, b := g.copies[i], g.copies[j]
			if a.DupKeep != b.DupKeep {
				return a.DupKeep
			}
			return a.Path < b.Path
		})
		allZero := true
		for _, c := range g.copies {
			if c.DupKeep {
				continue
			}
			if !c.FreesKnown {
				g.atLeast = true
				allZero = false
				continue
			}
			g.frees += c.Frees
			if c.Frees > 0 {
				allZero = false
			}
		}
		g.shared = allZero && len(g.copies) > 1
		out = append(out, *g)
	}
	// Groups that free space first, the largest gain first; groups whose copies
	// share their space last. The path of the first copy settles a tie.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.shared != b.shared {
			return !a.shared
		}
		if a.frees != b.frees {
			return a.frees > b.frees
		}
		return a.copies[0].Path < b.copies[0].Path
	})
	return out
}

// printDupGroups prints the groups, after the other groups of a scan.
func (a *app) printDupGroups(groups []dupGroupView) {
	var total int64
	copies := 0
	for _, g := range groups {
		total += g.frees
		copies += len(g.copies)
	}
	fmt.Fprintf(a.stdout, "Duplicate groups: %s, %s; removing the other copies would free %s\n",
		plural(len(groups), "group"), copyCount(copies), formatSize(total))
	for _, g := range groups {
		line := fmt.Sprintf("  group %s: %s of one file", g.id, copyCount(len(g.copies)))
		switch {
		case g.shared:
			line += "; these copies share their space, so removing the others frees nothing"
		case g.atLeast:
			line += "; removing the other copies would free at least " + formatSize(g.frees)
		default:
			line += "; removing the other copies would free " + formatSize(g.frees)
		}
		fmt.Fprintln(a.stdout, line)
		for _, c := range g.copies {
			row := fmt.Sprintf("    %10s  modified %-10s  %s", formatSize(c.SizeOnDisk), formatDate(c.Modified), c.Path)
			if c.DupKeep {
				row += "  (suggested to keep)"
			}
			if w := filesWords(c); len(w) > 0 {
				row += "  " + strings.Join(w, "; ")
			}
			fmt.Fprintln(a.stdout, row)
		}
	}
	fmt.Fprintln(a.stdout)
}

// dupGroupID finds the group a --dup-group value names: the id of a group of
// this scan, or the exact path (or item id) of one of its copies. The id of a
// group changes with every scan, so a command that scans again can name the
// group by a copy. An unknown value is a usage error.
func dupGroupID(sess *scanner.Session, v string) (string, error) {
	var byPath []string
	seen := map[string]bool{}
	for _, it := range sess.Items() {
		if !scanner.IsFiles(it) || it.DupGroup == "" {
			continue
		}
		if it.DupGroup == v || it.ID == v {
			return it.DupGroup, nil
		}
		if filepath.IsAbs(v) && paths.Relate(it.Path, v) == paths.Equal && !seen[it.DupGroup] {
			seen[it.DupGroup] = true
			byPath = append(byPath, it.DupGroup)
		}
	}
	if len(byPath) == 1 {
		return byPath[0], nil
	}
	return "", usageErr("--dup-group %q names no group of equal files that was found (preen scan files --duplicates prints them; the ids change with every scan, so the path of one of its copies works too); nothing was run", v)
}

// copyCount says "1 copy" or "3 copies".
func copyCount(n int) string {
	if n == 1 {
		return "1 copy"
	}
	return fmt.Sprintf("%d copies", n)
}

// dupStays words the line of a clean that says which copy of the group stays.
func dupStays(sess *scanner.Session, group, keep string) string {
	n := 0
	stays := ""
	for _, it := range sess.Items() {
		if !scanner.IsFiles(it) || it.DupGroup != group {
			continue
		}
		n++
		if it.ID == keep || filepath.IsAbs(keep) && paths.Relate(it.Path, keep) == paths.Equal {
			stays = it.Path
		}
	}
	return fmt.Sprintf("The group of equal files has %s; %s stays and the other %d are taken.", copyCount(n), visible(stays), n-1)
}
