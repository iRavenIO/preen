package firewall

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// MaxRules is the most rules the rule file may hold.
const MaxRules = 2000

// maxFile is the largest rule file Load reads.
const maxFile = 4 << 20

// State is the whole rule file. Lists holds what the person chose for each
// list; a list it does not name is on or off by ListOn.
type State struct {
	Version int             `json:"version"`
	Enabled bool            `json:"enabled"`
	Rules   []Rule          `json:"rules"`
	Lists   map[string]bool `json:"lists"`
}

// isRoot says whether the process runs as root. Tests change it.
var isRoot = func() bool { return os.Geteuid() == 0 }

// Load reads and checks the rule file. A missing file gives an empty state
// and no error. A file that fails any check is an error: the caller decides
// what to do, and it never silently becomes an empty rule list.
func Load(path string) (State, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return State{Version: 1, Rules: []Rule{}, Lists: map[string]bool{}}, nil
		}
		return State{}, fmt.Errorf("firewall: cannot open the rule file: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return State{}, fmt.Errorf("firewall: cannot read the rule file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return State{}, refuse("the rule file is not a regular file")
	}
	if fi.Size() > maxFile {
		return State{}, refuse("the rule file is larger than 4 MiB")
	}
	if isRoot() {
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return State{}, refuse("the rule file is not owned by root or others can write it")
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return State{}, fmt.Errorf("firewall: cannot read the rule file: %w", err)
	}
	if len(b) > maxFile {
		return State{}, refuse("the rule file is larger than 4 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s State
	if err := dec.Decode(&s); err != nil {
		return State{}, fmt.Errorf("firewall: the rule file is not valid: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return State{}, refuse("the rule file has data after its end")
	}
	c, err := s.checked()
	if err != nil {
		return State{}, err
	}
	return c.withoutExpired(nowUnix()), nil
}

// withoutExpired leaves out every timed rule that reached its end time at
// now: such a rule is never enforced, and the next save writes the file
// without it.
func (s State) withoutExpired(now int64) State {
	if !slices.ContainsFunc(s.Rules, func(r Rule) bool { return r.Expired(now) }) {
		return s
	}
	out := s
	out.Rules = make([]Rule, 0, len(s.Rules))
	for _, r := range s.Rules {
		if !r.Expired(now) {
			out.Rules = append(out.Rules, r)
		}
	}
	return out
}

// nextUntil is the earliest end time of a timed rule, 0 when none has one.
func (s State) nextUntil() int64 {
	var at int64
	for _, r := range s.Rules {
		if r.Until > 0 && (at == 0 || r.Until < at) {
			at = r.Until
		}
	}
	return at
}

// checked checks a whole state and gives it in canonical form.
func (s State) checked() (State, error) {
	if s.Version != 1 {
		return State{}, refuse("the rule file version is not 1")
	}
	if len(s.Rules) > MaxRules {
		return State{}, refuse(fmt.Sprintf("there are more than %d rules", MaxRules))
	}
	out := State{Version: 1, Enabled: s.Enabled, Rules: make([]Rule, 0, len(s.Rules)), Lists: map[string]bool{}}
	ids := make(map[string]bool, len(s.Rules))
	for i, r := range s.Rules {
		n, err := r.Normalized()
		if err != nil {
			return State{}, fmt.Errorf("rule %d: %w", i+1, err)
		}
		if ids[n.ID] {
			return State{}, refuse("two rules have the same id")
		}
		ids[n.ID] = true
		out.Rules = append(out.Rules, n)
	}
	if len(s.Lists) > len(catalogue)+MaxUserLists {
		return State{}, refuse("the rule file names more lists than there can be")
	}
	for id, on := range s.Lists {
		if !IsBuiltinID(id) && !IsUserListID(id) {
			return State{}, refuse("the rule file names a list that does not exist")
		}
		out.Lists[id] = on
	}
	return out, nil
}

// Edit changes the rule file under its lock: it makes the folder when it is
// missing, takes the lock, loads the file, runs edit, checks the new state with
// the store's checks and saves it. It returns the saved state. A file that
// cannot be read is ErrLoad and nothing is saved; a refused state is the
// store's own error; a folder, lock or write that fails is ErrSave. The helper
// and the command line both change the file through Edit, so a change of one
// never undoes a change of the other.
func Edit(path string, edit func(State) (State, error)) (State, error) {
	if err := ensureFolder(path, 0o755); err != nil {
		return State{}, fmt.Errorf("%w: %v", ErrSave, err)
	}
	unlock, err := lockFile(path)
	if err != nil {
		return State{}, fmt.Errorf("%w: %v", ErrSave, err)
	}
	defer unlock()
	st, err := Load(path)
	if err != nil {
		return State{}, fmt.Errorf("%w: %v", ErrLoad, err)
	}
	next, err := edit(st)
	if err != nil {
		return State{}, err
	}
	// The store's checks first, so that a refused state is told apart from a
	// file that could not be written.
	next, err = next.checked()
	if err != nil {
		return State{}, err
	}
	if err := Save(path, next); err != nil {
		return State{}, fmt.Errorf("%w: %v", ErrSave, err)
	}
	return next, nil
}

// encode gives the bytes Save writes for a checked state.
func (s State) encode() ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// sum is the SHA-256 of a checked state as Save writes it.
func (s State) sum() [32]byte {
	b, _ := s.encode()
	return sha256.Sum256(b)
}

// Save checks the state and writes it: a new temporary file in the same
// folder (0600), flushed to disk, then renamed over the rule file. It does not
// make the folder.
func Save(path string, s State) error {
	if s.Version == 0 {
		s.Version = 1
	}
	c, err := s.checked()
	if err != nil {
		return err
	}
	b, err := c.encode()
	if err != nil {
		return fmt.Errorf("firewall: %w", err)
	}
	dir := filepath.Dir(path)
	tmp := filepath.Join(dir, "."+filepath.Base(path)+"."+NewID()+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("firewall: cannot write the rule file: %w", err)
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("firewall: cannot write the rule file: %w", err)
	}
	if _, err := f.Write(b); err != nil {
		return fmt.Errorf("firewall: cannot write the rule file: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("firewall: cannot write the rule file: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		done = true
		return fmt.Errorf("firewall: cannot write the rule file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		done = true
		return fmt.Errorf("firewall: cannot write the rule file: %w", err)
	}
	done = true
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

type ruleKey struct {
	action    Action
	kind      Kind
	value     string
	direction Direction
	bundle    string
}

// keyOf gives the key that makes two rules the same, on the canonical form
// when the rule has one.
func keyOf(r Rule) ruleKey {
	if n, err := r.Normalized(); err == nil {
		r = n
	}
	k := ruleKey{r.Action, r.Kind, r.Value, r.Direction, ""}
	if r.App != nil {
		k.bundle = r.App.BundleID
	}
	return k
}

func (s State) copyRules() []Rule {
	return append(make([]Rule, 0, len(s.Rules)+1), s.Rules...)
}

// Add checks a rule and adds it. It refuses a rule with an id already used, a
// rule the same as one already there (action, kind, value, direction and app),
// and a rule past MaxRules.
func (s State) Add(r Rule) (State, error) {
	n, err := r.Normalized()
	if err != nil {
		return s, err
	}
	if len(s.Rules) >= MaxRules {
		return s, refuse(fmt.Sprintf("there are already %d rules", MaxRules))
	}
	k := keyOf(n)
	for _, o := range s.Rules {
		if o.ID == n.ID {
			return s, refuse("a rule with this id already exists")
		}
		if keyOf(o) == k {
			return s, refuse("the same rule already exists")
		}
	}
	out := s
	out.Rules = append(s.copyRules(), n)
	return out, nil
}

// Remove takes out the rule with this id; false when there is none.
func (s State) Remove(id string) (State, bool) {
	for i, o := range s.Rules {
		if o.ID == id {
			out := s
			rules := s.copyRules()
			out.Rules = append(rules[:i], rules[i+1:]...)
			return out, true
		}
	}
	return s, false
}

// Replace puts a changed rule in place of the rule with the same id, which
// must exist. It refuses a change that makes it the same as another rule.
func (s State) Replace(r Rule) (State, error) {
	n, err := r.Normalized()
	if err != nil {
		return s, err
	}
	at := -1
	k := keyOf(n)
	for i, o := range s.Rules {
		if o.ID == n.ID {
			// A timed allow is never edited, and a rule never gets an end
			// time later: the end time is checked only when it is added.
			if o.Timed() || n.Timed() {
				return s, refuse(TextUntilNoEdit)
			}
			at = i
			continue
		}
		if keyOf(o) == k {
			return s, refuse("the same rule already exists")
		}
	}
	if at < 0 {
		return s, refuse("there is no rule with this id")
	}
	out := s
	out.Rules = s.copyRules()
	out.Rules[at] = n
	return out, nil
}
