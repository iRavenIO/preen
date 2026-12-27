//go:build preentest

package vitals

import "testing"

func TestIfCountersAre64Bit(t *testing.T) {
	got := sampleIfCounters()
	if len(got) != 1 {
		t.Fatalf("want 1 interface (other type skipped, bad length stops the walk), got %+v", got)
	}
	if got[0].In != 5<<30 || got[0].Out != 6<<30 {
		t.Fatalf("counters: %+v", got[0])
	}
	if got[0].In <= 1<<32 || got[0].Out <= 1<<32 {
		t.Fatalf("counters do not exceed 32 bits: %+v", got[0])
	}
}
