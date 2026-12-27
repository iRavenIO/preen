package scan

import "testing"

type keyIgnore map[string]bool

func (keyIgnore) Has(string, string) bool  { return false }
func (k keyIgnore) HasKey(key string) bool { return k[key] }

// A finding with no file is kept by its key, and the next scan does not raise it.
func TestAFindingKeptByKeyIsNotRaisedAgain(t *testing.T) {
	x := newFx(t)
	prof := support + "/Firefox/Profiles/abc.default-release"
	x.put(prof+"/extensions.json", firefoxList("bad@example.org", "Bad One", "/anywhere/extensions/bad@example.org.xpi"), 0o644)
	r := x.scan(x.opts(nameRule("bad@example.org")))
	if len(r.Findings) != 1 || !r.Findings[0].NoFile || r.Findings[0].Key == "" {
		t.Fatalf("first scan: %+v", r.Findings)
	}
	key := r.Findings[0].Key
	o := x.opts(nameRule("bad@example.org"))
	o.Ignore = keyIgnore{"another": true}
	if r := x.scan(o); len(r.Findings) != 1 {
		t.Fatalf("another key hid it: %+v", r.Findings)
	}
	o.Ignore = keyIgnore{key: true}
	r = x.scan(o)
	if len(r.Findings) != 0 || r.Ignored != 1 {
		t.Fatalf("kept: %+v ignored %d", r.Findings, r.Ignored)
	}
}
