package overview

import (
	"sort"
	"strings"

	"gitlab.com/koushamad/preen/core/scanner"
)

// Memory is the card of design section 5.2. Every number is an estimate and
// the card words it "about".
type Memory struct {
	State     scanner.StepState `json:"state"`
	Snapshot  string            `json:"snapshot,omitempty"`
	Pressure  string            `json:"pressure,omitempty"`
	Installed uint64            `json:"installed"`
	Used      uint64            `json:"used"`
	Cached    uint64            `json:"cached"`
	SwapUsed  uint64            `json:"swap_used"`
	// Fine is true when the pressure is normal and no swap is used: the card
	// then says "Memory is fine" and titles the list "Biggest apps".
	Fine bool `json:"fine"`
	// Apps are the apps you could quit that hold at least a tenth of memory,
	// largest first, at most MemoryShown. Over counts all that pass, shown or
	// not.
	Apps     []MemoryApp `json:"apps"`
	Over     int         `json:"over"`
	Estimate uint64      `json:"estimate"`
	Unread   int         `json:"unread"`
	Error    string      `json:"error,omitempty"`
}

// MemoryApp is one app of the card.
type MemoryApp struct {
	Row       string  `json:"row"`
	Name      string  `json:"name"`
	BundleID  string  `json:"bundle_id,omitempty"`
	Footprint uint64  `json:"footprint"`
	Share     float64 `json:"share"`
	Heavy     bool    `json:"heavy"`
}

func summarizeMemory(in Input) Memory {
	m := Memory{Apps: []MemoryApp{}}
	m.State = stateOf(in, StepMemory, in.Memory != nil, in.MemoryErr)
	if in.MemoryErr != nil {
		m.Error = in.MemoryErr.Error()
		return m
	}
	if in.Memory == nil {
		return m
	}
	snap := in.Memory
	st := snap.Stats
	m.Snapshot, m.Pressure, m.Installed = snap.ID, st.Pressure, st.Installed
	m.Used, m.Cached, m.SwapUsed, m.Unread = st.Used, st.Cached, st.SwapUsed, snap.Unread
	m.Fine = st.Pressure == "normal" && st.SwapUsed == 0
	if st.Installed == 0 {
		// No usable installed size: nothing can be judged, and nothing is guessed.
		return m
	}
	var over []MemoryApp
	for _, r := range snap.Rows {
		if !r.Quittable {
			continue
		}
		// Whole numbers, so that 10% exactly counts and 9.99% does not.
		if r.Footprint*100 < st.Installed*memoryMinPercent {
			continue
		}
		over = append(over, MemoryApp{Row: r.Key, Name: r.Name, BundleID: r.BundleID, Footprint: r.Footprint,
			Share: float64(r.Footprint) / float64(st.Installed),
			Heavy: r.Footprint*memoryHeavyPerOne > st.Installed})
	}
	sort.SliceStable(over, func(i, j int) bool {
		if over[i].Footprint != over[j].Footprint {
			return over[i].Footprint > over[j].Footprint
		}
		if a, b := strings.ToLower(over[i].Name), strings.ToLower(over[j].Name); a != b {
			return a < b
		}
		return over[i].Row < over[j].Row
	})
	m.Over = len(over)
	if len(over) > MemoryShown {
		over = over[:MemoryShown]
	}
	m.Apps = append(m.Apps, over...)
	for _, a := range m.Apps {
		m.Estimate += a.Footprint
	}
	return m
}
