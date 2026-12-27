package maintain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// maxSnapshots is the most dates one list may hold.
const maxSnapshots = 1000

// The two headings tmutil writes: the second when the volume group has not
// exactly one mounted disk.
const (
	snapshotHeading = "Snapshot dates for disk /:"
	groupHeading    = "Snapshot dates for volume group containing disk /:"
)

var dateShape = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{6}$`)

// ValidDate says whether s has the shape of a snapshot date and is a real one.
func ValidDate(s string) bool {
	if !dateShape.MatchString(s) {
		return false
	}
	_, err := time.Parse("2006-01-02-150405", s)
	return err == nil
}

// lines is the lines of a whole text: every line ends with a newline, so that
// a cut text is not taken for a short one.
func lines(out []byte) ([]string, bool) {
	s, whole := strings.CutSuffix(string(out), "\n")
	if !whole {
		return nil, false
	}
	return strings.Split(s, "\n"), true
}

// parseSpotlight reads the output of mdutil -s /: the line "/:", then one line
// that starts with a tab.
func parseSpotlight(out []byte) (string, error) {
	l, ok := lines(out)
	if ok && len(l) == 2 && l[0] == "/:" {
		if v, tab := strings.CutPrefix(l[1], "\t"); tab {
			v = strings.TrimRight(v, " ")
			// A file at the root of the disk switches it off too.
			if strings.HasPrefix(v, "Indexing and searching disabled because of ") {
				return SpotlightOff, nil
			}
			switch v {
			case "Indexing enabled.":
				return SpotlightOn, nil
			case "Indexing disabled.", "Indexing and searching disabled.":
				return SpotlightOff, nil
			}
		}
	}
	return SpotlightUnknown, errors.New("maintain: the state of Spotlight is not the expected text")
}

// parseSnapshots reads the output of tmutil listlocalsnapshotdates /: the
// heading, then one date a line.
func parseSnapshots(out []byte) ([]string, error) {
	bad := errors.New("maintain: the list of snapshots is not the expected one")
	l, ok := lines(out)
	if !ok || (l[0] != snapshotHeading && l[0] != groupHeading) {
		return nil, bad
	}
	if len(l)-1 > maxSnapshots {
		return nil, fmt.Errorf("maintain: there are more than %d snapshots", maxSnapshots)
	}
	dates := []string{}
	seen := map[string]bool{}
	for _, d := range l[1:] {
		if !ValidDate(d) || seen[d] {
			return nil, bad
		}
		seen[d] = true
		dates = append(dates, d)
	}
	return dates, nil
}
