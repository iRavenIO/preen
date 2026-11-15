package apps

import "time"

// UnusedMonths is how many calendar months an app must have gone unopened to
// count as unused.
const UnusedMonths = 6

// Unused reports whether an app last opened at lastOpened counts as unused
// at now: its date is known (not the zero time) and is earlier than now minus
// six calendar months, both taken in UTC. A month that is too short for the
// day is clamped to its last day, so 31 August less six months is 28 (or 29)
// February. An app with no date is never judged unused.
func Unused(lastOpened, now time.Time) bool {
	if lastOpened.IsZero() {
		return false
	}
	return lastOpened.UTC().Before(monthsBefore(now.UTC(), UnusedMonths))
}

// monthsBefore returns t less n calendar months, keeping the time of day and
// clamping the day to the length of the month it lands in.
func monthsBefore(t time.Time, n int) time.Time {
	y, m, d := t.Date()
	target := time.Month(int(m) - n)
	// First of the target month, normalised by the time package, then its length.
	first := time.Date(y, target, 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	if d > last {
		d = last
	}
	return time.Date(first.Year(), first.Month(), d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}
