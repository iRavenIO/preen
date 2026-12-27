//go:build preentest

package helper

import (
	"fmt"
	"testing"

	"github.com/iRavenIO/preen/core/nethist"
)

func recordsRaw(batch int, at int64, records ...string) string {
	all := ""
	for i, r := range records {
		if i > 0 {
			all += ","
		}
		all += fmt.Sprintf(`{%s,"time":%d}`, r, at)
	}
	return fmt.Sprintf(`{"op":"filter_records","batch":%d,"dropped":0,"records":[%s]}`, batch, all)
}

const (
	mailRecord = `"name":"Mail","bundle_id":"com.apple.mail","address":"8.8.8.8","host":"imap.example.com","port":993,` +
		`"proto":"tcp","direction":"out","bytes_in":100,"bytes_out":10,"blocked":false`
	toolRecord = `"name":"curl","address":"9.9.9.9","port":443,"proto":"udp","direction":"in","bytes_in":0,"bytes_out":0,"blocked":true`
)

// feedRig is a hub that hands its records to the history of a histRig.
func feedRig(t *testing.T) (*histRig, *FilterHub, *filterPeer) {
	t.Helper()
	r := newHistRig(t, nil)
	h := newFilterHub(t)
	h.SetSink(r.h)
	p := greeted(t, h)
	r.tick() // the first time without a filter is over
	return r, h, p
}

func (r *histRig) history(t *testing.T, app string) []nethist.Request {
	t.Helper()
	p, err := r.h.store.History(app, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	return p.Requests
}

func (p *filterPeer) confirmed(t *testing.T, raw string) {
	t.Helper()
	p.say(t, raw)
	if m := p.line.take(t, 1); m[0]["type"] != "filter_records_ok" {
		t.Fatalf("%v", m)
	}
}

func TestFilterRecordsBecomeRequests(t *testing.T) {
	r, _, p := feedRig(t)
	at := r.now().Unix()
	byRule := toolRecord + `,"by":"0000000000000001"`
	p.confirmed(t, recordsRaw(1, at, mailRecord, byRule, toolRecord+`,"by":"answer"`, toolRecord+`,"by":"no-answer"`,
		toolRecord+`,"by":"too-many"`, toolRecord+`,"by":"not-asked"`))
	mail := r.history(t, "com.apple.mail")
	if len(mail) != 1 || mail[0].Host != "imap.example.com" || mail[0].Proto != "TCP" || mail[0].Direction != "outgoing" ||
		mail[0].App != "Mail" || mail[0].BundleID != "com.apple.mail" || mail[0].Blocked {
		t.Fatalf("%+v", mail)
	}
	var words []string
	for _, q := range r.history(t, "name:curl") {
		if !q.Blocked || q.Direction != "incoming" || q.Proto != "UDP" {
			t.Errorf("%+v", q)
		}
		words = append(words, q.BlockedRule+"|"+q.BlockedBy)
	}
	want := "[| |strict mode, too many questions |strict mode, no answer |your answer 0000000000000001|]"
	if fmt.Sprint(words) != want {
		t.Errorf("blocked %v, want %s", words, want)
	}
}

func TestTheFilterFeedsOnlyWhileItIsOn(t *testing.T) {
	r, h, p := feedRig(t)
	// look ticks a new connection, ends it, and gives what the look stored.
	n := uint16(50000)
	look := func() int {
		n++
		r.set(histRow(n, "8.8.8.8:993"))
		r.tick()
		r.set()
		r.tick()
		return len(r.history(t, "com.apple.mail"))
	}
	if look() != 0 {
		t.Error("stored while the filter is on")
	}
	p.state(t, "fault", 0)
	if look() != 1 {
		t.Error("a filter with a fault feeds")
	}
	p.state(t, "on", 0)
	if look() != 1 {
		t.Error("stored while the filter is on again")
	}
	p.c.Close()
	if look() != 2 {
		t.Error("a filter that went away feeds")
	}
	p = greeted(t, h)
	if look() != 2 {
		t.Error("stored while the new filter is on")
	}
	connectFilter(t, h) // takes its place and says nothing yet
	if look() != 3 {
		t.Error("a filter that only connected feeds")
	}
}

func TestABatchSentAgainOnANewConnectionIsStoredOnce(t *testing.T) {
	r, h, p := feedRig(t)
	at := r.now().Unix()
	p.confirmed(t, recordsRaw(7, at, mailRecord))
	p = greeted(t, h) // the answer got lost with the connection
	p.confirmed(t, recordsRaw(7, at, mailRecord))
	if n := len(r.history(t, "com.apple.mail")); n != 1 {
		t.Fatalf("%d stored", n)
	}
	// The same flow told in a later batch is another one.
	p.confirmed(t, recordsRaw(8, at, mailRecord))
	// A filter that started again counts its batches anew.
	p = greeted(t, h)
	p.confirmed(t, recordsRaw(7, at+1, mailRecord))
	if n := len(r.history(t, "com.apple.mail")); n != 3 {
		t.Fatalf("%d stored", n)
	}
}

func TestABatchThatCannotBeStoredStaysWithTheFilter(t *testing.T) {
	r, _, p := feedRig(t)
	at := r.now().Unix()
	r.h.Close()
	p.say(t, recordsRaw(1, at, mailRecord))
	if m := p.line.take(t, 1); m[0]["type"] != "error" {
		t.Fatalf("%v", m)
	}
}
