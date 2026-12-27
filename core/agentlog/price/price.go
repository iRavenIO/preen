// Package price holds the list prices of models, to say what calls would cost
// at API prices. A person with a plan does not pay them.
package price

import (
	"strings"

	"github.com/iRavenIO/preen/core/agentlog"
)

// ReadOn is the day the table was read from the maker's price page
// (https://platform.claude.com/docs/en/about-claude/pricing).
const ReadOn = "24 December 2026"

// Price is in US dollars per million tokens. CacheWrite is the write that is
// kept for 5 minutes.
type Price struct {
	Input, CacheWrite, CacheRead, Output float64
}

// hourFactor makes the price of a cache write that is kept for an hour out of
// the price of input. It is the same for every model.
const hourFactor = 2

// table holds Claude models only. A model that is not here has no price.
var table = func() map[string]Price {
	t := map[string]Price{}
	set := func(p Price, ids ...string) {
		for _, id := range ids {
			t[id] = p
		}
	}
	set(Price{8, 10, 0.20, 40}, "claude-fable-5-2", "claude-mythos-5-2")
	set(Price{10, 12.5, 0.25, 50}, "claude-fable-5-1", "claude-mythos-5-1")
	set(Price{10, 12.5, 1, 50}, "claude-fable-5", "claude-mythos-5")
	set(Price{4, 5, 0.20, 20}, "claude-opus-5-6", "claude-opus-5-5")
	set(Price{5, 6.25, 0.50, 25}, "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5")
	set(Price{15, 18.75, 1.50, 75}, "claude-opus-4-1", "claude-opus-4")
	set(Price{2, 2.5, 0.10, 10}, "claude-sonnet-5-6", "claude-sonnet-5-5")
	set(Price{2, 2.5, 0.20, 10}, "claude-sonnet-5")
	set(Price{3, 3.75, 0.30, 15}, "claude-sonnet-4-6", "claude-sonnet-4-5", "claude-sonnet-4")
	set(Price{0.10, 0.125, 0.01, 0.50}, "claude-haiku-5-5")
	set(Price{1, 1.25, 0.10, 5}, "claude-haiku-4-5")
	return t
}()

// Claude Haiku 5.5 costs more for a prompt over 100,000 tokens.
var haikuLong = Price{0.50, 0.625, 0.05, 2.50}

const haikuLongFrom = 100_000

// aliases are Claude Code's short names, as the newest model of each family.
var aliases = map[string]string{
	"fable": "claude-fable-5-2", "mythos": "claude-mythos-5-2", "opus": "claude-opus-5-6",
	"sonnet": "claude-sonnet-5-6", "haiku": "claude-haiku-5-5",
}

// key is the table's name for a model id: lower case, without a context mark
// ("[1m]") and without a date ("-20261001").
func key(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	id, _, _ = strings.Cut(id, "[")
	if i := strings.LastIndexByte(id, '-'); i >= 0 {
		if tail := id[i+1:]; len(tail) == 8 && strings.Trim(tail, "0123456789") == "" {
			id = id[:i]
		}
	}
	return id
}

// Of gives the price of a model for a prompt of that many tokens.
func Of(model string, prompt int64) (Price, bool) {
	id := key(model)
	if full, ok := aliases[id]; ok {
		id = full
	}
	if id == "claude-haiku-5-5" && prompt > haikuLongFrom {
		return haikuLong, true
	}
	p, ok := table[id]
	return p, ok
}

// Cost is what one call would cost in dollars. A model that is not in the table
// has no price: none is guessed, and no similar name stands for it.
func Cost(model string, u agentlog.Usage) (dollars float64, ok bool) {
	p, ok := Of(model, u.Input+u.CacheRead+u.CacheWrite)
	if !ok {
		return 0, false
	}
	hour := min(max(u.CacheWriteHour, 0), u.CacheWrite)
	return (float64(u.Input)*p.Input + float64(u.CacheRead)*p.CacheRead +
		float64(u.CacheWrite-hour)*p.CacheWrite + float64(hour)*p.Input*hourFactor +
		float64(u.Output)*p.Output) / 1_000_000, true
}
