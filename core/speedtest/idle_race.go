//go:build race

package speedtest

import "time"

// idle is what the fixed piece of work takes on an M1 Pro that does nothing else, with the race detector.
const idle = 15300 * time.Microsecond
