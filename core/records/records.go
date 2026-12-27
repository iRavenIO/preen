// Package records keeps the engine's ignore lists, search folders, operations
// log and the records a Restore needs.
//
// All live in one folder that the caller chooses. The package knows nothing
// about items or rules: it stores paths and log lines, and never repairs a
// file or a line it cannot read.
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

	"golang.org/x/sys/unix"
)

// ErrDamaged marks a file that cannot be trusted. Such a file is reported
// and left exactly as it is.
var ErrDamaged = errors.New("records: damaged file")

// maxDamagedListed limits the line numbers a DamagedLog keeps.
const maxDamagedListed = 100

// DamagedLog is the error of ReadEntries when lines of the log could not be
// read. Every other line was given to the caller. It is an ErrDamaged.
type DamagedLog struct {
	Path string
	// Lines holds the numbers of the first damaged lines, Count how many
	// there are in all.
	Lines []int
	Count int
	// First says what is wrong with the first of them.
	First string
}

func (d *DamagedLog) Error() string {
	msg := fmt.Sprintf("%v: %s: line %d: %s", ErrDamaged, d.Path, d.Lines[0], d.First)
	if d.Count > 1 {
		msg += fmt.Sprintf(" (and %d more damaged lines)", d.Count-1)
	}
	return msg
}

// Unwrap makes errors.Is(err, ErrDamaged) true.
func (d *DamagedLog) Unwrap() error { return ErrDamaged }

func (d *DamagedLog) add(line int, format string, args ...any) {
	if d.Count == 0 {
		d.First = fmt.Sprintf(format, args...)
	}
	d.Count++
	if len(d.Lines) < maxDamagedListed {
		d.Lines = append(d.Lines, line)
	}
}

const (
	ignoreName = "ignore.json"
	rootsName  = "roots.json"
	logName    = "operations.jsonl"
	version    = 1
)

// State is the outcome of one action on one item.
type State string

const (
	Deleted State = "deleted"
	Trashed State = "trashed"
	Skipped State = "skipped"
	// Quarantined is an item moved to Preen's quarantine (Protection).
	Quarantined State = "quarantined"
	Failed      State = "failed"
	// Asked is written right before an item is deleted, so that an engine
	// that stops during the delete still leaves a trace. The outcome follows
	// as a second line. An asked line with no outcome after it means the item
	// may be partly deleted.
	Asked State = "asked"
)

func (s State) valid() bool {
	switch s {
	case Deleted, Trashed, Skipped, Failed, Asked, Quarantined:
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
	// Action is the plan's action for the item, such as "delete". It is
	// written on asked lines and left out when empty.
	Action string `json:"action,omitempty"`

	// Fields of items removed by an owner's command; omitted for the others.
	// Binary is the resolved path of the tool, Args its argument list, Exit
	// the exit status (-1 when it was signalled), Stderr the end of its
	// stderr and Detail a plain word on why it failed.
	Binary string   `json:"binary,omitempty"`
	Args   []string `json:"args,omitempty"`
	Exit   *int     `json:"exit,omitempty"`
	Stderr string   `json:"stderr,omitempty"`
	Detail string   `json:"detail,omitempty"`

	// By is "administrator" for a line of an item that the root helper moved
	// for the person: the person's engine writes it from what the helper
	// reported. RootLine is the id of the helper's own line in root's log for
	// that move, when the helper gave one. Both are left out for every other
	// line.
	By       string `json:"by,omitempty"`
	RootLine string `json:"root_line,omitempty"`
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

// LogPath is the absolute path of the operations log. The file may not exist
// yet: it is created by the first record.
func (s *Store) LogPath() string { return filepath.Join(s.dir, logName) }

func (s *Store) ignorePath() string { return filepath.Join(s.dir, ignoreName) }

func (s *Store) damaged(name, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", ErrDamaged, filepath.Join(s.dir, name), fmt.Sprintf(format, args...))
}

// loadIgnore reads the ignore file. A missing file is an empty list.
func (s *Store) loadIgnore() (map[string][]string, error) { return s.loadLists(ignoreName, true) }

// loadLists reads one of the per-module list files, which share a format. A
// missing file is an empty list.
//
// With strict set, a path that is not clean is damage too: a search folder
// written as ~/Sites/../Library must not be taken at its word, and an ignored
// path written as /a/b/ would never match an item.
func (s *Store) loadLists(name string, strict bool) (map[string][]string, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, name))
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
		return nil, s.damaged(name, "%v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, s.damaged(name, "unexpected data after the JSON object")
	}
	if f.Version != version {
		return nil, s.damaged(name, "unknown version %d", f.Version)
	}
	if f.Modules == nil {
		f.Modules = map[string][]string{}
	}
	for m, paths := range f.Modules {
		if m == "" {
			return nil, s.damaged(name, "empty module name")
		}
		for _, p := range paths {
			if !filepath.IsAbs(p) {
				return nil, s.damaged(name, "path %q is not absolute", p)
			}
			if strict && filepath.Clean(p) != p {
				return nil, s.damaged(name, "path %q is not clean", p)
			}
		}
	}
	return f.Modules, nil
}

func (s *Store) saveIgnore(modules map[string][]string) error {
	return s.saveLists(ignoreName, modules)
}

// saveLists writes one of the per-module list files through a temporary file
// and a rename, so a reader sees the old file or the new one.
func (s *Store) saveLists(file string, modules map[string][]string) error {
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

	tmp, err := os.CreateTemp(s.dir, file+".tmp-*")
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
	if err := os.Rename(name, filepath.Join(s.dir, file)); err != nil {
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
	unlock, err := s.lockLists()
	if err != nil {
		return false, err
	}
	defer unlock()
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
	unlock, err := s.lockLists()
	if err != nil {
		return false, err
	}
	defer unlock()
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

// lockLists holds the lists for one change, from the read to the rename,
// against other goroutines and other processes. The lock is on the folder
// itself, so that no lock file is left in it.
func (s *Store) lockLists() (func(), error) {
	s.mu.Lock()
	f, err := os.Open(s.dir)
	if err == nil {
		if err = flock(f); err != nil {
			f.Close()
		}
	}
	if err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("records: the lists cannot be locked: %w", err)
	}
	return func() {
		f.Close()
		s.mu.Unlock()
	}, nil
}

// flock takes the exclusive lock of an open file, and waits for it.
func flock(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if err != unix.EINTR {
			return err
		}
	}
}

// kindRun marks the line that closes a run. Item lines have no kind.
const kindRun = "run"

// Run is the line written when a real run ends: the counts and the space it
// freed. A dry run writes none. A free space value that could not be measured
// is left out.
type Run struct {
	Time    time.Time `json:"time"`
	Session string    `json:"session"`
	Plan    string    `json:"plan"`
	Kind    string    `json:"kind"`
	Deleted int       `json:"deleted"`
	Trashed int       `json:"trashed"`
	Skipped int       `json:"skipped"`
	// Quarantined counts the items moved to the quarantine. Left out when zero.
	Quarantined  int   `json:"quarantined,omitempty"`
	Failed       int   `json:"failed"`
	FreedBytes   int64 `json:"freed_bytes"`
	TrashedBytes int64 `json:"trashed_bytes"`
	// Removal is the removal the plan was made for, "trash" or
	// "delete-permanently". It is left out when empty.
	Removal string `json:"removal,omitempty"`
	// Quits and Settings count the apps that were asked to quit and the apps
	// whose permissions and settings were handled in the run. They are left
	// out when zero, so a run without them reads and writes as before.
	Quits      int    `json:"quits,omitempty"`
	Settings   int    `json:"settings,omitempty"`
	FreeBefore *int64 `json:"free_space_before,omitempty"`
	FreeAfter  *int64 `json:"free_space_after,omitempty"`
}

// kindQuit marks the line of one quit of an app.
const kindQuit = "quit"

// QuitState is the outcome of one request to quit an app.
type QuitState string

const (
	// QuitAsked is written before the request is made, so that a request
	// that ends the engine too, or an engine that dies while it waits,
	// still leaves a trace. The outcome follows as a second line.
	QuitAsked        QuitState = "asked"
	QuitDone         QuitState = "quit"
	QuitStillRunning QuitState = "still-running"
	QuitGone         QuitState = "gone"
	QuitRefused      QuitState = "refused"
	QuitFailed       QuitState = "failed"
	// QuitOpened is the line of an app that Preen opened again after a clean
	// quit it. A failed reopen is a QuitFailed line with Via ViaReopen.
	QuitOpened QuitState = "opened"
)

func (s QuitState) valid() bool {
	switch s {
	case QuitAsked, QuitDone, QuitStillRunning, QuitGone, QuitRefused, QuitFailed, QuitOpened:
		return true
	}
	return false
}

// QuitRecord is the line written for one quit of an app: what was asked, of
// which app, and what came of it. Force is set for a Force Quit. PID is the
// app's main process, or 0 when the row had none.
type QuitRecord struct {
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	BundleID string    `json:"bundle_id"`
	PID      int       `json:"pid"`
	Force    bool      `json:"force"`
	State    QuitState `json:"state"`
	Reason   string    `json:"reason"`
	Detail   string    `json:"detail"`
	// Plan and AppKey name the plan and the app of an uninstall that asked
	// for the quit; Via says which flow asked: ViaMemory, ViaUninstall,
	// ViaClean, ViaReopen or ViaUpdate.
	// They are left out when empty, so a quit of the Memory module reads and
	// writes as before.
	Plan   string `json:"plan,omitempty"`
	AppKey string `json:"app_key,omitempty"`
	Via    string `json:"via,omitempty"`
}

// The flows that ask an app to quit.
const (
	ViaMemory    = "memory"
	ViaUninstall = "uninstall"
	// ViaClean marks a quit that a clean asked of the owner of an item.
	ViaClean = "clean"
	// ViaReopen marks the line of an owner that Preen opened again.
	ViaReopen = "reopen"
	// ViaUpdate marks a quit that an update asked of the app it replaces.
	ViaUpdate = "update"
)

// kindFree marks the line of one emptying of the file cache.
const kindFree = "free"

// FreeState is the outcome of one emptying of the file cache.
type FreeState string

const (
	// FreeAsked is written before the command is run, so that an engine that
	// dies while it runs still leaves a trace. The outcome follows as a
	// second line.
	FreeAsked   FreeState = "asked"
	FreeDone    FreeState = "done"
	FreeRefused FreeState = "refused"
	FreeFailed  FreeState = "failed"
)

func (s FreeState) valid() bool {
	switch s {
	case FreeAsked, FreeDone, FreeRefused, FreeFailed:
		return true
	}
	return false
}

// FreeRecord is the line written for one emptying of the file cache. Exit is
// the exit status of the command, or -1 when it did not run or ended by a
// signal. The figures are the free memory and the cached files in bytes, read
// before and after the command; a figure that was not read is nil and left
// out of the line, and lines written without them are still read.
type FreeRecord struct {
	Time         time.Time `json:"time"`
	Kind         string    `json:"kind"`
	State        FreeState `json:"state"`
	Reason       string    `json:"reason"`
	Detail       string    `json:"detail"`
	Exit         int       `json:"exit"`
	FreeBefore   *uint64   `json:"memory_free_before,omitempty"`
	CachedBefore *uint64   `json:"cached_before,omitempty"`
	FreeAfter    *uint64   `json:"memory_free_after,omitempty"`
	CachedAfter  *uint64   `json:"cached_after,omitempty"`
}

// kindRoot marks the line of one action of the root engine.
const kindRoot = "root"

// RootState is the outcome of one action of the root engine.
type RootState string

const (
	// RootAsked is written before the action is done, so that an engine that
	// dies while it works still leaves a trace. The outcome follows as a
	// second line.
	RootAsked   RootState = "asked"
	RootDone    RootState = "done"
	RootRefused RootState = "refused"
	RootFailed  RootState = "failed"
	// RootMoved is written by a move into the person's Trash right after the
	// rename and before the hand-over, with TrashedTo: an engine that dies in
	// between still leaves where the item went. The outcome line follows.
	RootMoved RootState = "moved"
)

func (s RootState) valid() bool {
	switch s {
	case RootAsked, RootDone, RootRefused, RootFailed, RootMoved:
		return true
	}
	return false
}

// RootRecord is the line written for one action of the root engine: which
// action, for which person (a user id), and what came of it. BundleID, Path
// and Label name what the action was asked to do; they are left out when the
// action has none. TrashedTo is the place in the person's Trash that a moved
// item went to; Path is the place it came from.
type RootRecord struct {
	Time      time.Time `json:"time"`
	Kind      string    `json:"kind"`
	Action    string    `json:"action"`
	State     RootState `json:"state"`
	Person    uint32    `json:"person"`
	BundleID  string    `json:"bundle_id,omitempty"`
	Path      string    `json:"path,omitempty"`
	Label     string    `json:"label,omitempty"`
	TrashedTo string    `json:"trashed_to,omitempty"`
	// ID names one move into the Trash: the asked line and the outcome line of
	// a "move" carry the same one, and Restore is asked for it. Of, on a
	// "restore" line, is the ID of the move it puts back. Both are left out for
	// the other actions.
	ID string `json:"id,omitempty"`
	Of string `json:"of,omitempty"`
	// Entries is how many entries a moved folder held, itself included, when
	// the move was recorded; Restorable says whether a Restore can put it back.
	Entries    int  `json:"entries,omitempty"`
	Restorable bool `json:"restorable,omitempty"`
	// Runs lists the forms of launchctl the action ran, in order, with their
	// exit status. It is left out when the action ran none.
	Runs   []StartupRun `json:"runs,omitempty"`
	Reason string       `json:"reason"`
	Detail string       `json:"detail"`
}

// kindStartup marks the line of one action on a startup item.
const kindStartup = "startup"

// StartupState is the outcome of one action on a startup item.
type StartupState string

const (
	// StartupAsked is written before anything is run or moved, so that an
	// engine that dies while it works still leaves a trace. The outcome
	// follows as a second line.
	StartupAsked   StartupState = "asked"
	StartupDone    StartupState = "done"
	StartupFailed  StartupState = "failed"
	StartupRefused StartupState = "refused"
)

func (s StartupState) valid() bool {
	switch s {
	case StartupAsked, StartupDone, StartupFailed, StartupRefused:
		return true
	}
	return false
}

// StartupRun is one form of launchctl that an action ran and the exit status
// it ended with, -1 when it did not run to an end. Form is the argument list
// written as one line: the verb, the domain with the label, or the plist.
type StartupRun struct {
	Form string `json:"form"`
	Exit int    `json:"exit"`
}

// StartupRecord is the line written for one action on a startup item: which
// action, on which item, and what came of it. Label, ItemKind, Scope, Plist
// and App name the item as the list showed it; App and Plist are left out
// when the item has none. Runs lists the forms of launchctl that were run, in
// order. TrashedTo is the place in the person's Trash that a removed plist
// went to. The arguments of the job itself are never written.
type StartupRecord struct {
	Time      time.Time    `json:"time"`
	Kind      string       `json:"kind"`
	Action    string       `json:"action"`
	State     StartupState `json:"state"`
	Label     string       `json:"label"`
	ItemKind  string       `json:"item_kind,omitempty"`
	Scope     string       `json:"scope,omitempty"`
	Plist     string       `json:"plist,omitempty"`
	App       string       `json:"app,omitempty"`
	Runs      []StartupRun `json:"runs,omitempty"`
	TrashedTo string       `json:"trashed_to,omitempty"`
	Reason    string       `json:"reason"`
	Detail    string       `json:"detail"`
	// Plan names the plan of an uninstall that stopped the job; it is left
	// out when empty.
	Plan string `json:"plan,omitempty"`
}

// kindPermission marks the line of one reset of an app's permission.
const kindPermission = "permission"

// PermissionState is the outcome of one reset of a permission.
type PermissionState string

const (
	// PermissionAsked is written before tccutil is run, so that an engine that
	// dies while it runs still leaves a trace. The outcome follows.
	PermissionAsked   PermissionState = "asked"
	PermissionDone    PermissionState = "done"
	PermissionFailed  PermissionState = "failed"
	PermissionRefused PermissionState = "refused"
	PermissionSkipped PermissionState = "skipped"
)

func (s PermissionState) valid() bool {
	switch s {
	case PermissionAsked, PermissionDone, PermissionFailed, PermissionRefused, PermissionSkipped:
		return true
	}
	return false
}

// What a reset was checked against afterwards.
const (
	VerifiedGone       = "gone"
	VerifiedStillThere = "still-there"
	VerifiedUnknown    = "unknown"
)

func verifiedValid(v string) bool {
	switch v {
	case "", VerifiedGone, VerifiedStillThere, VerifiedUnknown:
		return true
	}
	return false
}

// Who ran a reset.
const (
	ViaPerson = "person"
	ViaRoot   = "root"
)

// PermissionRecord is the line written for one reset of one permission of one
// app: the plan or the snapshot it came from, the app and its id, the service
// by Apple's short name, who ran it, the argument list that was run and its
// exit status, and what the read back found. Args and Exit are left out when
// nothing was run; Exit is -1 when the program did not end well.
type PermissionRecord struct {
	Time     time.Time       `json:"time"`
	Kind     string          `json:"kind"`
	Action   string          `json:"action"`
	State    PermissionState `json:"state"`
	Plan     string          `json:"plan,omitempty"`
	Snapshot string          `json:"snapshot,omitempty"`
	App      string          `json:"app"`
	AppKey   string          `json:"app_key,omitempty"`
	BundleID string          `json:"bundle_id"`
	Service  string          `json:"service"`
	Via      string          `json:"via,omitempty"`
	Args     []string        `json:"args,omitempty"`
	Exit     *int            `json:"exit,omitempty"`
	Verified string          `json:"verified,omitempty"`
	Reason   string          `json:"reason"`
	Detail   string          `json:"detail"`
}

// kindMaintenance marks the line of one maintenance task run as the person.
const kindMaintenance = "maintenance"

// MaintenanceRecord is the line written for one run of a maintenance task:
// which task and what came of it (done, failed, refused, unknown or partial).
// An asked line is written before the task runs; one with no line after it
// means the engine stopped while it ran.
type MaintenanceRecord struct {
	Time  time.Time `json:"time"`
	Kind  string    `json:"kind"`
	Task  string    `json:"task"`
	State string    `json:"state"`
}

func (r MaintenanceRecord) check() error {
	if r.Task == "" {
		return errors.New("records: maintenance line without a task")
	}
	switch r.State {
	case "asked", "done", "failed", "refused", "unknown", "partial":
		return nil
	}
	return fmt.Errorf("records: unknown maintenance state %q", r.State)
}

// AppendMaintenance adds the line of one run of a maintenance task. A zero Time
// is set to now.
func (s *Store) AppendMaintenance(r MaintenanceRecord) error {
	if err := r.check(); err != nil {
		return err
	}
	r.Kind = kindMaintenance
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	return s.appendLine(r)
}

// kindUpdate marks the line of one update of another app.
const kindUpdate = "update"

// UpdateRecord is the line written for one update of another app: the app,
// both versions and what came of it.
type UpdateRecord struct {
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	BundleID string    `json:"bundle_id"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	// State is asked (written before the update runs), installed, unchanged
	// or unknown; Reason is a code.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

func (r UpdateRecord) check() error {
	if r.Name == "" {
		return errors.New("records: update line without an app")
	}
	switch r.State {
	case "asked", "installed", "unchanged", "unknown":
		return nil
	}
	return fmt.Errorf("records: unknown update state %q", r.State)
}

// AppendUpdate adds the line of one update. A zero Time is set to now.
func (s *Store) AppendUpdate(r UpdateRecord) error {
	if err := r.check(); err != nil {
		return err
	}
	r.Kind = kindUpdate
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	return s.appendLine(r)
}

// Entry is one line of the log: an item record, a run line when Run is set,
// a quit line when Quit is set, a free line when Free is set, a root line
// when Root is set, a startup line when Startup is set, a permission line
// when Permission is set, a maintenance line when Maintenance is set, or an
// update line when Update is set.
type Entry struct {
	Record     Record
	Run        *Run
	Quit       *QuitRecord
	Free       *FreeRecord
	Root       *RootRecord
	Startup    *StartupRecord
	Permission *PermissionRecord

	Maintenance *MaintenanceRecord
	Update      *UpdateRecord
}

// MarshalJSON writes the line the way it is stored.
func (e Entry) MarshalJSON() ([]byte, error) {
	if e.Run != nil {
		return json.Marshal(e.Run)
	}
	if e.Quit != nil {
		return json.Marshal(e.Quit)
	}
	if e.Free != nil {
		return json.Marshal(e.Free)
	}
	if e.Root != nil {
		return json.Marshal(e.Root)
	}
	if e.Startup != nil {
		return json.Marshal(e.Startup)
	}
	if e.Permission != nil {
		return json.Marshal(e.Permission)
	}
	if e.Maintenance != nil {
		return json.Marshal(e.Maintenance)
	}
	if e.Update != nil {
		return json.Marshal(e.Update)
	}
	return json.Marshal(e.Record)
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
	return s.appendLine(r)
}

// AppendRun adds the closing line of a run. A zero Time is set to now.
func (s *Store) AppendRun(r Run) error {
	if r.Plan == "" {
		return errors.New("records: run without a plan")
	}
	r.Kind = kindRun
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	return s.appendLine(r)
}

// AppendQuit adds the line of one quit. A zero Time is set to now. An unknown
// state or an empty name is refused and nothing is written.
func (s *Store) AppendQuit(q QuitRecord) error {
	if !q.State.valid() {
		return fmt.Errorf("records: unknown quit state %q", q.State)
	}
	if q.Name == "" {
		return errors.New("records: quit without a name")
	}
	q.Kind = kindQuit
	if q.Time.IsZero() {
		q.Time = time.Now().UTC()
	}
	return s.appendLine(q)
}

// AppendFree adds the line of one emptying of the file cache. A zero Time is
// set to now. An unknown state is refused and nothing is written.
func (s *Store) AppendFree(f FreeRecord) error {
	if !f.State.valid() {
		return fmt.Errorf("records: unknown free state %q", f.State)
	}
	f.Kind = kindFree
	if f.Time.IsZero() {
		f.Time = time.Now().UTC()
	}
	return s.appendLine(f)
}

// AppendRoot adds the line of one action of the root engine. A zero Time is
// set to now. An unknown state or an empty action is refused and nothing is
// written.
func (s *Store) AppendRoot(r RootRecord) error {
	if !r.State.valid() {
		return fmt.Errorf("records: unknown root state %q", r.State)
	}
	if r.Action == "" {
		return errors.New("records: root line without an action")
	}
	r.Kind = kindRoot
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	return s.appendLine(r)
}

// AppendStartup adds the line of one action on a startup item. A zero Time is
// set to now. An unknown state, an empty action or an empty label is refused
// and nothing is written.
func (s *Store) AppendStartup(r StartupRecord) error {
	if !r.State.valid() {
		return fmt.Errorf("records: unknown startup state %q", r.State)
	}
	if r.Action == "" {
		return errors.New("records: startup line without an action")
	}
	if r.Label == "" {
		return errors.New("records: startup line without a label")
	}
	r.Kind = kindStartup
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	return s.appendLine(r)
}

// AppendPermission adds the line of one reset of a permission. A zero Time is
// set to now. An unknown state, an empty action, an empty app name, bundle id
// or service, an unknown verified word or an unknown via is refused and
// nothing is written.
func (s *Store) AppendPermission(r PermissionRecord) error {
	if err := r.check(); err != nil {
		return err
	}
	r.Kind = kindPermission
	if r.Time.IsZero() {
		r.Time = time.Now().UTC()
	}
	return s.appendLine(r)
}

func (r PermissionRecord) check() error {
	switch {
	case !r.State.valid():
		return fmt.Errorf("records: unknown permission state %q", r.State)
	case r.Action == "":
		return errors.New("records: permission line without an action")
	case r.App == "" || r.BundleID == "" || r.Service == "":
		return errors.New("records: permission line without an app, a bundle id or a service")
	case !verifiedValid(r.Verified):
		return fmt.Errorf("records: unknown verified word %q", r.Verified)
	case r.Via != "" && r.Via != ViaPerson && r.Via != ViaRoot:
		return fmt.Errorf("records: unknown via %q", r.Via)
	}
	return nil
}

func (s *Store) appendLine(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("records: %w", err)
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(s.dir, logName), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("records: %w", err)
	}
	if err := writeLogLine(f, line); err != nil {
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

// logWrite is the write of a line; a test replaces it to cut a write short.
var logWrite = func(f *os.File, b []byte) (int, error) { return f.Write(b) }

// writeLogLine adds one line to the open log. The file is locked, so that no
// other process writes between the look at its end and the write. A last line
// that was cut is closed first, so that the new line stands alone. A write that
// fails is cut off again.
func writeLogLine(f *os.File, line []byte) error {
	if err := flock(f); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	size := st.Size()
	if st.Mode().IsRegular() && size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := logWrite(f, line); err != nil {
		if st.Mode().IsRegular() {
			if terr := f.Truncate(size); terr != nil {
				return errors.Join(err, terr)
			}
		}
		return err
	}
	return nil
}

// ReadLog calls fn for each item record, oldest first, and passes over every
// other kind of line. Damaged lines and errors are as in ReadEntries.
func (s *Store) ReadLog(fn func(Record) error) error {
	return s.ReadEntries(func(e Entry) error {
		if e.Run != nil || e.Quit != nil || e.Free != nil || e.Root != nil || e.Startup != nil || e.Permission != nil || e.Maintenance != nil || e.Update != nil {
			return nil
		}
		return fn(e.Record)
	})
}

// ReadEntries calls fn for every line of the log, oldest first: item records
// and run, quit, free, root, startup, permission, maintenance and update lines.
// A line that cannot be read is passed over, and the walk ends with a
// *DamagedLog that names it. An error from fn stops the walk and is returned
// as is.
func (s *Store) ReadEntries(fn func(Entry) error) error {
	f, err := os.Open(filepath.Join(s.dir, logName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("records: %w", err)
	}
	defer f.Close()

	br := bufio.NewReader(f)
	damage := &DamagedLog{Path: filepath.Join(s.dir, logName)}
	for n := 1; ; n++ {
		line, err := br.ReadBytes('\n')
		// This runs once for a line; "break parse" passes a damaged one over.
	parse:
		for len(line) > 0 {
			var e Entry
			var probe struct {
				Kind string `json:"kind"`
			}
			if jerr := json.Unmarshal(line, &probe); jerr != nil {
				damage.add(n, "%v", jerr)
				break parse
			}
			switch probe.Kind {
			case "":
				if jerr := json.Unmarshal(line, &e.Record); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if !e.Record.State.valid() {
					damage.add(n, "unknown state %q", e.Record.State)
					break parse
				}
			case kindRun:
				e.Run = new(Run)
				if jerr := json.Unmarshal(line, e.Run); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
			case kindQuit:
				e.Quit = new(QuitRecord)
				if jerr := json.Unmarshal(line, e.Quit); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if !e.Quit.State.valid() {
					damage.add(n, "unknown quit state %q", e.Quit.State)
					break parse
				}
				if e.Quit.Name == "" {
					damage.add(n, "quit without a name")
					break parse
				}
			case kindFree:
				e.Free = new(FreeRecord)
				if jerr := json.Unmarshal(line, e.Free); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if !e.Free.State.valid() {
					damage.add(n, "unknown free state %q", e.Free.State)
					break parse
				}
			case kindRoot:
				e.Root = new(RootRecord)
				if jerr := json.Unmarshal(line, e.Root); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if !e.Root.State.valid() {
					damage.add(n, "unknown root state %q", e.Root.State)
					break parse
				}
				if e.Root.Action == "" {
					damage.add(n, "root line without an action")
					break parse
				}
			case kindStartup:
				e.Startup = new(StartupRecord)
				if jerr := json.Unmarshal(line, e.Startup); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if !e.Startup.State.valid() {
					damage.add(n, "unknown startup state %q", e.Startup.State)
					break parse
				}
				if e.Startup.Action == "" || e.Startup.Label == "" {
					damage.add(n, "startup line without an action or a label")
					break parse
				}
			case kindPermission:
				e.Permission = new(PermissionRecord)
				if jerr := json.Unmarshal(line, e.Permission); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if cerr := e.Permission.check(); cerr != nil {
					damage.add(n, "%v", cerr)
					break parse
				}
			case kindMaintenance:
				e.Maintenance = new(MaintenanceRecord)
				if jerr := json.Unmarshal(line, e.Maintenance); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if cerr := e.Maintenance.check(); cerr != nil {
					damage.add(n, "%v", cerr)
					break parse
				}
			case kindUpdate:
				e.Update = new(UpdateRecord)
				if jerr := json.Unmarshal(line, e.Update); jerr != nil {
					damage.add(n, "%v", jerr)
					break parse
				}
				if cerr := e.Update.check(); cerr != nil {
					damage.add(n, "%v", cerr)
					break parse
				}
			default:
				damage.add(n, "unknown kind %q", probe.Kind)
				break parse
			}
			if err := fn(e); err != nil {
				return err
			}
			break
		}
		if err == io.EOF {
			if damage.Count > 0 {
				return damage
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("records: %w", err)
		}
	}
}
