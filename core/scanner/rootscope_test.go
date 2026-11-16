//go:build preentest

package scanner

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
)

const rootEntryYAML = `- id: sys.caches
  module: cleanup
  group: sysg
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [root]
`

// The person's scan reads the home only: a catalogue with an entry of scope
// root and the same names below ~ scans the person's entry and never the root
// one, and the session knows nothing of it.
func TestPersonScanNeverSeesARootEntry(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/a/f"), 10)
	c, err := catalogue.Load(cattest.FS(spec{id: "caches", paths: []string{"~/Library/Caches/*"}}.yaml()+rootEntryYAML), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	s := scan(t, c, time.Time{})
	items := s.Items()
	if len(items) != 1 || items[0].RuleID != "caches" {
		t.Fatalf("items: %+v", items)
	}
	for _, g := range s.Groups() {
		if g.ID == "sysg" || strings.Contains(g.ID, "sys") {
			t.Errorf("the session has the root group %q", g.ID)
		}
	}
}

// Even if an absolute pattern reached the person's scanner, it refuses it
// outright rather than reading it as a path below ~.
func TestPersonScannerRefusesAnAbsolutePattern(t *testing.T) {
	fakeHome(t)
	c, err := catalogue.Load(cattest.FS(rootEntryYAML), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	e := c.RootEntries()[0]
	err = (&run{}).scanPattern(e, e.Paths[0])
	if err == nil || !strings.Contains(err.Error(), "absolute pattern /Library/Caches/*") {
		t.Errorf("scanPattern: %v", err)
	}
}
