// Package overview sums what the steps of the Overview found into one
// summary: what storage can be freed, what is worth a look, which apps and
// which memory consumers could go, and which startup items are broken.
//
// It is pure. It reads no file, starts no process and does not ask the clock:
// everything comes in through Input. It decides nothing about removal; it
// counts, sorts and names what a later step may offer. Every rule about what
// may be removed stays in the modules and in the plan.
package overview

import (
	"time"

	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/startup"
)

// The four storage modules, in catalogue order. They are the modules the
// Overview's main button cleans.
var StorageModules = []string{"cleanup", "developer", "virtual-machines", "ai-models"}

// Step ids besides the module ids.
const (
	StepMemory  = "memory"
	StepStartup = "startup"
	appsModule  = "applications"
)

// The constants of design sections 5.1 to 5.3. They are sent under Rules, so
// the window and the command line word them from the same values.
const (
	UnusedMonths      = 6
	UnusedMinSize     = int64(50_000_000)
	AppsShown         = 10
	MemoryMinShare    = 0.10
	MemoryHeavyShare  = 0.20
	MemoryShown       = 5
	StartupShown      = 5
	memoryMinPercent  = 10 // MemoryMinShare as a whole percent, for exact integer tests
	memoryHeavyPerOne = 5  // heavy when footprint * 5 > installed
)

// Input is everything Summarize reads.
type Input struct {
	// Items, Groups and Notes are those of the Overview's scan session.
	Items  []scanner.Item
	Groups []scanner.GroupSummary
	Notes  []scanner.RuleNote
	// GroupModules maps a group id to its module. It is needed only for a
	// group that holds no item (for example one that could not be read);
	// otherwise the modules of its items tell.
	GroupModules map[string]string
	// Steps are the step records of the scan, then those of memory and
	// startup, as the engine keeps them.
	Steps []scanner.StepRecord

	Memory     *memory.Snapshot
	MemoryErr  error
	Startup    *startup.Snapshot
	StartupErr error

	// Now is the time of the summary. It is only recorded.
	Now time.Time
	// Protected says whether a bundle id is in the protected-apps catalogue.
	// It may be nil.
	Protected func(id string) bool
}

// Summary is the whole result.
type Summary struct {
	At      time.Time  `json:"at"`
	Rules   Rules      `json:"rules"`
	Steps   []StepOut  `json:"steps"`
	Storage Storage    `json:"storage"`
	Apps    Apps       `json:"apps"`
	Memory  Memory     `json:"memory"`
	Startup StartupOut `json:"startup"`
}

// Rules are the constants the summary was made with.
type Rules struct {
	UnusedMonths     int     `json:"unused_months"`
	UnusedMinSize    int64   `json:"unused_min_size"`
	AppsShown        int     `json:"apps_shown"`
	MemoryMinShare   float64 `json:"memory_min_share"`
	MemoryHeavyShare float64 `json:"memory_heavy_share"`
	MemoryShown      int     `json:"memory_shown"`
	StartupShown     int     `json:"startup_shown"`
}

// DefaultRules returns the constants.
func DefaultRules() Rules {
	return Rules{UnusedMonths: UnusedMonths, UnusedMinSize: UnusedMinSize, AppsShown: AppsShown,
		MemoryMinShare: MemoryMinShare, MemoryHeavyShare: MemoryHeavyShare, MemoryShown: MemoryShown,
		StartupShown: StartupShown}
}

// StepOut is a step as the summary reports it.
type StepOut struct {
	ID      string            `json:"id"`
	State   scanner.StepState `json:"state"`
	Error   string            `json:"error,omitempty"`
	Figures Figures           `json:"figures"`
}

// Summarize makes the summary. It never fails: a part that could not be
// read says so in its own state and error.
func Summarize(in Input) Summary {
	s := Summary{At: in.Now, Rules: DefaultRules()}
	s.Storage = summarizeStorage(in, StorageModules)
	s.Apps = summarizeApps(in)
	s.Memory = summarizeMemory(in)
	s.Startup = summarizeStartup(in)
	s.Steps = stepsOut(in)
	return s
}

// stepRecord finds the record of a step.
func stepRecord(in Input, id string) (scanner.StepRecord, bool) {
	for _, r := range in.Steps {
		if r.ID == id {
			return r, true
		}
	}
	return scanner.StepRecord{}, false
}

// stateOf is the state of a step. A step with no record is done when it has
// what it needs (have) and failed when it has an error instead.
func stateOf(in Input, id string, have bool, err error) scanner.StepState {
	if r, ok := stepRecord(in, id); ok {
		return r.State
	}
	switch {
	case err != nil:
		return scanner.StepFailed
	case have:
		return scanner.StepDone
	}
	return scanner.StepWaiting
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
