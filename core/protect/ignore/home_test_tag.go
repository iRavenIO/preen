//go:build preentest

package ignore

import "sync"

var (
	homeMu   sync.Mutex
	homeSeam string
)

func testHome() string {
	homeMu.Lock()
	defer homeMu.Unlock()
	return homeSeam
}

// SetHomeForTest makes Open use the given home. It exists only in a test build.
func SetHomeForTest(home string) (restore func()) {
	homeMu.Lock()
	prev := homeSeam
	homeSeam = home
	homeMu.Unlock()
	return func() { homeMu.Lock(); homeSeam = prev; homeMu.Unlock() }
}
