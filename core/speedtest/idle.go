//go:build !race

package speedtest

import "time"

// idle is what the fixed piece of work takes on an M1 Pro that does nothing else.
const idle = 4400 * time.Microsecond
