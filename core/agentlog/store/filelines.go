package store

// What followed programs did to files, as the monitor told it. The events of
// one program on one path in one minute are one line, so that an install does
// not fill the store. Under the folders of noise only the folder is counted.
// A line is a program line with its own mark, so the keeping time, the size
// limit, Clear and the file rights hold for it as for the others.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
)

const (
	// maxFileLines is the most file lines of one agent's tree and day, and
	// maxFileLinesDay of one day.
	maxFileLines    = 5000
	maxFileLinesDay = 20_000
	// fileIdle is how long a joined line stays in memory after its last event.
	fileIdle = 10 * time.Minute
)

// noiseFolders are the folders whose files are only counted.
var noiseFolders = []string{"node_modules", ".git", ".cache", "Caches", "__pycache__", "build", "dist", "target", ".build", "DerivedData"}

type fileLine struct {
	Program string    `json:"program"`
	Path    string    `json:"at_path"`
	Folder  bool      `json:"counted,omitempty"`
	Ops     []string  `json:"ops"`
	Count   int       `json:"count"`
	First   time.Time `json:"from"`
	Last    time.Time `json:"to"`
}

type fileBook struct {
	line         fileLine
	wrote, heard time.Time
	due          bool
}

// noise gives the first folder of noise on a path, up to and with it.
func noise(path string) (string, bool) {
	parts := strings.Split(path, "/")
	for i, p := range parts[:len(parts)-1] {
		if slices.Contains(noiseFolders, p) {
			return strings.Join(parts[:i+1], "/"), true
		}
	}
	return path, false
}

// putFiles joins what was heard and writes the lines that are new, or changed
// and not written for connEvery. It gives how many the limits left out.
func (b *programBook) putFiles(list []watcher.FileSeen, now, oldest, cleared time.Time,
	add func(day, id string, at time.Time, p *programLine) error) (left int, err error) {
	day := dayName(now)
	for _, f := range list {
		at := f.At.UTC()
		if at.Before(oldest) || at.Before(cleared) || !plainText(f.Program, f.Path) {
			continue
		}
		path, folder := noise(f.Path)
		sum := sha256.Sum256([]byte(f.Program + "\x00" + path + "\x00" + at.Truncate(time.Minute).Format(time.RFC3339)))
		id := markFile + b.nonce + ":" + hex.EncodeToString(sum[:12])
		v := b.files[id]
		if v == nil {
			of := day + " " + f.Root
			if b.filesOf[of] >= maxFileLines || b.filesOf[day] >= maxFileLinesDay {
				left++
				continue
			}
			b.filesOf[of]++
			b.filesOf[day]++
			v = &fileBook{line: fileLine{Program: f.Program, Path: path, Folder: folder, First: at, Last: at}}
			b.files[id] = v
		}
		if !slices.Contains(v.line.Ops, f.Op) {
			v.line.Ops = append(v.line.Ops, f.Op)
		}
		v.line.Count += max(f.Count, 1)
		if at.Before(v.line.First) {
			v.line.First = at
		}
		if at.After(v.line.Last) {
			v.line.Last = at
		}
		v.heard, v.due = now, true
	}
	for id, v := range b.files {
		if v.due && now.Sub(v.wrote) >= connEvery {
			l := v.line
			if err := add(dayName(l.First), id, l.First, &programLine{File: &l}); err != nil {
				return left, err
			}
			v.wrote, v.due = now, false
		}
		if !v.due && now.Sub(v.heard) >= fileIdle {
			delete(b.files, id)
		}
	}
	return left, nil
}

// SeenCreated gives the files that programs of the session were seen to
// create, by path, with the time, and those they were seen to delete. Paths are
// masked as they are stored.
func (s *Store) SeenCreated(ctx context.Context, k SessionKey) (map[string]time.Time, []string, error) {
	d, segs, err := s.reading()
	if d == nil {
		return nil, nil, err
	}
	defer d.Close()
	f, err := s.facts(ctx, d, segs, k.Agent)
	if err != nil || len(f.files) == 0 {
		return nil, nil, err
	}
	got, err := s.Programs(ctx, k, Span{}, nil)
	if err != nil {
		return nil, nil, err
	}
	ours := map[string]bool{}
	for _, p := range got.Programs {
		ours[p.ID] = len(p.Shared) == 0
	}
	out := map[string]time.Time{}
	var deleted []string
	for _, l := range f.files {
		if !l.Folder && ours[l.Program] && slices.Contains(l.Ops, "delete") {
			deleted = append(deleted, l.Path)
		}
		if !l.Folder && ours[l.Program] && slices.Contains(l.Ops, "create") {
			if at, ok := out[l.Path]; !ok || l.First.Before(at) {
				out[l.Path] = l.First
			}
		}
	}
	return out, deleted, nil
}
