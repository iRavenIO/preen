//go:build preentest

package serve

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/scanner"
)

// An old library of Photos is an item of the scan and adds no bytes to any
// figure that rises while the scan runs.
func TestAnOldPhotoLibraryAddsNoBytesToTheProgress(t *testing.T) {
	const libBytes = 8 << 20
	for name, req := range map[string]string{
		"overview": `{"type":"scan","request_id":"s","overview":true}`,
		"scan":     `{"type":"scan","request_id":"s","modules":["cleanup"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			home := fakeHome(t)
			var sim *engine.StartupSim
			overviewMac(t, &sim)(home)
			t.Cleanup(scanner.SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState { return make([]procs.OpenState, len(ts)) }))
			lib := filepath.Join(home, "Pictures", "iPhoto Library.migratedphotolibrary")
			put(t, filepath.Join(lib, "Masters", "a.jpg"), strings.Repeat("a", libBytes))
			eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
			if err != nil {
				t.Fatal(err)
			}
			s := newServer(eng, "test", nil, nil)
			s.free = func(string) (int64, int64, error) { return 1000, 2000, nil }
			// Every reading of the clock is late enough for a progress event.
			var tick atomic.Int64
			s.now = func() time.Time { return time.Unix(0, 0).Add(time.Duration(tick.Add(1)) * progressEvery) }
			c := start(t, s)
			c.hello()
			c.send(req)

			var sum, cleanup, top, stepTop float64
			found := false
			for _, e := range c.until("scan_done") {
				switch e.str("type") {
				case "item":
					it := e["item"].(map[string]any)
					n, _ := it["size_on_disk"].(float64)
					if it["path"] == lib {
						found = true
						if n < libBytes {
							t.Errorf("the library has %v bytes", n)
						}
						continue
					}
					sum += n
					if it["module"] == "cleanup" {
						cleanup += n
					}
				case "progress":
					n, _ := e["bytes"].(float64)
					top = max(top, n)
					if e.str("step") == "cleanup" {
						n, _ = e["step_bytes"].(float64)
						stepTop = max(stepTop, n)
					}
				}
			}
			if !found {
				t.Fatal("the library is not an item of the scan")
			}
			if top != sum {
				t.Errorf("progress rose to %v, the items that count have %v", top, sum)
			}
			if req == `{"type":"scan","request_id":"s","overview":true}` && stepTop != cleanup {
				t.Errorf("the step rose to %v, its items that count have %v", stepTop, cleanup)
			}
			if err := c.finish(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
