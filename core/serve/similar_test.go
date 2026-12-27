//go:build preentest

package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/scanner"
)

// The pictures reach the window with their new fields, the options that cannot
// go together are refused, and no plan takes a picture.
func TestSimilarPhotosScanAndRefusals(t *testing.T) {
	home := fakeHome(t)
	filesSetup(t, 100*24*time.Hour)
	raw := filepath.Join(home, "Pictures", "a.dng")
	for _, p := range []string{raw, filepath.Join(home, "Pictures", "a.jpg"), filepath.Join(home, "Pictures", "a.mov")} {
		goldenFile(t, p)
	}
	t.Cleanup(engine.SetFreeForTest(func() (int64, error) { return 1000, nil }))
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	c := start(t, newServer(eng, "test", nil, nil))
	c.send(`{"type":"hello","request_id":"h","protocol":1}`)
	hello := c.until("hello")
	if b, _ := json.Marshal(hello[len(hello)-1]["capabilities"]); !strings.Contains(string(b), `"similar-photos"`) {
		t.Errorf("capabilities %s", b)
	}
	for _, tc := range []struct{ id, req string }{
		{"a", `"modules":["files"],"images":true,"duplicates":true`},
		{"b", `"modules":["cleanup"],"images":true`},
		{"c", `"overview":true,"images":true`},
	} {
		c.send(`{"type":"scan","request_id":"` + tc.id + `",` + tc.req + `}`)
		c.expectError(tc.id, "bad-request")
	}
	c.send(`{"type":"scan","request_id":"2","modules":["files"],"min_size":10000000,"images":true}`)
	var ids []string
	var sess string
	for _, e := range c.until("scan_done") {
		switch e.str("type") {
		case "item":
			b, _ := json.Marshal(e["item"])
			var it itemBody
			if err := json.Unmarshal(b, &it); err != nil {
				t.Fatal(err)
			}
			if it.Group != scanner.GroupSimilarPhotos {
				continue // the film is a large file of its own
			}
			var st unix.Stat_t
			if err := unix.Stat(it.Path, &st); err != nil {
				t.Fatal(err)
			}
			want := scanner.FileID{Device: uint64(uint32(st.Dev)), Inode: st.Ino, Size: st.Size, CtimeNs: st.Ctim.Nano()}
			// The test client reads numbers as floats, so they are compared as such;
			// the command line test compares them exactly.
			if it.FileID == nil || float64(it.FileID.Inode) != float64(want.Inode) || float64(it.FileID.CtimeNs) != float64(want.CtimeNs) ||
				it.FileID.Device != want.Device || it.FileID.Size != want.Size || it.Shot == "" || !it.Live || it.Kind != "image" {
				t.Errorf("item %s", b)
			}
			ids = append(ids, it.ID)
		case "scan_done":
			sess = e.str("session")
		}
	}
	if len(ids) != 2 {
		t.Fatalf("%d pictures", len(ids))
	}
	c.sendJSON(map[string]any{"type": "plan", "request_id": "3", "session": sess, "items": ids,
		"confirmed": map[string]bool{ids[0]: true, ids[1]: true}})
	got := c.until("plan_ready")
	ready := got[len(got)-1]
	accepted, _ := ready["accepted"].([]any)
	rejected, _ := ready["rejected"].([]any)
	if len(accepted) != 0 || len(rejected) != 2 {
		t.Fatalf("accepted %v, rejected %v", accepted, rejected)
	}
	for _, r := range rejected {
		if d, _ := r.(map[string]any)["detail"].(string); !strings.Contains(d, "Compare and choose similar photos in the window.") {
			t.Errorf("detail %q", d)
		}
	}
	if !exists(raw) {
		t.Error("the picture is gone")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// similarFiles makes three pictures that the streams plan.
func similarFiles(t *testing.T, home string) {
	t.Helper()
	filesSetup(t, 100*24*time.Hour)
	for _, n := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		goldenFile(t, filepath.Join(home, "Pictures", n))
	}
}

// The plan of similar photos: the refusals, a dry run that moves nothing, then
// the real run, also with "Delete permanently" chosen, which still moves to the
// Trash. A plan runs once, and a file put back from the Trash is the same file.
func TestGoldenFilesSimilarPlan(t *testing.T) {
	var before unix.Stat_t
	home := runGolden(t, "files/similar", func(home string) {
		similarFiles(t, home)
		if err := unix.Stat(filepath.Join(home, "Pictures", "b.jpg"), &before); err != nil {
			t.Fatal(err)
		}
	})
	if !exists(filepath.Join(home, "Pictures", "a.jpg")) {
		t.Error("the kept picture moved")
	}
	for _, n := range []string{"b.jpg", "c.jpg"} {
		from, at := filepath.Join(home, ".Trash", n), filepath.Join(home, "Pictures", n)
		if exists(at) || !exists(from) {
			t.Fatalf("%s is not in the Trash", n)
		}
		if err := os.Rename(from, at); err != nil {
			t.Fatal(err)
		}
	}
	var after unix.Stat_t
	if err := unix.Stat(filepath.Join(home, "Pictures", "b.jpg"), &after); err != nil || after.Ino != before.Ino || after.Size != before.Size {
		t.Errorf("put back: %v", err)
	}
}
