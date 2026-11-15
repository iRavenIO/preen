//go:build preentest

package apps

import (
	"testing"
	"time"
)

func TestUnused(t *testing.T) {
	utc := func(y int, m time.Month, d, h, mi, s int) time.Time {
		return time.Date(y, m, d, h, mi, s, 0, time.UTC)
	}
	now := utc(2026, time.November, 15, 12, 0, 0)
	cutoff := utc(2026, time.May, 15, 12, 0, 0)
	plus3 := time.FixedZone("plus3", 3*3600)
	minus8 := time.FixedZone("minus8", -8*3600)

	cases := []struct {
		name string
		last time.Time
		now  time.Time
		want bool
	}{
		{"exactly six months", cutoff, now, false},
		{"one second before the cutoff", cutoff.Add(-time.Second), now, true},
		{"one second after the cutoff", cutoff.Add(time.Second), now, false},
		{"opened just now", now, now, false},
		{"opened in the future", now.Add(time.Hour), now, false},
		{"zero time is never unused", time.Time{}, now, false},
		{"long ago", utc(2015, time.January, 1, 0, 0, 0), now, true},
		{"31 August to 28 February, one second after", utc(2027, time.February, 28, 0, 0, 1), utc(2027, time.August, 31, 0, 0, 0), false},
		{"31 August to 28 February, exactly", utc(2027, time.February, 28, 0, 0, 0), utc(2027, time.August, 31, 0, 0, 0), false},
		{"31 August to 28 February, one second before", utc(2027, time.February, 27, 23, 59, 59), utc(2027, time.August, 31, 0, 0, 0), true},
		{"31 August to 29 February, leap year", utc(2024, time.February, 28, 23, 59, 59), utc(2024, time.August, 31, 0, 0, 0), true},
		{"31 August to 29 February, leap year, exactly", utc(2024, time.February, 29, 0, 0, 0), utc(2024, time.August, 31, 0, 0, 0), false},
		{"across a year end", utc(2025, time.December, 31, 23, 59, 59), utc(2026, time.June, 30, 0, 0, 0), false},
		{"across a year end, before", utc(2025, time.December, 29, 23, 59, 59), utc(2026, time.June, 30, 0, 0, 0), true},
		// The same instants written in other zones give the same answers.
		{"zone: cutoff in +03:00", cutoff.In(plus3), now.In(minus8), false},
		{"zone: one second before in +03:00", cutoff.Add(-time.Second).In(plus3), now.In(minus8), true},
		{"zone: one second after in -08:00", cutoff.Add(time.Second).In(minus8), now.In(plus3), false},
		{"zone: now late in -08:00 is the next day in UTC", utc(2026, time.May, 15, 3, 0, 0), utc(2026, time.November, 15, 4, 0, 0).In(minus8), true},
	}
	for _, c := range cases {
		if got := Unused(c.last, c.now); got != c.want {
			t.Errorf("%s: Unused(%v, %v) = %v, want %v", c.name, c.last, c.now, got, c.want)
		}
	}
}

func TestMonthsBeforeClamps(t *testing.T) {
	cases := []struct{ from, want time.Time }{
		{time.Date(2027, 8, 31, 5, 6, 7, 8, time.UTC), time.Date(2027, 2, 28, 5, 6, 7, 8, time.UTC)},
		{time.Date(2024, 8, 31, 0, 0, 0, 0, time.UTC), time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC), time.Date(2025, 7, 31, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC), time.Date(2025, 9, 30, 0, 0, 0, 0, time.UTC)},
		{time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC), time.Date(2025, 12, 15, 0, 0, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		if got := monthsBefore(c.from, 6); !got.Equal(c.want) {
			t.Errorf("monthsBefore(%v, 6) = %v, want %v", c.from, got, c.want)
		}
	}
}

func TestOfferedIsOfferableAndNotSystemAndNotLinked(t *testing.T) {
	for _, tc := range []struct {
		a    App
		want bool
	}{
		{App{Offerable: true}, true},
		{App{}, false},
		{App{Offerable: true, System: true}, false},
		{App{Offerable: true, FromLink: true}, false},
	} {
		if got := tc.a.Offered(); got != tc.want {
			t.Errorf("%+v: %v", tc.a, got)
		}
	}
}
