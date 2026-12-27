package plan

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// Homes are the two forms of the home folder: as the scan wrote item paths,
// and with every link resolved.
type Homes struct{ Plain, Resolved string }

// HomesNow reads both forms of the home folder.
func HomesNow() (Homes, error) {
	plain, err := paths.Expand("~")
	if err != nil {
		return Homes{}, err
	}
	resolved, err := filepath.EvalSymlinks(plain)
	if err != nil {
		return Homes{}, err
	}
	return Homes{Plain: plain, Resolved: resolved}, nil
}

// below reports whether p is strictly below root, comparing names without
// regard to case, as the scanner does.
func below(p, root string) bool {
	return len(p) > len(root)+1 && p[len(root)] == '/' && strings.EqualFold(p[:len(root)], root)
}

// CommandPath decides whether p may be the target of an owner command. Inside
// the home it must pass the path checker as any item does (inHome is true).
// Outside the home it must lie strictly below the entry's outside_root, must
// not be the home or inside it or hold it by any name, and the checker may
// answer only "outside-home" for it. Anything else gives a reason in why.
func CommandPath(c *paths.Checker, e catalogue.Entry, p string, h Homes) (inHome bool, why string) {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ContainsRune(p, 0) {
		return false, "the path is not clean and absolute"
	}
	v := c.Check(p)
	switch {
	case v.Allowed:
		// Inside the home by what the system says; the engine also wants it
		// inside by name, so a path that only leads there is refused.
		if paths.Relate(p, h.Plain) != paths.Inside && paths.Relate(p, h.Resolved) != paths.Inside {
			return false, "the path leads into the home but is not written below it"
		}
		return true, ""
	case v.Reason != paths.ReasonOutsideHome:
		return false, fmt.Sprintf("%s (%s)", v.Reason, v.Protected)
	}
	switch {
	case e.OutsideRoot == "":
		return false, "this entry may not act on a path outside the home"
	case !below(p, e.OutsideRoot):
		return false, "the path is not below " + e.OutsideRoot
	}
	for _, home := range []string{h.Plain, h.Resolved} {
		if paths.Relate(p, home) != paths.None {
			return false, "the path is the home folder, inside it or holds it"
		}
	}
	return false, ""
}

// LocatedIn reports whether p is a folder the tool located or inside one. The
// item path is also tried with the home written in its other form.
func LocatedIn(dirs []string, p string, h Homes) bool {
	forms := []string{p}
	for _, pair := range [][2]string{{h.Plain, h.Resolved}, {h.Resolved, h.Plain}} {
		if pair[0] != pair[1] && paths.Relate(p, pair[0]) == paths.Inside {
			forms = append(forms, filepath.Join(pair[1], strings.TrimPrefix(p, pair[0])))
		}
	}
	for _, d := range dirs {
		for _, f := range forms {
			if r := paths.Relate(f, d); r == paths.Equal || r == paths.Inside {
				return true
			}
		}
	}
	return false
}

// Lookup finds the entry of an item and the tool of that entry. A missing
// piece, or an entry that does not remove by command, is a reason.
func Lookup(entry func(string) (catalogue.Entry, bool), tool func(string) (catalogue.Tool, bool), it scanner.Item) (catalogue.Entry, catalogue.Tool, string) {
	if entry == nil || tool == nil {
		return catalogue.Entry{}, catalogue.Tool{}, "no catalogue to look the command up in"
	}
	e, ok := entry(it.RuleID)
	switch {
	case !ok:
		return catalogue.Entry{}, catalogue.Tool{}, fmt.Sprintf("no entry %q in the catalogue", it.RuleID)
	case e.Remove != catalogue.RemoveCommand || it.Remove != catalogue.RemoveCommand:
		return catalogue.Entry{}, catalogue.Tool{}, "the entry does not remove by command"
	}
	t, ok := tool(e.Tool)
	if !ok {
		return catalogue.Entry{}, catalogue.Tool{}, fmt.Sprintf("no tool %q in the catalogue", e.Tool)
	}
	if t.Timeout <= 0 {
		return catalogue.Entry{}, catalogue.Tool{}, "the tool has no timeout"
	}
	return e, t, ""
}

// SameArgs reports whether the entry builds exactly the argument list the
// item carries.
func SameArgs(e catalogue.Entry, it scanner.Item) error {
	args, err := owner.CommandArgs(e, it.Value)
	switch {
	case err != nil:
		return err
	case len(it.Command) == 0 || !slices.Equal(args, it.Command):
		return errors.New("the command of the item is not the one the entry builds")
	}
	return nil
}

// makeState is what one Make shares between its items: the home folder and
// the answers of locate, each asked once.
type makeState struct {
	homes    Homes
	homesErr error
	homesSet bool
	located  map[string]locateAnswer
	// pictures holds the group of each picture of a request of similar photos.
	pictures map[string]int
	// quit is set when the request names apps to quit or settings to handle,
	// and needsQuit says that the item checked last was accepted although its
	// app runs.
	quit      *quitState
	needsQuit bool
	// asked is the request's quit_owners in lower case; quitOwners are the
	// owners the item checked last needs quit; apps caches OwnerApp answers
	// (see ownerquit.go).
	asked      map[string]bool
	quitOwners []string
	apps       map[string]ownerAppAnswer
	// root is set when the request names apps that go to root.
	root *rootState
	// refused holds the apps the root side refused, by app key.
	refused map[string]RootRefused
	// files is set when the request holds Files items: what was looked up for
	// them once, and the paths seen.
	files *filesState
}

type locateAnswer struct {
	dirs []string
	err  error
}

func (s *makeState) homeForms() (Homes, error) {
	if !s.homesSet {
		s.homes, s.homesErr = HomesNow()
		s.homesSet = true
	}
	return s.homes, s.homesErr
}

// commandChecks are the checks only a command item gets, after the checks
// every item gets. They return the reason and detail of a refusal.
func (p *Planner) commandChecks(it scanner.Item, e catalogue.Entry, t catalogue.Tool, st *makeState) (Reason, string) {
	if _, err := p.resolve(t); err != nil {
		return ReasonToolMissing, err.Error()
	}
	if err := SameArgs(e, it); err != nil {
		return ReasonCommandMismatch, err.Error()
	}
	if t.Locate == nil {
		return "", ""
	}
	ans, ok := st.located[t.ID]
	if !ok {
		dirs, err := p.locate(context.Background(), t)
		ans = locateAnswer{dirs, err}
		if st.located == nil {
			st.located = map[string]locateAnswer{}
		}
		st.located[t.ID] = ans
	}
	if ans.err != nil {
		return ReasonLocateMismatch, "the tool could not say where its data is: " + ans.err.Error()
	}
	h, err := st.homeForms()
	if err != nil {
		return ReasonLocateMismatch, "home folder: " + err.Error()
	}
	if !LocatedIn(ans.dirs, it.Path, h) {
		return ReasonLocateMismatch, "the tool does not keep its data where the item is"
	}
	return "", ""
}

func (p *Planner) resolve(t catalogue.Tool) (owner.Binary, error) {
	if p.d.Resolve != nil {
		return p.d.Resolve(t)
	}
	return owner.Resolve(t)
}

func (p *Planner) locate(ctx context.Context, t catalogue.Tool) ([]string, error) {
	if p.d.Locate != nil {
		return p.d.Locate(ctx, t)
	}
	return owner.Locate(ctx, t)
}
