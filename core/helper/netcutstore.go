package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// The cuts are kept in a file beside the monitor's findings, so that they go on
// after a restart of the helper. The file is written and read as that one is.

const (
	cutFileName = "network-cuts.json"
	cutVersion  = 1
	maxCutFile  = 16 << 20
)

// CutStore keeps the file of the cuts.
type CutStore interface {
	// Load gives nil with no error when there is no file.
	Load() ([]byte, error)
	Save([]byte) error
}

type cutFile struct{ s *fileStore }

// OpenCutStore gives the store of the given home.
func OpenCutStore(home string) (CutStore, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" {
		return nil, errors.New("the home folder must be a full path")
	}
	return cutFile{&fileStore{home: home, uid: uint32(os.Geteuid())}}, nil
}

func (f cutFile) Load() ([]byte, error) { return f.s.read(cutFileName, maxCutFile) }

func (f cutFile) Save(b []byte) error {
	if len(b) > maxCutFile {
		return errStoreBig
	}
	return f.s.write(cutFileName, b)
}

type savedCuts struct {
	Version int        `json:"version"`
	Boot    string     `json:"boot"`
	Cuts    []savedCut `json:"cuts"`
}

type savedCut struct {
	UID     uint32      `json:"uid"`
	Agent   string      `json:"agent"`
	Session string      `json:"session"`
	Since   int64       `json:"since"`
	Procs   []savedProc `json:"procs"`
}

type savedProc struct {
	PID    int    `json:"pid"`
	Start  int64  `json:"start"`
	Unique uint64 `json:"unique"`
}

// parseCuts takes a file whole or not at all.
func parseCuts(b []byte) (savedCuts, error) {
	var none, f savedCuts
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil || f.Version != cutVersion || f.Boot == "" {
		return none, errStoreBad
	}
	if _, err := dec.Token(); err != io.EOF {
		return none, errStoreBad
	}
	labels := map[cutKey]bool{}
	total := 0
	ofUser, labelsOfUser := map[uint32]int{}, map[uint32]int{}
	for _, c := range f.Cuts {
		k := cutKey{c.UID, CutLabel{c.Agent, c.Session}}
		total += len(c.Procs)
		ofUser[c.UID] += len(c.Procs)
		labelsOfUser[c.UID]++
		if labels[k] || c.UID == 0 || !k.label.ok() || c.Since < 0 || len(c.Procs) == 0 ||
			len(c.Procs) > maxCutProcsOfLabel || total > maxCutProcsAll ||
			ofUser[c.UID] > maxCutProcsOfUser || labelsOfUser[c.UID] > maxCutLabels {
			return none, errStoreBad
		}
		labels[k] = true
		for _, p := range c.Procs {
			if p.PID <= 1 || p.Start <= 0 || p.Unique == 0 {
				return none, errStoreBad
			}
		}
	}
	return f, nil
}
