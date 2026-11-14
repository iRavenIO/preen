package memory

import "testing"

const gib = 1 << 30

func near(got uint64, wantGiB float64) bool {
	g := float64(got) / gib
	d := g - wantGiB
	return d > -0.005 && d < 0.005
}

// The numbers recorded on the reference Mac (16 GiB, 16384 byte pages) in
// docs/research/part6-memory-behaviour.md, section B1.
func recorded() Raw {
	return Raw{
		PageSize:   16384,
		Installed:  16 * gib,
		Internal:   416968,
		Purgeable:  1211,
		Wired:      213054,
		Compressor: 173453,
		External:   202927 - 1211, // the research lists external plus purgeable
		Free:       7633,
		SwapUsed:   3073_000_000,
		SwapTotal:  4096 << 20,
		Level:      1,
	}
}

func TestStatsFromRecordedNumbers(t *testing.T) {
	s, err := statsFrom(recorded())
	if err != nil {
		t.Fatal(err)
	}
	if s.App != 415757*16384 {
		t.Errorf("app = %d", s.App)
	}
	if s.Wired != 213054*16384 || s.Compressed != 173453*16384 || s.Free != 7633*16384 {
		t.Errorf("wired/compressed/free = %d %d %d", s.Wired, s.Compressed, s.Free)
	}
	if s.Cached != 202927*16384 {
		t.Errorf("cached = %d", s.Cached)
	}
	if s.Used != s.App+s.Wired+s.Compressed {
		t.Errorf("used = %d", s.Used)
	}
	for _, c := range []struct {
		name string
		got  uint64
		want float64
	}{{"app", s.App, 6.34}, {"wired", s.Wired, 3.25}, {"compressed", s.Compressed, 2.65},
		{"used", s.Used, 12.24}, {"cached", s.Cached, 3.10}, {"free", s.Free, 0.12}} {
		if !near(c.got, c.want) {
			t.Errorf("%s = %.3f GiB, want %.2f", c.name, float64(c.got)/gib, c.want)
		}
	}
	if s.Pressure != PressureNormal || s.PageSize != 16384 || s.Installed != 16*gib {
		t.Errorf("pressure/page/installed = %s %d %d", s.Pressure, s.PageSize, s.Installed)
	}
	if s.SwapUsed != 3073_000_000 || s.SwapTotal != 4096<<20 {
		t.Errorf("swap = %d/%d", s.SwapUsed, s.SwapTotal)
	}
}

func TestPressureNames(t *testing.T) {
	for level, want := range map[int]string{1: PressureNormal, 2: PressureWarning, 4: PressureCritical,
		0: PressureUnknown, 3: PressureUnknown, -1: PressureUnknown, 8: PressureUnknown} {
		if got := pressureName(level); got != want {
			t.Errorf("level %d = %q, want %q", level, got, want)
		}
	}
}

func TestStatsRefuseZeroSizes(t *testing.T) {
	r := recorded()
	r.PageSize = 0
	if _, err := statsFrom(r); err == nil {
		t.Error("zero page size accepted")
	}
	r = recorded()
	r.Installed = 0
	if _, err := statsFrom(r); err == nil {
		t.Error("zero installed accepted")
	}
}

func TestStatsPurgeableLargerThanInternal(t *testing.T) {
	r := recorded()
	r.Internal, r.Purgeable = 10, 20
	s, err := statsFrom(r)
	if err != nil {
		t.Fatal(err)
	}
	if s.App != 0 {
		t.Errorf("app = %d, want 0", s.App)
	}
}
