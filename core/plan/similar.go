package plan

import (
	"errors"
	"fmt"

	"github.com/iRavenIO/preen/core/scanner"
)

// The plan of similar photos. The window compares
// the pictures and sends groups by item id; the engine takes no path from it and
// sees to it that one picture of each group stays.

// Limits of one request.
const (
	MaxSimilarGroups = 1000
	MaxSimilarIDs    = 20000
)

// SimilarGroup is one group of pictures that look alike: the items that stay and
// the items to remove, by id.
type SimilarGroup struct {
	Keep   []string `json:"keep"`
	Remove []string `json:"remove"`
}

// SimilarError refuses a request of similar photos as a whole. Its text is shown
// to the person.
type SimilarError struct{ why string }

func (e *SimilarError) Error() string { return e.why }

// similarPicks is what a valid request asks for.
type similarPicks struct {
	remove []string
	group  map[string]int     // the group of each picture to remove, from 1
	keeps  map[int][]StayCopy // the pictures that stay, by group
}

// alone says whether the request holds no other selection than its groups.
func (r Request) alone() bool {
	return len(r.Items) == 0 && len(r.Scope) == 0 && len(r.QuitApps) == 0 && len(r.SettingsApps) == 0 &&
		len(r.QuitOwners) == 0 && len(r.RootRefused) == 0
}

// resolveSimilar checks the groups against the pictures of the scan. One fault
// refuses all of it, so that nothing is removed on a request that is not what
// the window meant.
func resolveSimilar(sess source, groups []SimilarGroup) (*similarPicks, error) {
	bad := func(format string, args ...any) (*similarPicks, error) {
		return nil, &SimilarError{fmt.Sprintf(format, args...)}
	}
	if len(groups) > MaxSimilarGroups {
		return bad("too many groups of similar photos: %d, the most is %d", len(groups), MaxSimilarGroups)
	}
	total := 0
	for _, g := range groups {
		total += len(g.Keep) + len(g.Remove)
	}
	if total > MaxSimilarIDs {
		return bad("too many pictures in the request: %d, the most is %d", total, MaxSimilarIDs)
	}
	out := &similarPicks{group: map[string]int{}, keeps: map[int][]StayCopy{}}
	seen := map[string]bool{}
	for i, g := range groups {
		n := i + 1
		if len(g.Keep) == 0 {
			return bad("a group of similar photos has no picture to keep")
		}
		if len(g.Remove) == 0 {
			return bad("a group of similar photos has no picture to remove")
		}
		shots := map[string]bool{}
		for j, id := range append(append([]string{}, g.Keep...), g.Remove...) {
			if seen[id] {
				return bad("a picture stands twice in the request")
			}
			seen[id] = true
			it, ok := sess.Item(id)
			if !ok {
				return bad("the request names an item that is not part of this scan")
			}
			if !scanner.IsFiles(it) || it.FileID == nil {
				return bad("the request names an item that is not a picture of this scan")
			}
			// A RAW file and its JPEG are one picture: neither side of a
			// group may stand for the other.
			if it.Shot != "" && shots[it.Shot] {
				return bad("a group holds two files of one shot, so they are not similar photos")
			}
			shots[it.Shot] = true
			if j < len(g.Keep) {
				// The cap can only make the executor refuse more.
				if len(out.keeps[n]) < MaxStays {
					k := stayOf(it)
					k.CtimeNs = it.FileID.CtimeNs
					out.keeps[n] = append(out.keeps[n], k)
				}
				continue
			}
			out.remove = append(out.remove, id)
			out.group[id] = n
		}
	}
	return out, nil
}

var errSimilarNotAlone = &SimilarError{"similar photos are planned alone, without any other selection"}

// IsSimilarRefusal says whether err refuses a request of similar photos.
func IsSimilarRefusal(err error) bool {
	var e *SimilarError
	return errors.As(err, &e)
}
