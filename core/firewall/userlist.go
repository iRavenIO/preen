package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
)

// The limits of a person's own lists.
const (
	// MaxUserLists is the most own lists there can be.
	MaxUserLists = 50
	// MaxUserListNames is the most names one own list holds.
	MaxUserListNames = 100_000
	// MaxUserListName is the most characters of a list's name.
	MaxUserListName = 60
	// maxUserListFile is the largest list file the store reads or writes.
	maxUserListFile = 32 << 20
)

// ErrNoList is the error for a list id that names no list.
var ErrNoList = errors.New("firewall: no such list")

// ErrGeographyNames refuses the names of a geography list: it has none.
var ErrGeographyNames = errors.New("firewall: a geography list has no names to save")

// UserList is one of the person's own lists: its id ("u-" and 12 lower hex),
// its name, its action (block or allow), the time it was added (Unix seconds)
// and its names in canonical form, sorted, each once.
type UserList struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Action  string   `json:"action"`
	Added   int64    `json:"added"`
	Domains []string `json:"domains"`
}

// CanonicalName gives a name in the canonical form of a domain rule.
func CanonicalName(s string) (string, bool) { return canonicalHost(s) }

// CheckUserListName checks the name of a list: 1 to 60 characters, one line,
// no control character.
func CheckUserListName(name string) error {
	if name == "" || utf8.RuneCountInString(name) > MaxUserListName || !cleanText(name) {
		return refuse("the name of a list must be 1 to 60 characters on one line")
	}
	return nil
}

// checkUserListDomains checks the names of a list: at least one, at most
// MaxUserListNames, each in canonical form, sorted, each once.
func checkUserListDomains(domains []string) error {
	if len(domains) == 0 {
		return refuse("the list holds no name")
	}
	if len(domains) > MaxUserListNames {
		return refuse(fmt.Sprintf("the list holds more than %d names", MaxUserListNames))
	}
	for i, d := range domains {
		if c, ok := canonicalHost(d); !ok || c != d {
			return refuse(fmt.Sprintf("name %d of the list is not a valid name in canonical form", i+1))
		}
		if i > 0 && domains[i-1] >= d {
			return refuse(fmt.Sprintf("name %d of the list is not sorted or is given twice", i+1))
		}
	}
	return nil
}

// check checks every field of a list.
func (l UserList) check() error {
	if !IsUserListID(l.ID) {
		return refuse("the list id is not u- and 12 lower-case hex digits")
	}
	if err := CheckUserListName(l.Name); err != nil {
		return err
	}
	if l.Action != ListBlock && l.Action != ListAllow {
		return refuse("the action of a list is not block or allow")
	}
	if l.Added <= 0 {
		return refuse("the list has no time it was added")
	}
	return checkUserListDomains(l.Domains)
}

// userFile is what the store knows of one list file it read, so that a file
// that did not change is not read again.
type userFile struct {
	dev, ino uint64
	size     int64
	mtime    int64
	list     UserList
	set      map[string]struct{}
}

// userStore reads and writes the list files of one folder. It is used under
// the service's lock.
type userStore struct {
	dir   string
	files map[string]*userFile
}

// listFile is the path of a list's file.
func (u *userStore) listFile(id string) string { return filepath.Join(u.dir, id+".json") }

// load reads every list file of the folder and gives the lists, oldest first,
// with the text of each file it skipped. A missing folder holds no list. A
// file that fails a check is skipped as a whole, never half used. The folder
// must pass the check of the firewall folder.
func (u *userStore) load() ([]*userFile, []string) {
	if u.dir == "" {
		return nil, nil
	}
	if err := checkFolder(u.dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			u.files = nil
			return nil, nil
		}
		return nil, []string{"firewall: the lists folder is skipped: " + err.Error()}
	}
	ents, err := os.ReadDir(u.dir)
	if err != nil {
		return nil, []string{"firewall: the lists folder could not be read"}
	}
	var out []*userFile
	var problems []string
	next := map[string]*userFile{}
	for _, e := range ents {
		name := e.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !IsUserListID(id) {
			continue
		}
		f, err := u.read(id)
		if err != nil {
			problems = append(problems, "firewall: the list file "+name+" is skipped: "+strings.TrimPrefix(err.Error(), "firewall: "))
			continue
		}
		next[id] = f
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].list.Added != out[j].list.Added {
			return out[i].list.Added < out[j].list.Added
		}
		return out[i].list.ID < out[j].list.ID
	})
	if len(out) > MaxUserLists {
		for _, f := range out[MaxUserLists:] {
			problems = append(problems, "firewall: the list file "+f.list.ID+".json is skipped: there are more than 50 lists")
			delete(next, f.list.ID)
		}
		out = out[:MaxUserLists]
	}
	u.files = next
	return out, problems
}

// read opens one list file without following a link and checks it as the rule
// file is checked: a regular file, at most 4 MiB, and as root owned by root
// and closed to writes by the group and others. A file whose identity, size
// and time are those of the last read keeps that read.
func (u *userStore) read(id string) (*userFile, error) {
	f, err := os.OpenFile(u.listFile(id), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, refuse("the file cannot be opened")
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, refuse("the file cannot be read")
	}
	if !fi.Mode().IsRegular() {
		return nil, refuse("it is not a regular file")
	}
	if fi.Size() > maxUserListFile {
		return nil, refuse("it is larger than 4 MiB")
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, refuse("the file cannot be read")
	}
	if isRoot() && (st.Uid != 0 || fi.Mode().Perm()&0o022 != 0) {
		return nil, refuse("it is not owned by root or others can write it")
	}
	uf := &userFile{dev: uint64(st.Dev), ino: st.Ino, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	if old := u.files[id]; old != nil && old.dev == uf.dev && old.ino == uf.ino && old.size == uf.size && old.mtime == uf.mtime {
		return old, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxUserListFile+1))
	if err != nil {
		return nil, refuse("the file cannot be read")
	}
	if len(b) > maxUserListFile {
		return nil, refuse("it is larger than 4 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var l UserList
	if err := dec.Decode(&l); err != nil {
		return nil, refuse("it is not a valid list")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, refuse("it has data after its end")
	}
	if err := l.check(); err != nil {
		return nil, err
	}
	if l.ID != id {
		return nil, refuse("its id is not the name of the file")
	}
	uf.list = l
	uf.set = ListSet(l.Domains)
	return uf, nil
}

// encodeUserList gives the bytes of a list file.
func encodeUserList(l UserList) ([]byte, error) {
	b, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	if len(b) > maxUserListFile {
		return nil, refuse("the list is larger than 4 MiB once saved")
	}
	return b, nil
}

// write saves a checked list as a new file: the folder is made when missing
// (0700), the bytes go to a new temporary file (O_EXCL, O_NOFOLLOW, 0600),
// flushed to disk, then renamed over the list's name.
func (u *userStore) write(l UserList) error {
	if err := l.check(); err != nil {
		return err
	}
	b, err := encodeUserList(l)
	if err != nil {
		return err
	}
	path := u.listFile(l.ID)
	if err := ensureFolder(path, 0o700); err != nil {
		return fmt.Errorf("%w: %v", ErrSave, err)
	}
	return writeAtomic(path, b)
}

// writeAtomic writes b to path through a new temporary file in the same
// folder (O_EXCL, O_NOFOLLOW, 0600), flushed, then renamed over path.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	fail := func(err error) error {
		return fmt.Errorf("%w: %s could not be written: %w", ErrSave, filepath.Base(path), err)
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+"."+NewID()+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fail(err)
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := f.Write(b); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		ok = true
		return fail(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		ok = true
		return fail(err)
	}
	ok = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// remove takes out the file of one list. It never follows a link: a link at
// the name is the link removed.
func (u *userStore) remove(id string) error {
	if err := checkFolder(u.dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNoList
		}
		return fmt.Errorf("%w: %v", ErrSave, err)
	}
	if err := os.Remove(u.listFile(id)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNoList
		}
		return fmt.Errorf("%w: the list file could not be removed", ErrSave)
	}
	delete(u.files, id)
	if d, err := os.Open(u.dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// newUserListID gives a new list id: "u-" and 12 lower-case hex digits.
func newUserListID() string { return "u-" + NewID()[:12] }

// pruneUserKeys drops from lists the keys of own lists that have no file, so
// that the rule file never fills with lists that are gone.
func (s *Service) pruneUserKeys(lists map[string]bool) {
	if s.ownProblem != "" {
		// A folder or file that was skipped is not a list that is gone: its
		// choice is kept for when it reads again.
		return
	}
	have := make(map[string]bool, len(s.own))
	for _, f := range s.own {
		have[f.list.ID] = true
	}
	for id := range lists {
		if IsUserListID(id) && !have[id] {
			delete(lists, id)
		}
	}
}

// copyLists gives a copy of a state's choices of lists.
func copyLists(st State) map[string]bool {
	out := make(map[string]bool, len(st.Lists)+1)
	for k, v := range st.Lists {
		out[k] = v
	}
	return out
}

// AddList saves a new own list and gives the view and the list's id. name is
// 1 to 60 characters on one line, action is block or allow, and domains are
// names in canonical form, sorted, each once, at most MaxUserListNames. A
// name that is not in that form is refused, never changed. A new list is on.
func (s *Service) AddList(ctx context.Context, name, action string, domains []string) (View, string, error) {
	l := UserList{Name: name, Action: action, Domains: domains, Added: nowUnix()}
	if err := CheckUserListName(name); err != nil {
		return View{}, "", err
	}
	if action != ListBlock && action != ListAllow {
		return View{}, "", refuse("the action of a list is not block or allow")
	}
	if err := checkUserListDomains(domains); err != nil {
		return View{}, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, "", ErrClosed
	}
	if s.ListsDir == "" {
		return View{}, "", refuse("there is no folder for lists")
	}
	s.loadOwn()
	if len(s.own) >= MaxUserLists {
		return View{}, "", refuse(fmt.Sprintf("there are already %d lists", MaxUserLists))
	}
	for try := 0; ; try++ {
		if try == 8 {
			return View{}, "", fmt.Errorf("%w: no free list id", ErrSave)
		}
		l.ID = newUserListID()
		if _, err := os.Lstat(s.users.listFile(l.ID)); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	if err := s.users.write(l); err != nil {
		return View{}, "", err
	}
	v, err := s.changeLocked(ctx, func(st State) (State, error) {
		st.Lists = copyLists(st)
		delete(st.Lists, l.ID)
		s.pruneUserKeys(st.Lists)
		return st, nil
	})
	if err != nil {
		// The rule file could not be read or saved: the list is taken back,
		// so that it does not act before the person sees it.
		_ = s.users.remove(l.ID)
		s.loadOwn()
		return View{}, "", err
	}
	return v, l.ID, nil
}

// RemoveList removes one own list: its file and its key in the rule file. A
// built-in list is refused; an id with no file is ErrNoList.
func (s *Service) RemoveList(ctx context.Context, id string) (View, error) {
	if !IsUserListID(id) {
		return View{}, refuse("only your own lists can be removed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	// Nothing is removed while the rule file is not taken.
	if _, err := Load(s.Path); err != nil {
		return View{}, fmt.Errorf("%w: %w", ErrLoad, err)
	}
	s.loadOwn()
	found := false
	for _, f := range s.own {
		if f.list.ID == id {
			found = true
		}
	}
	if !found {
		return View{}, ErrNoList
	}
	// The rule file first: the list file has no copy. The list is left out
	// of the rules while its file is still there.
	var was bool
	var had bool
	s.removing = id
	v, err := s.changeLocked(ctx, func(st State) (State, error) {
		st.Lists = copyLists(st)
		was, had = st.Lists[id]
		delete(st.Lists, id)
		s.pruneUserKeys(st.Lists)
		return st, nil
	})
	s.removing = ""
	if err != nil {
		return View{}, err
	}
	if err := s.users.remove(id); err != nil {
		if had {
			s.loadOwn()
			_, _ = s.changeLocked(ctx, func(st State) (State, error) {
				st.Lists = copyLists(st)
				st.Lists[id] = was
				return st, nil
			})
		}
		return View{}, fmt.Errorf("the list could not be removed and is still there: %w", err)
	}
	return v, nil
}

// ListNames gives the names of one list, built-in or own, with what a view
// says of it, for an export. A built-in list without data and an unknown id
// are ErrNoList. For an own list, Name is its name and Version the time it
// was added.
func (s *Service) ListNames(id string) ([]string, ListInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ListInfo{}, ErrClosed
	}
	if _, ok := GeographyList(id); ok {
		return nil, ListInfo{}, ErrGeographyNames
	}
	if IsBuiltinID(id) {
		s.loadLists()
		e := s.lists[id]
		if e == nil {
			return nil, ListInfo{}, ErrNoList
		}
		return append([]string(nil), e.data.Domains...), s.listInfo(false)[id], nil
	}
	if !IsUserListID(id) {
		return nil, ListInfo{}, ErrNoList
	}
	s.loadOwn()
	for _, f := range s.own {
		if f.list.ID == id {
			l := f.list
			return append([]string(nil), l.Domains...), ListInfo{Available: true, Name: l.Name, Domains: len(l.Domains), Version: l.Added}, nil
		}
	}
	return nil, ListInfo{}, ErrNoList
}

// SetCategory turns every list of a category on or off in one change: the
// built-in lists of the catalogue with that category, and for "custom" every
// own list and every rule (on: none is off; off: all are off). A timed allow
// is left as it is: it cannot be turned off.
func (s *Service) SetCategory(ctx context.Context, category string, on bool) (View, error) {
	if !IsCategory(category) {
		return View{}, refuse("the category is not known")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	s.loadOwn()
	return s.changeLocked(ctx, func(st State) (State, error) {
		st.Lists = copyLists(st)
		s.pruneUserKeys(st.Lists)
		for _, l := range catalogue {
			if l.Category == category {
				st.Lists[l.ID] = on
			}
		}
		if category == CategoryCustom {
			for _, f := range s.own {
				st.Lists[f.list.ID] = on
			}
			rules := st.copyRules()
			for i := range rules {
				if rules[i].Timed() {
					continue
				}
				rules[i].Off = !on
			}
			st.Rules = rules
		}
		return st, nil
	})
}

// CategoryOf gives the category of a list id: the catalogue's for a built-in
// list, custom for an own list, "" otherwise.
func CategoryOf(id string) string {
	if l, ok := builtin(id); ok {
		return l.Category
	}
	if IsUserListID(id) {
		return CategoryCustom
	}
	return ""
}
