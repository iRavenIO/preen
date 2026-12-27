//go:build preentest

package serve

import (
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/engine"
)

// One case per cause of a refused dup_group and keep.
func TestDupSelectionNamesEachCause(t *testing.T) {
	home := fakeHome(t)
	dupFiles(t, home)
	var reads int
	t.Cleanup(engine.SetFreeForTest(func() (int64, error) {
		reads++
		return int64(reads) * 1000, nil
	}))
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	c := start(t, newServer(eng, "test", nil, nil))
	c.hello()
	c.send(`{"type":"scan","request_id":"2","modules":["files"],"min_size":10000000,"duplicates":true}`)
	var group, keep, other, sess string
	for _, e := range c.until("scan_done") {
		switch e.str("type") {
		case "item":
			it, _ := e["item"].(map[string]any)
			if g, _ := it["dup_group"].(string); g != "" {
				group = g
				if keep == "" {
					keep, _ = it["id"].(string)
				}
			} else {
				other, _ = it["id"].(string)
			}
		case "scan_done":
			sess = e.str("session")
		}
	}
	if group == "" || keep == "" || other == "" || sess == "" {
		t.Fatalf("scan gave group %q keep %q other %q session %q", group, keep, other, sess)
	}
	cases := []struct{ id, extra, want string }{
		{"a", `"dup_group":"nosuchgroup","keep":"` + keep + `"`, "dup_group names no group of copies in this session"},
		{"b", `"dup_group":"` + group + `","keep":"` + other + `"`, "keep is not a copy in that group"},
	}
	for _, tc := range cases {
		c.send(`{"type":"plan","request_id":"` + tc.id + `","session":"` + sess + `",` + tc.extra + `}`)
		if e := c.expectError(tc.id, "bad-request"); e.str("message") != tc.want {
			t.Errorf("%s: message = %q, want %q", tc.id, e.str("message"), tc.want)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
