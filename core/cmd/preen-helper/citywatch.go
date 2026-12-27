package main

import (
	"path/filepath"
	"sync"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/geo"
)

// textCityKept and textCityBad are what the state says when the city table
// could not be read.
const (
	textCityKept = "The city table could not be read, so Preen keeps the one it has."
	textCityBad  = "The city table could not be read."
)

// cityWatch holds the city table of the firewall and loads it again when its
// data file changes, so that a new table takes effect on the next Apply and
// needs no restart of the helper. A file is a change when its size or its
// modification time differs. A table that cannot be read is never used: the
// old one stays, and problem says so until the file changes again.
type cityWatch struct {
	// stamp says which files the table comes from, as text: "" when there is
	// none. load reads the table through the signature checks.
	stamp func() string
	load  func() (*geo.Cities, error)

	mu      sync.Mutex
	started bool
	seen    string
	table   *geo.Cities
	cache   *cityCache
	problem string
}

// newCityWatch watches the city data file of root's places.
func newCityWatch(version string) *cityWatch {
	places := datafile.DefaultPlaces(datafile.GeoCityKind, true)
	return &cityWatch{
		stamp: func() string { return cityStamp(places) },
		load:  func() (*geo.Cities, error) { return loadCities(places, version) },
	}
}

// cityStamp is the size and the modification time of each file the city
// table can come from.
func cityStamp(p datafile.Places) string { return firewall.StatStamp(p.BuiltIn, slotFile(p)) }

func slotFile(p datafile.Places) string {
	if p.Slot == "" {
		return ""
	}
	return filepath.Join(p.Slot, datafile.GeoCityKind+".pdat")
}

// loadCities reads the city table the way the history does: the signature and
// the checks of the data file, then the checks of the table.
func loadCities(p datafile.Places, version string) (*geo.Cities, error) {
	c, _, err := datafile.LoadCities(p, version)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// get gives the table and the cache of its cities, nil when there is no table.
// It looks at the files each time; a change loads the table again before the
// answer.
func (w *cityWatch) get() (*geo.Cities, *cityCache) {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.stamp()
	if !w.started || st != w.seen {
		first := !w.started
		w.started, w.seen = true, st
		switch {
		case st == "" && first:
			w.problem = ""
		case st == "":
			// The file went away. What is held stays.
			w.problem = ""
			if w.table != nil {
				w.problem = textCityKept
			}
		default:
			t, err := w.load()
			switch {
			case err == nil:
				w.table, w.cache, w.problem = t, &cityCache{}, ""
			case w.table != nil:
				w.problem = textCityKept
			default:
				w.problem = textCityBad
			}
		}
	}
	return w.table, w.cache
}

// Problem is the text of a table that could not be read, "" when there is none.
func (w *cityWatch) Problem() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.problem
}
