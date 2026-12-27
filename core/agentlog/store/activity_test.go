package store

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
)

// sameDay asks the day of e with what is kept and in full, and compares.
func (e *env) sameDay(full *Store, zone *time.Location, when string) []Activity {
	e.t.Helper()
	kept, err := e.Activity(context.Background(), zone)
	if err != nil {
		e.t.Fatal(when, err)
	}
	want, err := full.Activity(context.Background(), zone)
	if err != nil {
		e.t.Fatal(when, err)
	}
	near := func(a, b *Tokens) {
		if math.Abs(a.Cost-b.Cost) < 1e-6 {
			a.Cost = b.Cost
		}
	}
	got := make([]Activity, len(kept))
	for i, v := range kept {
		v.Models = append([]ModelTokens(nil), v.Models...)
		if i < len(want) && len(want[i].Models) == len(v.Models) {
			near(&v.Tokens, &want[i].Tokens)
			for j := range v.Models {
				near(&v.Models[j].Tokens, &want[i].Models[j].Tokens)
			}
		}
		got[i] = v
	}
	if len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		e.t.Fatalf("%s: kept\n%+v\nin full\n%+v", when, got, want)
	}
	return want
}

// randomLines makes actions and calls, new ones and ones of IDs that are there
// already, at times around now.
func randomLines(t *testing.T, r *rand.Rand, d *folder, now time.Time) {
	t.Helper()
	days := map[string][]byte{}
	for range 1 + r.IntN(30) {
		id := fmt.Sprintf("%d", r.IntN(80))
		agent := []string{"a", "b", "c"}[len(id)%2+int(id[len(id)-1]-'0')%2]
		// The same ID has mostly the same time, and now and then another day.
		at := now.Add(-time.Duration(r.IntN(30)) * time.Minute)
		if r.IntN(8) == 0 {
			at = now.Add(-time.Duration(r.IntN(40)) * time.Hour)
		}
		var l line
		switch r.IntN(8) {
		case 0:
			l = line{K: lineEntry, ID: "e" + id, E: &agentlog.Entry{ID: "e" + id, Agent: agent}}
		case 1, 2, 3:
			l = line{K: lineUsage, ID: id, U: &agentlog.Usage{ID: id, Agent: agent,
				Model: []string{"claude-sonnet-4-5", "claude-opus-4-1", "nobody"}[r.IntN(3)],
				Input: r.Int64N(100_000), Output: r.Int64N(100_000), CacheRead: r.Int64N(100_000)}}
		default:
			a := &Action{agentlog.Action{ID: id, Agent: agent, Kind: agentlog.KindCommand,
				Target: fmt.Sprint(r.IntN(1000)), Result: []agentlog.Result{agentlog.ResultOpen, agentlog.ResultDone}[r.IntN(2)]}}
			if r.IntN(3) == 0 {
				a.Look = []look.Mark{{Rule: "x", Why: "y", High: r.IntN(2) == 0}}
			}
			l = line{K: lineAction, ID: id, A: a}
		}
		l.At = at.UnixNano()
		b, err := encode(&l)
		if err != nil {
			t.Fatal(err)
		}
		days[dayName(at)] = append(days[dayName(at)], b...)
	}
	for name, b := range days {
		if err := d.appendLines(name, b); err != nil {
			t.Fatal(err)
		}
	}
}

func TestKeptDayEqualsFullReading(t *testing.T) {
	for seed := range uint64(12) {
		r := rand.New(rand.NewPCG(seed, 1))
		e := newEnv(t, Options{Cache: &SessionCache{}}).on()
		o := e.o
		o.Cache = nil
		full, err := Open(e.dir, o)
		if err != nil {
			t.Fatal(err)
		}
		zone := time.FixedZone("east", []int{0, 2 * 3600, -7 * 3600}[seed%3])
		e.now = time.Date(2026, 3, 10, 20, 0, 0, 0, time.UTC)
		d, err := e.folder(false)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		rowsSeen, marked := 0, 0
		for step := range 120 {
			when := fmt.Sprintf("seed %d step %d", seed, step)
			e.now = e.now.Add(time.Duration(r.IntN(8)) * time.Minute)
			switch k := r.IntN(40); {
			case k == 7: // the clock set back
				e.now = e.now.Add(-time.Duration(8+r.IntN(30)) * time.Minute)
				when += " clock back"
			case k == 0: // a new day
				e.now = e.now.Add(24 * time.Hour)
				when += " new day"
			case k == 1:
				if err := e.Clear(); err != nil {
					t.Fatal(err)
				}
				when += " cleared"
			case k == 2 || k == 3: // a day written anew without some lines, or cut short
				segs, err := d.segments()
				if err != nil {
					t.Fatal(err)
				}
				if len(segs) == 0 {
					continue
				}
				name := segs[r.IntN(len(segs))].name
				b, err := os.ReadFile(filepath.Join(e.dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if k == 2 {
					err = d.replace(name, b[len(b)/3:], nil)
				} else {
					err = os.Truncate(filepath.Join(e.dir, name), int64(len(b)/2))
				}
				if err != nil {
					t.Fatal(err)
				}
				when += " rewritten"
			case k == 4: // a day removed
				segs, err := d.segments()
				if err != nil {
					t.Fatal(err)
				}
				if len(segs) > 0 {
					if err := os.Remove(filepath.Join(e.dir, segs[len(segs)-1].name)); err != nil {
						t.Fatal(err)
					}
				}
				when += " removed"
			case k == 5: // another time zone
				zone = time.FixedZone("west", r.IntN(12)*-3600)
				when += " zone"
			case k == 6 && seed%2 == 0: // a line that cannot be read takes the place of one
				b := fmt.Sprintf(`{"k":"a","at":%d,"id":"%d","a":[}`+"\n", e.now.UnixNano(), r.IntN(80))
				if err := d.appendLines(dayName(e.now), []byte(b)); err != nil {
					t.Fatal(err)
				}
				when += " broken"
			default:
				randomLines(t, r, d, e.now)
			}
			for _, v := range e.sameDay(full, zone, when) {
				rowsSeen++
				marked += v.Marked
			}
		}
		if rowsSeen == 0 || marked == 0 {
			t.Fatalf("seed %d compared nothing: %d rows, %d marked", seed, rowsSeen, marked)
		}
	}
}

// Only what is new is read again, and a cleared log gives nothing of before.
func TestKeptDayReadsOnlyWhatIsNew(t *testing.T) {
	c := &SessionCache{}
	e := newEnv(t, Options{Cache: c}).on()
	d, err := e.folder(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r := rand.New(rand.NewPCG(7, 7))
	randomLines(t, r, d, e.now)
	o := e.o
	o.Cache = nil
	full, err := Open(e.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	e.sameDay(full, time.UTC, "first")
	kept := c.day.v
	randomLines(t, r, d, e.now)
	e.sameDay(full, time.UTC, "appended")
	if c.day.v != kept {
		t.Fatal("an append began anew")
	}
	if err := e.Clear(); err != nil {
		t.Fatal(err)
	}
	if rows := e.sameDay(full, time.UTC, "cleared"); len(rows) != 0 {
		t.Fatal(rows)
	}
}

// A call that left the open list comes back when the clock is set back.
func TestKeptDayWithAClockSetBack(t *testing.T) {
	e := newEnv(t, Options{Cache: &SessionCache{}}).on()
	o := e.o
	o.Cache = nil
	full, err := Open(e.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.folder(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	at := time.Date(2026, 3, 10, 11, 45, 0, 0, time.UTC)
	b, err := encode(&line{K: lineAction, At: at.UnixNano(), ID: "1",
		A: &Action{agentlog.Action{ID: "1", Agent: "a", Result: agentlog.ResultOpen}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.appendLines(dayName(at), b); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		minutes, open int
	}{{5, 1}, {11, 0}, {7, 1}} {
		e.now = at.Add(time.Duration(step.minutes) * time.Minute)
		rows := e.sameDay(full, time.UTC, fmt.Sprint(step))
		if len(rows) != 1 || len(rows[0].Open) != step.open {
			t.Fatalf("%v: %+v", step, rows)
		}
	}
}

// A line that is only half there is left until it is whole, and two that ask at
// once get the answer of one.
func TestKeptDayHalfLineAndTwoReaders(t *testing.T) {
	e := newEnv(t, Options{Cache: &SessionCache{}}).on()
	o := e.o
	o.Cache = nil
	full, err := Open(e.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	d, err := e.folder(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r := rand.New(rand.NewPCG(9, 9))
	randomLines(t, r, d, e.now)
	e.sameDay(full, time.UTC, "first")
	b, err := encode(&line{K: lineAction, At: e.now.UnixNano(), ID: "half",
		A: &Action{agentlog.Action{ID: "half", Agent: "z", Result: agentlog.ResultDone}}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(e.dir, dayName(e.now)), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i, part := range [][]byte{b[:len(b)/2], b[len(b)/2:]} {
		if _, err := f.Write(part); err != nil {
			t.Fatal(err)
		}
		rows := e.sameDay(full, time.UTC, fmt.Sprint("part ", i))
		seen := slices.ContainsFunc(rows, func(a Activity) bool { return a.Agent == "z" })
		if seen != (i == 1) {
			t.Fatalf("part %d: %+v", i, rows)
		}
	}
	for range 20 {
		randomLines(t, r, d, e.now)
		var got [2][]Activity
		var wg sync.WaitGroup
		for i := range got {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got[i], _ = e.Activity(context.Background(), time.UTC)
			}()
		}
		wg.Wait()
		if !reflect.DeepEqual(got[0], got[1]) {
			t.Fatal(got)
		}
		e.sameDay(full, time.UTC, "after two readers")
	}
}
