//go:build preentest

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/geo"
)

// cityRig is a cityWatch with a stamp and a loader the test sets.
type cityRig struct {
	w     *cityWatch
	stamp string
	next  *geo.Cities
	err   error
	loads int
}

func newCityRig() *cityRig {
	r := &cityRig{stamp: "v1"}
	r.next = &geo.Cities{}
	r.w = &cityWatch{
		stamp: func() string { return r.stamp },
		load: func() (*geo.Cities, error) {
			r.loads++
			if r.err != nil {
				return nil, r.err
			}
			return r.next, nil
		},
	}
	return r
}

// A new city table takes effect at the next Apply: the inputs the firewall
// asks for before each Apply see a changed file, without a restart.
func TestChangedCityDataReloadsBeforeApply(t *testing.T) {
	emptyGeo(t)
	r := newCityRig()
	first := r.next
	in := countryInputs("00000100", r.w)
	if got := in(); got.City == nil {
		t.Fatal("no city table at the first use")
	}
	if tab, _ := r.w.get(); tab != first || r.loads != 1 {
		t.Fatalf("first table %p loads %d", tab, r.loads)
	}
	// The same files: nothing is read again.
	in()
	if r.loads != 1 {
		t.Fatalf("an unchanged file was read again: %d", r.loads)
	}
	// A new file: the next call of the inputs, which comes before an Apply,
	// holds the new table and a new cache of its cities.
	_, oldCache := r.w.get()
	second := &geo.Cities{}
	r.next, r.stamp = second, "v2"
	in()
	tab, cache := r.w.get()
	if tab != second || r.loads != 2 || cache == oldCache || r.w.Problem() != "" {
		t.Fatalf("table %p loads %d problem %q", tab, r.loads, r.w.Problem())
	}
}

// A table that cannot be read is never used, whole or in part: the old table
// stays, the state says so, and the file is not read again until it changes.
func TestFailedCityReloadKeepsOldTable(t *testing.T) {
	r := newCityRig()
	first := r.next
	r.w.get()
	r.err, r.stamp = errors.New("half written"), "v2"
	for i := 0; i < 3; i++ {
		if tab, _ := r.w.get(); tab != first {
			t.Fatalf("round %d: the table is not the old one", i)
		}
	}
	if r.loads != 2 || r.w.Problem() != textCityKept {
		t.Fatalf("loads %d problem %q", r.loads, r.w.Problem())
	}
	// The state's error text carries it.
	dir := t.TempDir()
	s := &firewall.Service{Path: filepath.Join(dir, "firewall.json"), PF: firewall.PF{Dir: filepath.Join(dir, "firewall")},
		InputsProblem: r.w.Problem}
	v, err := s.View()
	if err != nil || v.ApplyError != textCityKept {
		t.Fatalf("view %+v %v", v, err)
	}
	// The file is mended: the new table is used and the text goes.
	fixed := &geo.Cities{}
	r.err, r.next, r.stamp = nil, fixed, "v3"
	if tab, _ := r.w.get(); tab != fixed || r.w.Problem() != "" {
		t.Fatalf("after the mend: %p %q", tab, r.w.Problem())
	}
	// A first table that cannot be read gives no table at all.
	b := newCityRig()
	b.err = errors.New("bad signature")
	if tab, _ := b.w.get(); tab != nil || b.w.Problem() != textCityBad {
		t.Fatalf("first load: %p %q", tab, b.w.Problem())
	}
	// No file at all is not a problem.
	c := newCityRig()
	c.stamp = ""
	if tab, _ := c.w.get(); tab != nil || c.w.Problem() != "" || c.loads != 0 {
		t.Fatalf("no file: %p %q %d", tab, c.w.Problem(), c.loads)
	}
}

// The stamp changes when a file's size or modification time changes.
func TestCityStampFollowsSizeAndTime(t *testing.T) {
	dir := t.TempDir()
	p := datafile.Places{BuiltIn: filepath.Join(dir, "geocity.pdat")}
	if cityStamp(p) != "" {
		t.Fatal("a stamp for a file that is not there")
	}
	if err := os.WriteFile(p.BuiltIn, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := cityStamp(p)
	if err := os.WriteFile(p.BuiltIn, []byte("three"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := cityStamp(p)
	if a == "" || a == b {
		t.Fatalf("size: %q %q", a, b)
	}
	when := time.Now().Add(-time.Hour)
	if err := os.Chtimes(p.BuiltIn, when, when); err != nil {
		t.Fatal(err)
	}
	if c := cityStamp(p); c == b {
		t.Fatal("the stamp ignores the modification time")
	}
}
