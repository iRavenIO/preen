//go:build preentest

package apps

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// The bundles are walked side by side. What the index says must read as if they were walked in turn: each app has its
// own ids, and the reasons stand in the order of the apps, a reason of the folder between them included.
func TestWalksSideBySideKeepTheOrder(t *testing.T) {
	f := newFake(t)
	var want []string
	for i := range 12 {
		name := fmt.Sprintf("App%02d", i)
		p := f.app(f.apps, name+".app", "com.example."+name)
		// The first apps have the most to read, so that they end last.
		for n := range 12 - i {
			f.nested(filepath.Join(p, "Contents", fmt.Sprint("Part", n)), "In.app", fmt.Sprintf("org.inside.%s.n%d", name, n))
		}
		write(t, filepath.Join(p, "Contents", "Bad.app", "Contents", "Info.plist"), "no plist")
		want = append(want, name+".app")
		if i == 5 {
			write(t, filepath.Join(f.apps, "App05b.app"), "a file")
			want = append(want, "App05b.app")
		}
	}
	ix := f.build()
	var got []string
	for _, r := range ix.Incomplete() {
		for _, w := range want {
			if strings.Contains(r, w) {
				got = append(got, w)
			}
		}
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("reasons\n%v\nwant the order\n%v", ix.Incomplete(), want)
	}
	for i := range 12 {
		name := fmt.Sprintf("App%02d", i)
		a := find(t, ix, filepath.Join(f.apps, name+".app"))
		if len(a.NestedIDs) != 12-i || a.Walked == 0 {
			t.Errorf("%s: ids %v, %d folders", name, a.NestedIDs, a.Walked)
		}
		for _, id := range a.NestedIDs {
			if !strings.HasPrefix(id, "org.inside."+name+".") {
				t.Errorf("%s has the id %s of another app", name, id)
			}
		}
	}
}
