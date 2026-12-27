package nethist

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestBlockedFieldsValid(t *testing.T) {
	ok := func(list, rule string) Request {
		r := goodReq(1, base, "a")
		r.Blocked, r.BlockedBy, r.BlockedList, r.BlockedRule = true, "example.com (malware)", list, rule
		return r
	}
	for name, r := range map[string]Request{
		"list":       ok("malware", ""),
		"own list":   ok("u-0123456789ab", ""),
		"rule":       ok("", "r-1"),
		"neither":    ok("", ""),
		"list at 16": ok(strings.Repeat("a", MaxBlockedList), ""),
		"rule at 64": ok("", strings.Repeat("a", MaxBlockedRule)),
	} {
		if err := r.Valid(); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
	notBlocked := ok("malware", "")
	notBlocked.Blocked, notBlocked.BlockedBy = false, ""
	ruleNotBlocked := ok("", "r-1")
	ruleNotBlocked.Blocked, ruleNotBlocked.BlockedBy = false, ""
	for name, r := range map[string]Request{
		"list too long":    ok(strings.Repeat("a", MaxBlockedList+1), ""),
		"rule too long":    ok("", strings.Repeat("a", MaxBlockedRule+1)),
		"both":             ok("malware", "r-1"),
		"list upper":       ok("Malware", ""),
		"list slash":       ok("../x", ""),
		"rule space":       ok("", "r 1"),
		"rule control":     ok("", "r\n1"),
		"list not blocked": notBlocked,
		"rule not blocked": ruleNotBlocked,
		"list not utf8":    ok("a\xff", ""),
	} {
		if r.Valid() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestStoreBlockedPagingAndMatch(t *testing.T) {
	s := openStore(t, storeDir(t), Options{Now: newClock(base + 3*day).Now})
	var want, wantMal []uint64
	seq := uint64(0)
	for d := int64(0); d < 3; d++ {
		for i := int64(0); i < 6; i++ {
			seq++
			r := goodReq(seq, base+d*day+i, "a")
			switch i % 3 {
			case 0:
				r.Blocked, r.BlockedBy, r.BlockedList = true, "x (malware)", "malware"
				wantMal = append([]uint64{seq}, wantMal...)
				want = append([]uint64{seq}, want...)
			case 1:
				r.Blocked, r.BlockedBy, r.BlockedRule = true, "x", "r-1"
				want = append([]uint64{seq}, want...)
			}
			mustAppend(t, s, r)
		}
	}
	if _, _, err := s.Blocked("", 0, nil); err != ErrBadLimit {
		t.Fatalf("limit 0: %v", err)
	}
	if _, _, err := s.Blocked("", MaxPage+1, nil); err != ErrBadLimit {
		t.Fatalf("limit too big: %v", err)
	}
	if _, _, err := s.Blocked("nope", 10, nil); err != ErrBadCursor {
		t.Fatalf("bad cursor: %v", err)
	}
	var got []uint64
	before := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging does not end")
		}
		reqs, next, err := s.Blocked(before, 4, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(reqs) > 4 {
			t.Fatalf("page of %d", len(reqs))
		}
		for _, r := range reqs {
			if !r.Blocked {
				t.Fatalf("not blocked: %+v", r)
			}
		}
		got = append(got, seqs(reqs)...)
		if next == "" {
			break
		}
		before = next
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("all %v, want %v", got, want)
	}
	reqs, next, err := s.Blocked("", 200, func(r Request) bool { return r.BlockedList == "malware" })
	if err != nil || next != "" {
		t.Fatalf("%v %q", err, next)
	}
	if g := seqs(reqs); !reflect.DeepEqual(g, wantMal) {
		t.Fatalf("malware %v, want %v", g, wantMal)
	}
	if reqs[0].BlockedList != "malware" || reqs[0].BlockedRule != "" {
		t.Fatalf("fields %+v", reqs[0])
	}
}

func TestOldRecordsReadWithoutNewFields(t *testing.T) {
	r := goodReq(1, base, "a")
	r.Blocked, r.BlockedBy = true, "example.com (malware)"
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "blocked_list") || strings.Contains(string(b), "blocked_rule") {
		t.Fatalf("empty new fields written: %s", b)
	}
	got, ok := parseLine(b)
	if !ok || !got.Blocked || got.BlockedList != "" || got.BlockedRule != "" {
		t.Fatalf("%+v %v", got, ok)
	}
	s := openStore(t, storeDir(t), Options{Now: newClock(base).Now})
	mustAppend(t, s, r)
	reqs, _, err := s.Blocked("", 10, nil)
	if err != nil || len(reqs) != 1 || !reflect.DeepEqual(reqs[0], r) {
		t.Fatalf("%v %+v", err, reqs)
	}
}
