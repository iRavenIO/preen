package netmon

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

var (
	resolver = netip.MustParseAddrPort("192.0.2.53:53")
	t0       = time.Unix(5000, 0)
)

func TestQueriesMatchOnce(t *testing.T) {
	var q Queries
	q.Sent(resolver, 40000, 0x1234, "Example.COM", 1, t0)
	if !q.Match(resolver, 40000, 0x1234, "example.com", 1, t0.Add(time.Second)) {
		t.Fatal("the answer to a sent query refused")
	}
	// replay of the same response
	if q.Match(resolver, 40000, 0x1234, "example.com", 1, t0.Add(time.Second)) {
		t.Fatal("a response was accepted twice")
	}
	if q.Len() != 0 {
		t.Fatal(q.Len())
	}
}

func TestQueriesCaseAndMappedResolver(t *testing.T) {
	var q Queries
	q.Sent(netip.MustParseAddrPort("[::ffff:192.0.2.53]:53"), 1, 7, "a.example", 28, t0)
	if !q.Match(resolver, 1, 7, "A.EXAMPLE", 28, t0) {
		t.Fatal("case or mapped address told apart")
	}
}

// Each of the five facts must agree; a response that fails leaves the query
// for the real answer.
func TestQueriesRefuseWhatDisagrees(t *testing.T) {
	var q Queries
	q.Sent(resolver, 40000, 0x1234, "example.com", 1, t0)
	now := t0.Add(time.Second)
	cases := map[string]bool{
		"wrong txid":          q.Match(resolver, 40000, 0x1235, "example.com", 1, now),
		"wrong resolver":      q.Match(netip.MustParseAddrPort("192.0.2.54:53"), 40000, 0x1234, "example.com", 1, now),
		"wrong resolver port": q.Match(netip.MustParseAddrPort("192.0.2.53:5353"), 40000, 0x1234, "example.com", 1, now),
		"wrong port":          q.Match(resolver, 40001, 0x1234, "example.com", 1, now),
		"wrong name":          q.Match(resolver, 40000, 0x1234, "apple.com", 1, now),
		"wrong type":          q.Match(resolver, 40000, 0x1234, "example.com", 28, now),
		"no resolver":         q.Match(netip.AddrPort{}, 40000, 0x1234, "example.com", 1, now),
	}
	for name, got := range cases {
		if got {
			t.Errorf("%s accepted", name)
		}
	}
	if !q.Match(resolver, 40000, 0x1234, "example.com", 1, now) {
		t.Fatal("the real answer refused after the false ones")
	}
}

func TestQueriesExpire(t *testing.T) {
	var q Queries
	q.Sent(resolver, 1, 1, "a.example", 1, t0)
	if q.Match(resolver, 1, 1, "a.example", 1, t0.Add(5*time.Second)) {
		t.Fatal("a response after 5 seconds accepted")
	}
	q.Sent(resolver, 1, 2, "a.example", 1, t0)
	if !q.Match(resolver, 1, 2, "a.example", 1, t0.Add(5*time.Second-time.Nanosecond)) {
		t.Fatal("a response just inside 5 seconds refused")
	}
	// an expired query is swept by the next Sent
	q.Sent(resolver, 1, 3, "b.example", 1, t0)
	q.Sent(resolver, 1, 4, "c.example", 1, t0.Add(time.Minute))
	if q.Len() != 1 {
		t.Fatalf("%d held", q.Len())
	}
}

func TestQueriesCapped(t *testing.T) {
	var q Queries
	for i := 0; i < 3*queriesMax; i++ {
		q.Sent(resolver, uint16(i), uint16(i>>4), fmt.Sprintf("h%d.example", i), 1, t0.Add(time.Duration(i)*time.Microsecond))
		if q.Len() > queriesMax {
			t.Fatalf("%d pending", q.Len())
		}
	}
	if q.Len() != queriesMax {
		t.Fatalf("%d pending", q.Len())
	}
	// the oldest went, the newest stayed
	last := 3*queriesMax - 1
	if !q.Match(resolver, uint16(last), uint16(last>>4), fmt.Sprintf("h%d.example", last), 1, t0.Add(time.Second)) {
		t.Fatal("the newest query is gone")
	}
	if q.Match(resolver, 0, 0, "h0.example", 1, t0.Add(time.Second)) {
		t.Fatal("the oldest query is still held")
	}
}

// The same query sent again and again must not grow the queue.
func TestQueriesQueueBounded(t *testing.T) {
	var q Queries
	q.Sent(resolver, 9, 9, "x.example", 1, t0)
	for i := 0; i < 100000; i++ {
		q.Sent(resolver, 1, 1, "y.example", 1, t0.Add(time.Duration(i)*time.Microsecond))
	}
	if len(q.queue) > 2*queriesMax {
		t.Fatalf("queue holds %d items for two queries", len(q.queue))
	}
}

// A message that ParseDNSQuery and ParseDNSAnswer read gives the same facts.
func TestQueriesWithParsers(t *testing.T) {
	var q Queries
	txid, name, qt, ok := ParseDNSQuery(queryMsg(0x0100, "Example.com", 1))
	if !ok {
		t.Fatal("query refused")
	}
	q.Sent(resolver, 5353, txid, name, qt, t0)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	_, id, qn, qty, ok := ParseDNSAnswer(resp)
	if !ok || !q.Match(resolver, 5353, id, qn, qty, t0) {
		t.Fatal("response did not match its query")
	}
}
