package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
)

// fw_list_search finds names in one list (phase 4, section 22). The engine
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
)

// fwNamesCache holds the names of one list, read in full.
type fwNamesCache struct {
	mu      sync.Mutex
	id      string
	version int64
	count   int
	names   []string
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
// maxSearchQuery bytes, and hold only letters, digits, dots, hyphens and
// underscores. An empty query matches every name.
func searchQueryCheck(q *string) string {
	if q == nil {
		return "query is missing"
	}
	if len(*q) > maxSearchQuery {
		return "query is over 100 characters"
	}
	for i := 0; i < len(*q); i++ {
		c := (*q)[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return "query holds letters, digits, dots, hyphens and underscores only"
		}
	}
	return ""
}

// fwSearchNames gives the names of list id and its count. It always reads
// part 0; when the cache holds the whole list at that version and count, it
// reads no more parts. Otherwise it reads every part and keeps the names.
func (s *server) fwSearchNames(ctx context.Context, o *fwOut, id string) ([]string, int, bool) {
	first, ok := s.fwNamesPart(ctx, o, id, 0)
	if !ok {
		return nil, 0, false
	}
	c := &s.fwNamesCache
	c.mu.Lock()
	if c.id == id && c.version == first.Version && c.count == first.Count && len(c.names) == c.count {
		names := c.names
		c.mu.Unlock()
		return names, first.Count, true
	}
	c.mu.Unlock()
	names, ok := s.fwNamesAfter(ctx, o, id, first)
	if !ok {
		return nil, 0, false
	}
	c.mu.Lock()
	c.id, c.version, c.count, c.names = id, first.Version, first.Count, names
	c.mu.Unlock()
	return names, first.Count, true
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
	q := strings.ToLower(*req.Query)
	found := []string{}
	matched := 0
	for _, n := range names {
		if strings.Contains(n, q) {
			if matched >= offset && len(found) < maxSearchNames {
				found = append(found, n)
			}
			matched++
		}
	}
	o.ev = fwListFoundEvent{Type: fwListFoundType, RequestID: o.id, List: req.ID, Count: count, Matched: matched,
		Offset: offset, Names: found}
}
