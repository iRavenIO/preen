package netmon

import (
	"net/netip"
	"sync"
	"time"
)

const (
	queriesMax = 4096
	queryTTL   = 5 * time.Second
)

type queryKey struct {
	resolver netip.AddrPort
	port     uint16
	txid     uint16
	qtype    uint16
	qname    string // lower case
}

type queryEntry struct {
	at  time.Time
	seq uint64
}

type queryRef struct {
	key queryKey
	seq uint64
}

// Queries holds the DNS queries the Mac sent, so that a response counts only
// if it answers one of them. It keeps at most 4096, each for 5 seconds, in
// memory only. It is safe for concurrent use.
type Queries struct {
	mu    sync.Mutex
	m     map[queryKey]queryEntry
	queue []queryRef // oldest first; an item whose seq is not the entry's is stale
	head  int
	seq   uint64
}

func newQueryKey(resolver netip.AddrPort, clientPort, txid uint16, qname string, qtype uint16) queryKey {
	return queryKey{
		resolver: netip.AddrPortFrom(resolver.Addr().Unmap(), resolver.Port()),
		port:     clientPort,
		txid:     txid,
		qtype:    qtype,
		qname:    lowerString(qname),
	}
}

// Sent records an outgoing query: to resolver, from clientPort, with the
// given transaction ID, question name and type. A query that is already held
// (a retry) has its time renewed. When 4096 are held, the oldest goes.
func (q *Queries) Sent(resolver netip.AddrPort, clientPort uint16, txid uint16, qname string, qtype uint16, now time.Time) {
	if !resolver.IsValid() || qname == "" || len(qname) > maxNameLen {
		return
	}
	k := newQueryKey(resolver, clientPort, txid, qname, qtype)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.m == nil {
		q.m = map[queryKey]queryEntry{}
	}
	q.seq++
	q.m[k] = queryEntry{at: now, seq: q.seq}
	q.queue = append(q.queue, queryRef{k, q.seq})
	q.trim(now)
}

// trim drops expired entries and then the oldest while there are too many.
func (q *Queries) trim(now time.Time) {
	for q.head < len(q.queue) {
		r := q.queue[q.head]
		e, ok := q.m[r.key]
		if !ok || e.seq != r.seq {
			q.head++ // stale
			continue
		}
		if len(q.m) > queriesMax || now.Sub(e.at) >= queryTTL {
			delete(q.m, r.key)
			q.head++
			continue
		}
		break
	}
	if limit := 2*len(q.m) + 64; len(q.queue) > limit {
		live := q.queue[:0]
		for _, r := range q.queue[q.head:] {
			if e, ok := q.m[r.key]; ok && e.seq == r.seq {
				live = append(live, r)
			}
		}
		for i := len(live); i < len(q.queue); i++ {
			q.queue[i] = queryRef{}
		}
		q.queue = live
		q.head = 0
	}
}

// Match says whether a response came from resolver, to clientPort, with this
// transaction ID, question name (compared without regard to case) and type,
// for a query that Sent recorded less than 5 seconds before now. A response
// that matches is accepted once: its query is removed. One that does not
// match leaves the pending queries as they are.
func (q *Queries) Match(resolver netip.AddrPort, clientPort uint16, txid uint16, qname string, qtype uint16, now time.Time) bool {
	if !resolver.IsValid() {
		return false
	}
	k := newQueryKey(resolver, clientPort, txid, qname, qtype)
	q.mu.Lock()
	defer q.mu.Unlock()
	e, ok := q.m[k]
	if !ok {
		return false
	}
	delete(q.m, k)
	q.trim(now)
	return now.Sub(e.at) < queryTTL
}

// Len is the number of queries held, expired or not yet swept.
func (q *Queries) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.m)
}
