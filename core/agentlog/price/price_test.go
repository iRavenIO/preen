package price

import (
	"math"
	"testing"

	"github.com/iRavenIO/preen/core/agentlog"
)

func TestKeyStripsDateAndMark(t *testing.T) {
	for id, want := range map[string]string{
		"claude-opus-4-1-20250805": "claude-opus-4-1",
		"claude-opus-4-6[1m]":      "claude-opus-4-6",
		"Claude-Sonnet-5-5":        "claude-sonnet-5-5",
		"claude-haiku-4-5":         "claude-haiku-4-5",
	} {
		if got := key(id); got != want {
			t.Errorf("key(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestCostOfOneCall(t *testing.T) {
	const m = 1_000_000
	got, ok := Cost("claude-sonnet-5-5", agentlog.Usage{Input: m, CacheRead: m, CacheWrite: m, Output: m})
	if !ok || math.Abs(got-14.6) > 1e-9 {
		t.Fatal(got, ok)
	}
}

func TestHaikuLongPromptPriceStartsAbove100K(t *testing.T) {
	for prompt, want := range map[int64]float64{100_000: 0.10, 100_001: 0.50} {
		if p, ok := Of("claude-haiku-5-5", prompt); !ok || p.Input != want {
			t.Error(prompt, p, ok)
		}
	}
	// The whole prompt counts, the cached part too.
	got, _ := Cost("haiku", agentlog.Usage{Input: 1, CacheRead: 100_000})
	if want := (0.50 + 100_000*0.05) / 1e6; math.Abs(got-want) > 1e-12 {
		t.Error(got, want)
	}
}

func TestUnknownModelHasNoCost(t *testing.T) {
	u := agentlog.Usage{Input: 10, Output: 1}
	for _, model := range []string{"gpt-x", "", "claude-opus-9", "claude-opus-5-5-fast", "claude"} {
		if got, ok := Cost(model, u); ok || got != 0 {
			t.Errorf("%q has a price: %v", model, got)
		}
	}
}

func TestAnHourInTheCacheCostsTwiceTheInput(t *testing.T) {
	const m = 1_000_000
	// Half of the write is kept for 5 minutes ($5), half for an hour ($8).
	got, ok := Cost("claude-opus-5-6", agentlog.Usage{CacheWrite: 2 * m, CacheWriteHour: m})
	if !ok || math.Abs(got-13) > 1e-9 {
		t.Fatal(got, ok)
	}
}
