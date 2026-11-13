// Package records keeps the engine's ignore lists and its operations log.
//
// Both live in one folder that the caller chooses. The package knows
// nothing about items or rules: it stores paths and log lines, and never
// repairs a file it cannot read.
package records

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ErrDamaged marks a file that cannot be trusted. Such a file is reported
// and left exactly as it is.
var ErrDamaged = errors.New("records: damaged file")

const (
	ignoreName = "ignore.json"
	logName    = "operations.jsonl"
	version    = 1
)

// State is the outcome of one action on one item.
type State string

const (
	Deleted State = "deleted"
	Trashed State = "trashed"
	Skipped State = "skipped"
	Failed  State = "failed"
)

func (s State) valid() bool {
	switch s {
	case Deleted, Trashed, Skipped, Failed:
		return true
	}
	return false
}

// Record is one line of the operations log.
type Record struct {
	Time      time.Time `json:"time"`
	Session   string    `json:"session"`
	Plan      string    `json:"plan"`
	Item      string    `json:"item"`
	Rule      string    `json:"rule"`
	Path      string    `json:"path"`
	State     State     `json:"state"`
	Reason    string    `json:"reason"`
	Bytes     int64     `json:"bytes"`
	DryRun    bool      `json:"dry_run"`
	TrashedTo string    `json:"trashed_to,omitempty"`
}

// Store reads and writes the records in one folder. It is safe for use
// from several goroutines.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open returns a Store for dir, creating the folder (mode 0700) if needed.
// dir must be absolute.
func Open(dir string) (*Store, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("records: folder %q is not absolute", dir)
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("records: %w", err)
	}
	return &Store{dir: dir}, nil
}

type ignoreFile struct {
	Version int                 `json:"version"`
	Modules map[string][]string `json:"modules"`
}

func (s *Store) ignorePath() string { return filepath.Join(s.dir, ignoreName) }

func (s *Store) damaged(name, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", ErrDamaged, filepath.Join(s.dir, name), fmt.Sprintf(format, args...))
}

// loadIgnore reads the ignore file. A missing file is an empty list.
func (s *Store) loadIgnore() (map[string][]string, error) {
	data, err := os.ReadFile(s.ignorePath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("records: %w", err)
	}
	var f ignoreFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, s.damaged(ignoreName, "%v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, s.damaged(ignoreName, "unexpected data after the JSON object")
	}
	if f.Version != version {
		return nil, s.damaged(ignoreName, "unknown version %d", f.Version)
	}
	if f.Modules == nil {
		f.Modules = map[string][]string{}
	}
	for m, paths := range f.Modules {
		if m == "" {
			return nil, s.damaged(ignoreName, "empty module name")
		}
		for _, p := range paths {
			if !filepath.IsAbs(p) {
				return nil, s.damaged(ignoreName, "path %q is not absolute", p)
			}
		}
	}
	return f.Modules, nil
}

func (s *Store) saveIgnore(modules map[string][]string) error {
	out := make(map[string][]string, len(modules))
	for m, paths := range modules {
		if len(paths) == 0 {
			continue
		}
		sorted := append([]string(nil), paths...)
		sort.Strings(sorted)
		out[m] = sorted
	}
	data, err := json.MarshalIndent(ignoreFile{Version: version, Modules: out}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(s.dir, ignoreName+".tmp-*")
	if err != nil {
		return fmt.Errorf("records: %w", err)
	}
	name := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return fmt.Errorf("records: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return fmt.Errorf("records: %w", err)
	}
	if err := os.Rename(name, s.ignorePath()); err != nil {
		os.Remove(name)
		return fmt.Errorf("records: %w", err)
	}
	return nil
}

func checkModule(module string) error {
	if module == "" {
		return errors.New("records: empty module name")
	}
	return nil
}

func cleanPath(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("records: ignore path %q is not absolute", p)
	}
	return filepath.Clean(p), nil
}

// Ignored returns the ignored paths of one module, sorted.
func (s *Store) Ignored(module string) ([]string, error) {
	if err := checkModule(module); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadIgnore()
	if err != nil {
		return nil, err
	}
	out := append([]string{}, m[module]...)
	sort.Strings(out)
	return out, nil
}

// AllIgnored returns the ignored paths of every module, without
// duplicates, sorted.
func (s *Store) AllIgnored() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadIgnore()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []string{}
	for _, paths := range m {
		for _, p := range paths {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// AddIgnore adds path to the module's list. It reports false, and writes
// nothing, when the path is already there.
func (s *Store) AddIgnore(module, path string) (added bool, err error) {
	if err := checkModule(module); err != nil {
		return false, err
	}
	path, err = cleanPath(path)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadIgnore()
	if err != nil {
		return false, err
	}
	for _, p := range m[module] {
		if p == path {
			return false, nil
		}
	}
	m[module] = append(m[module], path)
	if err := s.saveIgnore(m); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveIgnore removes path from the module's list. It reports false, and
// writes nothing, when the path is not there.
func (s *Store) RemoveIgnore(module, path string) (removed bool, err error) {
	if err := checkModule(module); err != nil {
		return false, err
	}
	path, err = cleanPath(path)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.loadIgnore()
	if err != nil {
		return false, err
	}
	kept := make([]string, 0, len(m[module]))
	for _, p := range m[module] {
		if p != path {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(m[module]) {
		return false, nil
	}
	m[module] = kept
	if err := s.saveIgnore(m); err != nil {
		return false, err
	}
	return true, nil
}

// Append adds one record to the operations log. A zero Time is set to now.
func (s *Store) Append(r Record) error {
	if !r.State.valid() {
		return fmt.Errorf("records: unknown state %q", r.State)
	}
	if r.Path == "" {
		return errors.New("records: empty path")
	}
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("records: %w", err)
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(s.dir, logName), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("records: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		f.Close()
		return fmt.Errorf("records: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("records: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("records: %w", err)
	}
	return nil
}

// ReadLog calls fn for each record, oldest first. A line that cannot be
// read stops the walk with ErrDamaged and the line number. An error from
// fn stops it and is returned as is.
func (s *Store) ReadLog(fn func(Record) error) error {
	f, err := os.Open(filepath.Join(s.dir, logName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("records: %w", err)
	}
	defer f.Close()

	br := bufio.NewReader(f)
	for n := 1; ; n++ {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var r Record
			if jerr := json.Unmarshal(line, &r); jerr != nil {
				return s.damaged(logName, "line %d: %v", n, jerr)
			}
			if !r.State.valid() {
				return s.damaged(logName, "line %d: unknown state %q", n, r.State)
			}
			if err := fn(r); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("records: %w", err)
		}
	}
}
