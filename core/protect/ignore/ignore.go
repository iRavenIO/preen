// Package ignore keeps the protection ignore list: findings the person chose to
// keep. An entry is the SHA-256 of a file and its path; both must match, so a
// changed file or a copy elsewhere is raised again. The list is one JSON file
// at ~/Library/Application Support/Preen/protect-ignore.json, mode 0600,
// written atomically and read with no link followed.
//
// The check of agent files has a second list of the same form, agents-ignore.json
// in the same folder: keeping a file from the malware scan says nothing about the
// instructions in it, so the two are not shared.
package ignore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
)

// Limits of the list file.
const (
	// MaxFileBytes is the largest list file that is read.
	MaxFileBytes = 4 << 20
	// MaxEntries is the most entries a list may hold.
	MaxEntries = 20000
	// MaxPathBytes is the longest path of an entry.
	MaxPathBytes = 4096
	// FileName is the name of the list file.
	FileName = "protect-ignore.json"
	// AgentsFileName is the name of the list of the check of agent files.
	AgentsFileName = "agents-ignore.json"
	dirRel         = "Library/Application Support/Preen"
	version        = 1
)

// Errors. Each message is a plain sentence.
var (
	ErrUnsafe   = errors.New("The ignore list is in an unsafe place (a link, or a folder others can change). Preen did not use it.")
	ErrTooBig   = errors.New("The ignore list file is too large. Preen did not use it.")
	ErrBadList  = errors.New("The ignore list file is damaged. Preen did not use it.")
	ErrBadEntry = errors.New("An ignore entry needs a SHA-256 of 64 lower-case hex digits and a full path.")
	ErrFull     = errors.New("The ignore list is full.")
	// ErrRead marks a Remove that failed while reading the list, before any write.
	ErrRead = errors.New("The ignore list could not be read.")
)

// Entry is one kept finding.
type Entry struct {
	SHA256 string `json:"sha256,omitempty"`
	Path   string `json:"path,omitempty"`
	// Key keeps a finding that has no file or no hash: the rule id and the
	// extension or item id. An entry has either SHA256 and Path, or Key.
	Key string `json:"key,omitempty"`
}

// MaxKeyBytes is the longest key.
const MaxKeyBytes = 1024

type fileForm struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Check says whether an entry is well formed.
func Check(e Entry) error {
	if e.Key != "" {
		if e.SHA256 != "" || e.Path != "" || len(e.Key) > MaxKeyBytes || !utf8.ValidString(e.Key) {
			return ErrBadEntry
		}
		for _, r := range e.Key {
			if r < 0x20 || r == 0x7f {
				return ErrBadEntry
			}
		}
		return nil
	}
	if !shaRE.MatchString(e.SHA256) || e.Path == "" || len(e.Path) > MaxPathBytes ||
		!filepath.IsAbs(e.Path) || filepath.Clean(e.Path) != e.Path || strings.ContainsAny(e.Path, "\x00\n") {
		return ErrBadEntry
	}
	return nil
}

// Store is the list of one home.
type Store struct {
	home string
	name string // the list file: FileName or AgentsFileName
	mu   sync.Mutex
}

// Open gives the list of the current user's home.
func Open() (*Store, error) {
	h := homeFolder()
	if h == "" {
		return nil, errors.New("Preen cannot find your home folder.")
	}
	return &Store{home: h, name: FileName}, nil
}

// OpenAt gives the list of the given home. It is for callers that already
// know the home, such as the engine acting for a person.
func OpenAt(home string) (*Store, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" {
		return nil, errors.New("The home folder must be a full path.")
	}
	return &Store{home: home, name: FileName}, nil
}

// OpenAgents gives the list of the check of agent files of the current user.
func OpenAgents() (*Store, error) { return agents(Open()) }

// OpenAgentsAt is OpenAgents for the given home.
func OpenAgentsAt(home string) (*Store, error) { return agents(OpenAt(home)) }

func agents(s *Store, err error) (*Store, error) {
	if err != nil {
		return nil, err
	}
	s.name = AgentsFileName
	return s, nil
}

// Path is where the list file is.
func (s *Store) Path() string { return filepath.Join(s.home, dirRel, s.name) }

// List returns the entries, sorted. A missing file is an empty list.
func (s *Store) List() ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Matcher is a snapshot of the list for the scan.
type Matcher map[Entry]bool

// Has says whether a file with this SHA-256 at this path was kept.
func (m Matcher) Has(sha256, path string) bool { return m[Entry{SHA256: sha256, Path: path}] }

// HasKey says whether a finding with this key was kept.
func (m Matcher) HasKey(key string) bool { return key != "" && m[Entry{Key: key}] }

// Matcher reads the list once and returns a lookup.
func (s *Store) Matcher() (Matcher, error) {
	es, err := s.List()
	if err != nil {
		return nil, err
	}
	m := make(Matcher, len(es))
	for _, e := range es {
		m[e] = true
	}
	return m, nil
}

// Add puts an entry on the list. Adding twice changes nothing.
func (s *Store) Add(e Entry) error {
	if err := Check(e); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	es, err := s.read()
	if err != nil {
		return err
	}
	for _, x := range es {
		if x == e {
			return nil
		}
	}
	if len(es) >= MaxEntries {
		return ErrFull
	}
	return s.write(append(es, e))
}

// Replace puts an entry on the list and takes off every other entry of the same
// path, in one write. A lookup by path then has one hash to compare with.
func (s *Store) Replace(e Entry) error {
	if err := Check(e); err != nil {
		return err
	}
	if e.Path == "" {
		return ErrBadEntry
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	es, err := s.read()
	if err != nil {
		return err
	}
	out := es[:0:0]
	for _, x := range es {
		if x.Path != e.Path {
			out = append(out, x)
		}
	}
	if len(out) >= MaxEntries {
		return ErrFull
	}
	return s.write(append(out, e))
}

// Remove takes an entry off the list. It says whether it was there.
func (s *Store) Remove(e Entry) (bool, error) {
	if err := Check(e); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	es, err := s.read()
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrRead, err)
	}
	out := es[:0:0]
	for _, x := range es {
		if x != e {
			out = append(out, x)
		}
	}
	if len(out) == len(es) {
		return false, nil
	}
	return true, s.write(out)
}

func sortEntries(es []Entry) {
	sort.Slice(es, func(i, j int) bool {
		if es[i].Path != es[j].Path {
			return es[i].Path < es[j].Path
		}
		if es[i].SHA256 != es[j].SHA256 {
			return es[i].SHA256 < es[j].SHA256
		}
		return es[i].Key < es[j].Key
	})
}

func safeDir(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if (st.Uid != uint32(os.Geteuid()) && st.Uid != 0) || st.Mode&0o022 != 0 {
		return ErrUnsafe
	}
	return nil
}

func openDirAt(dirfd int, name string) (int, error) {
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil && (errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR)) {
		return -1, ErrUnsafe
	}
	return fd, err
}

// walk opens each part of the folder from "/" with no link followed and checks
// each part. With create, missing parts below the home are made, mode 0700.
func (s *Store) walk(create bool) (int, error) {
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	parts := strings.Split(strings.TrimPrefix(filepath.Join(s.home, dirRel), "/"), "/")
	homeParts := len(strings.Split(strings.TrimPrefix(s.home, "/"), "/"))
	for i, name := range parts {
		nfd, err := openDirAt(fd, name)
		if err != nil && create && errors.Is(err, unix.ENOENT) && i >= homeParts {
			if err = unix.Mkdirat(fd, name, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
				unix.Close(fd)
				return -1, err
			}
			nfd, err = openDirAt(fd, name)
		}
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = nfd
		if err := safeDir(fd); err != nil {
			unix.Close(fd)
			return -1, err
		}
	}
	return fd, nil
}

func (s *Store) read() ([]Entry, error) {
	dfd, err := s.walk(false)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		return nil, wrapIO(err)
	}
	defer unix.Close(dfd)
	fd, err := unix.Openat(dfd, s.name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		if errors.Is(err, unix.ELOOP) {
			return nil, ErrUnsafe
		}
		return nil, wrapIO(err)
	}
	f := os.NewFile(uintptr(fd), s.name)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, wrapIO(err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink > 1 || (st.Uid != uint32(os.Geteuid()) && st.Uid != 0) {
		return nil, ErrUnsafe
	}
	if st.Size > MaxFileBytes {
		return nil, ErrTooBig
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, wrapIO(err)
	}
	if len(b) > MaxFileBytes {
		return nil, ErrTooBig
	}
	return parse(b)
}

func wrapIO(err error) error {
	if errors.Is(err, ErrUnsafe) {
		return err
	}
	return fmt.Errorf("The ignore list could not be read: %v", err)
}

func parse(b []byte) ([]Entry, error) {
	var f fileForm
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil || f.Version != version {
		return nil, ErrBadList
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, ErrBadList
	}
	if len(f.Entries) > MaxEntries {
		return nil, ErrBadList
	}
	seen := map[Entry]bool{}
	for _, e := range f.Entries {
		if Check(e) != nil || seen[e] {
			return nil, ErrBadList
		}
		seen[e] = true
	}
	sortEntries(f.Entries)
	return f.Entries, nil
}

// Parse reads the bytes of a list file. It is exported for the fuzz target.
func Parse(b []byte) ([]Entry, error) { return parse(b) }

func (s *Store) write(es []Entry) error {
	sortEntries(es)
	b, err := json.MarshalIndent(fileForm{Version: version, Entries: es}, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if len(b) > MaxFileBytes {
		return ErrFull
	}
	dfd, err := s.walk(true)
	if err != nil {
		return wrapIO(err)
	}
	defer unix.Close(dfd)
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := "." + s.name + ".tmp-" + hex.EncodeToString(rnd[:])
	fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return wrapIO(err)
	}
	f := os.NewFile(uintptr(fd), tmp)
	done := false
	defer func() {
		f.Close()
		if !done {
			_ = unix.Unlinkat(dfd, tmp, 0)
		}
	}()
	if _, err := f.Write(b); err != nil {
		return wrapIO(err)
	}
	if err := unix.Fchmod(fd, 0o600); err != nil {
		return wrapIO(err)
	}
	if err := unix.Fsync(fd); err != nil {
		return wrapIO(err)
	}
	if err := unix.Renameat(dfd, tmp, dfd, s.name); err != nil {
		return wrapIO(err)
	}
	done = true
	return unix.Fsync(dfd)
}

// homeFolder is the home the list belongs to: the person's, or the one a test
// build set.
func homeFolder() string {
	if h := testHome(); h != "" {
		return h
	}
	return paths.Home()
}
