package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/iRavenIO/preen/core/firewall"
	"golang.org/x/text/unicode/norm"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// fw_list_search finds names in one list. The engine
// reads the names from the helper as the export does and keeps the names of
// the last list it read while its version and count stay the same.

const (
	opFwListSearch  = "fw_list_search"
	fwListFoundType = "fw_list_found"

	// maxSearchNames is the most names one answer carries.
	maxSearchNames = 200
	// maxSearchQuery is the longest query in bytes.
	maxSearchQuery = 100
	// maxSearchOffset is the largest offset a search takes.
	maxSearchOffset = 10_000_000

	searchOffsetText = "offset must be a whole number of 0 or more"

	// fwNamesIdle is how long cached names stay when no search uses them.
	fwNamesIdle = 5 * time.Minute
)

// fwNamesCache holds the names of one list, read in full. The names are
// dropped when no search used them for fwNamesIdle.
type fwNamesCache struct {
	mu      sync.Mutex
	id      string
	version int64
	count   int
	names   []string

	used   time.Time
	timer  *time.Timer
	flight *fwFlight

	// after starts the idle timer. Tests replace it; nil means time.AfterFunc.
	after func(d time.Duration, f func()) *time.Timer
	// joined runs when a search starts to wait for another search's read. It
	// is read under mu. Tests set it; nil in use.
	joined func()
}

// fwFlight is one read of a list that other searches can wait for.
type fwFlight struct {
	id        string
	version   int64
	count     int
	done      chan struct{}
	names     []string
	ok        bool
	code, msg string
	cancelled bool // the reader was stopped, so the result says nothing of the list
}

// touch marks the cache as used now and keeps the idle timer running. The
// caller holds c.mu.
func (c *fwNamesCache) touch(s *server) {
	c.used = s.now()
	if c.timer != nil || len(c.names) == 0 {
		return
	}
	after := c.after
	if after == nil {
		after = time.AfterFunc
	}
	c.timer = after(fwNamesIdle, func() { c.idle(s) })
}

// stop ends the idle timer and drops the names: the server ends.
func (c *fwNamesCache) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.id, c.version, c.count, c.names = "", 0, 0, nil
}

// idle runs when the idle timer fires: it drops the names when they were not
// used for fwNamesIdle, else it waits for the rest of the time.
func (c *fwNamesCache) idle(s *server) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timer = nil
	if left := fwNamesIdle - s.now().Sub(c.used); left > 0 {
		after := c.after
		if after == nil {
			after = time.AfterFunc
		}
		c.timer = after(left, func() { c.idle(s) })
		return
	}
	c.id, c.version, c.count, c.names = "", 0, 0, nil
}

// fwListFoundEvent answers fw_list_search.
type fwListFoundEvent struct {
	Type      string   `json:"type"`
	RequestID string   `json:"request_id"`
	List      string   `json:"list"`
	Count     int      `json:"count"`
	Matched   int      `json:"matched"`
	Offset    int      `json:"offset"`
	Names     []string `json:"names"`
}

// searchOffset reads the offset of a search: missing means 0; otherwise a
// JSON number written as whole digits, 0 to maxSearchOffset.
func searchOffset(raw json.RawMessage) (int, bool) {
	if raw == nil {
		return 0, true
	}
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || len(t) > 9 {
		return 0, false
	}
	for _, c := range t {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(string(t))
	if err != nil || n > maxSearchOffset {
		return 0, false
	}
	return n, true
}

// searchQueryCheck gives the words of a bad query: it must be given, at most
// maxSearchQuery bytes, and hold only letters (of any script), digits, dots, hyphens and
// underscores. An empty query matches every name.
func searchQueryCheck(q *string) string {
	if q == nil {
		return "query is missing"
	}
	if len(*q) > maxSearchQuery {
		return "query is over 100 characters"
	}
	if !utf8.ValidString(*q) {
		return "query is not text"
	}
	for _, c := range *q {
		if !(unicode.IsLetter(c) || unicode.IsMark(c) || unicode.IsDigit(c) || c == '.' || c == '-' || c == '_' || c == '\u200c' || c == '\u200d') {
			return "query holds letters, digits, dots, hyphens and underscores only"
		}
	}
	return ""
}

// fwSearchNames gives the names of list id and its count. It always reads
// part 0; when the cache holds the whole list at that version and count, it
// reads no more parts. Otherwise it reads every part and keeps the names. When
// another search is already reading that list at that version, it waits for
// that read and uses its result.
func (s *server) fwSearchNames(ctx context.Context, o *fwOut, id string) ([]string, int, bool) {
	first, ok := s.fwNamesPart(ctx, o, id, 0)
	if !ok {
		return nil, 0, false
	}
	c := &s.fwNamesCache
	for {
		c.mu.Lock()
		if c.id == id && c.version == first.Version && c.count == first.Count && len(c.names) == c.count {
			names := c.names
			c.touch(s)
			c.mu.Unlock()
			return names, first.Count, true
		}
		if f := c.flight; f != nil && f.id == id && f.version == first.Version && f.count == first.Count {
			joined := c.joined
			c.mu.Unlock()
			if joined != nil {
				joined()
			}
			select {
			case <-f.done:
			case <-ctx.Done():
				o.fail(fwFailureOf(callEnd{code: codeCancelled}, true))
				return nil, 0, false
			}
			if f.cancelled {
				continue
			}
			if !f.ok {
				o.fail(f.code, f.msg)
				return nil, 0, false
			}
			return f.names, first.Count, true
		}
		f := &fwFlight{id: id, version: first.Version, count: first.Count, done: make(chan struct{})}
		c.flight = f
		c.mu.Unlock()

		names, ok := s.fwNamesAfter(ctx, o, id, first)

		c.mu.Lock()
		f.names, f.ok, f.code, f.msg = names, ok, o.code, o.msg
		f.cancelled = !ok && ctx.Err() != nil
		if c.flight == f {
			c.flight = nil
		}
		if ok {
			c.id, c.version, c.count, c.names = id, first.Version, first.Count, names
			c.touch(s)
		}
		c.mu.Unlock()
		close(f.done)
		if !ok {
			return nil, 0, false
		}
		return names, first.Count, true
	}
}

// fwSearch answers fw_list_search: the names that hold the query, in lower
// case, in the list's order, from the match at the offset on, at most
// maxSearchNames of them. Matched counts every match.
func (s *server) fwSearch(ctx context.Context, o *fwOut, req request) {
	offset, _ := searchOffset(req.Offset)
	names, count, ok := s.fwSearchNames(ctx, o, req.ID)
	if !ok {
		return
	}
	q := searchText(*req.Query)
	// A query with letters outside ASCII is looked for in the readable form
	// of the names that have one.
	readable := strings.IndexFunc(q, func(r rune) bool { return r > unicode.MaxASCII }) >= 0
	found := []string{}
	matched := 0
	for _, n := range names {
		in := n
		if readable {
			in = searchText(firewall.ReadableName(n))
		}
		if strings.Contains(in, q) {
			if matched >= offset && len(found) < maxSearchNames {
				found = append(found, n)
			}
			matched++
		}
	}
	o.ev = fwListFoundEvent{Type: fwListFoundType, RequestID: o.id, List: req.ID, Count: count, Matched: matched,
		Offset: offset, Names: found}
}

// searchText is the form a query is looked for in: one form for a letter with
// its accent, small letters and no joiners, since a list holds no joiner.
func searchText(q string) string {
	return strings.ToLower(norm.NFC.String(strings.NewReplacer("\u200c", "", "\u200d", "").Replace(q)))
}
