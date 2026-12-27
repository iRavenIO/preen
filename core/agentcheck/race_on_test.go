//go:build race

package agentcheck

// raceSlowdown scales the time limits of the cost tests: the race detector
// makes the code about 20 times slower.
const raceSlowdown = 20
