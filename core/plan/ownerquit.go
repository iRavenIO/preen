package plan

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/iRavenIO/preen/core/scanner"
)

// OwnerApp is the running application of an owner, as the plan sees it.
type OwnerApp struct {
	Name       string // the app's name
	BundlePath string // absolute, clean, ends in ".app"
}

// OwnerQuit is an app the run quits before the items that wait on it, and
// opens again after them.
type OwnerQuit struct {
	BundleID, Name, BundlePath string
	Items                      int   // accepted items that wait on it
	Bytes                      int64 // their size, summed the way the plan's totals sum it
}

var (
	// ErrQuitOwnerUnknown is the answer to a quit_owners entry that owns no item
	// of the request.
	ErrQuitOwnerUnknown = errors.New("plan: quit_owners names an owner of no item of the request")
	// ErrQuitOwnersRoot is the answer to quit_owners sent to a root planner.
	ErrQuitOwnersRoot = errors.New("plan: quit_owners is not for the helper")
)

type ownerAppAnswer struct {
	app OwnerApp
	ok  bool
}

// lowerSet makes a set of the lower-case forms of list.
func lowerSet(list []string) map[string]bool {
	if len(list) == 0 {
		return nil
	}
	m := make(map[string]bool, len(list))
	for _, s := range list {
		m[strings.ToLower(s)] = true
	}
	return m
}

// cleanOwnerList trims the list, drops empty entries and drops duplicates
// without regard to case. The order is kept.
func cleanOwnerList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		k := strings.ToLower(s)
		if s == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

// checkQuitOwners cleans req.QuitOwners and refuses the request when a root
// planner got any, or when one names an owner of no requested item.
func (p *Planner) checkQuitOwners(req Request, items []scanner.Item) ([]string, error) {
	list := cleanOwnerList(req.QuitOwners)
	if len(list) == 0 {
		return nil, nil
	}
	isRoot := p.d.IsRoot
	if isRoot == nil {
		isRoot = RunsAsRoot
	}
	if p.d.RootEngine || isRoot() {
		return nil, ErrQuitOwnersRoot
	}
	have := map[string]bool{}
	for _, it := range items {
		for _, o := range it.Owners {
			have[strings.ToLower(o)] = true
		}
	}
	for _, o := range list {
		if !have[strings.ToLower(o)] {
			return nil, fmt.Errorf("%w: %s", ErrQuitOwnerUnknown, o)
		}
	}
	return list, nil
}

// neverQuit says whether an owner is one the run never quits: Preen and the
// Finder.
func neverQuit(o string) bool {
	l := strings.ToLower(o)
	return l == "dev.koushamad.preen" || strings.HasPrefix(l, "dev.koushamad.preen.") || l == "com.apple.finder"
}

// appOf asks OwnerApp once per owner and judges the answer.
func (p *Planner) appOf(o string, st *makeState) (OwnerApp, bool) {
	k := strings.ToLower(o)
	if a, ok := st.apps[k]; ok {
		return a.app, a.ok
	}
	var ans ownerAppAnswer
	if p.d.OwnerApp != nil {
		app, ok, err := p.d.OwnerApp(o)
		bp := app.BundlePath
		if ok && err == nil && filepath.IsAbs(bp) && filepath.Clean(bp) == bp && strings.HasSuffix(bp, ".app") {
			ans = ownerAppAnswer{app, true}
		}
	}
	if st.apps == nil {
		st.apps = map[string]ownerAppAnswer{}
	}
	st.apps[k] = ans
	return ans.app, ans.ok
}

// quittableOwners says whether every running owner of an item is one the person
// agreed to have quit and one the run can quit. It returns those owners as the
// item writes them. Without quit_owners it says no, so nothing is quit.
func (p *Planner) quittableOwners(owners []string, st *makeState) ([]string, bool) {
	if len(st.asked) == 0 {
		return nil, false
	}
	var out []string
	seen := map[string]bool{}
	for _, o := range owners {
		running, _, err := p.d.Owners([]string{o})
		if err != nil {
			return nil, false
		}
		if !running {
			continue
		}
		switch {
		case !st.asked[strings.ToLower(o)], strings.HasPrefix(o, "/"), neverQuit(o):
			return nil, false
		}
		if _, ok := p.appOf(o, st); !ok {
			return nil, false
		}
		if k := strings.ToLower(o); !seen[k] {
			seen[k] = true
			out = append(out, o)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// fillOwnerQuits lists, from the accepted items that remain, the apps the run
// quits, in order of first appearance.
func (p *Planner) fillOwnerQuits(pl *Plan, st *makeState) {
	idx := map[string]int{}
	for _, a := range pl.Accepted {
		for _, o := range a.QuitOwners {
			k := strings.ToLower(o)
			i, ok := idx[k]
			if !ok {
				app, _ := p.appOf(o, st)
				name := app.Name
				if name == "" && p.d.OwnerName != nil {
					name = p.d.OwnerName(o)
				}
				pl.OwnerQuits = append(pl.OwnerQuits, OwnerQuit{BundleID: o, Name: name, BundlePath: app.BundlePath})
				i = len(pl.OwnerQuits) - 1
				idx[k] = i
			}
			pl.OwnerQuits[i].Items++
			pl.OwnerQuits[i].Bytes += a.Item.SizeOnDisk
		}
	}
}
