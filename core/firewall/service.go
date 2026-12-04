package firewall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// The errors of the service. A rule the store refuses is returned as the
// store's own error, which starts with "firewall: ".
var (
	ErrNoRule = errors.New("firewall: no such rule")
	ErrClosed = errors.New("firewall: the helper is leaving")
	// ErrLoad and ErrSave wrap a failure to read or write the rule file. The
	// wrapped text can hold a path.
	ErrLoad = errors.New("firewall: the rule file could not be read")
	ErrSave = errors.New("firewall: the rule file could not be saved")
)

// Service is the one owner of the rule file and of pf. Every method takes the
// lock, so Apply and Clear never run at the same time.
type Service struct {
	// Path is the rule file; the helper passes
	// "/Library/Application Support/Preen/firewall.json".
	Path string
	PF   PF
	// Inputs is called under the lock before each Generate; nil gives Inputs{}.
	Inputs func() Inputs

	mu     sync.Mutex
	closed bool
	// lastApply is "" or the text of the last failed Apply or Clear of this
	// process: pf is then not what the saved rules say, and every View says so
	// until an Apply or Clear works.
	lastApply string
}

// View is the rules and the state of pf after a call.
type View struct {
	// State is the rule file as loaded or as just saved.
	State  State
	Status []RuleStatus
	Cut    bool
	// Active says that Preen holds an enable reference of pf after the call.
	Active bool
	// ApplyError is "" or the text of the last failed Apply or Clear: of this
	// call, or of an earlier call or the start when nothing has worked since.
	ApplyError string
}

// ListIDs gives the ids of the built-in lists, sorted.
func ListIDs() []string {
	out := make([]string, 0, len(knownLists))
	for id := range knownLists {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (s *Service) inputs() Inputs {
	if s.Inputs == nil {
		return Inputs{}
	}
	return s.Inputs()
}

func (s *Service) load() (State, error) {
	st, err := Load(s.Path)
	if err != nil {
		return State{}, fmt.Errorf("%w: %v", ErrLoad, err)
	}
	return st, nil
}

// View loads the rules and generates the rule set. It runs no program.
func (s *Service) View() (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	st, err := s.load()
	if err != nil {
		return View{}, err
	}
	out := Generate(st, s.inputs())
	v := View{State: st, Status: out.Status, Cut: out.Cut, ApplyError: s.lastApply}
	s.active(&v)
	return v, nil
}

// ensureFolder makes the folder of the rule file when it is missing (0755:
// the files in it are 0600). The folder, or the parent it is made in, passes
// the check of the firewall folder: a real folder, and as root owned by root
// and closed to writes by the group and others.
func ensureFolder(path string) error {
	dir := filepath.Dir(path)
	err := checkFolder(dir)
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := checkFolder(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkFolder(dir)
}

// Add adds a new rule. Its id must be empty: the service gives it one.
func (s *Service) Add(ctx context.Context, r Rule) (View, error) {
	if r.ID != "" {
		return View{}, refuse("a new rule has no id")
	}
	r.ID = NewID()
	return s.change(ctx, func(st State) (State, error) { return st.Add(r) })
}

// Replace puts r in place of the rule with its id; an unknown id is ErrNoRule.
func (s *Service) Replace(ctx context.Context, r Rule) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		found := false
		for _, o := range st.Rules {
			if o.ID == r.ID {
				found = true
				break
			}
		}
		if !found {
			return st, ErrNoRule
		}
		return st.Replace(r)
	})
}

// Remove takes out the rule with this id; an unknown id is ErrNoRule.
func (s *Service) Remove(ctx context.Context, id string) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		out, ok := st.Remove(id)
		if !ok {
			return st, ErrNoRule
		}
		return out, nil
	})
}

// Enable turns the firewall on or off.
func (s *Service) Enable(ctx context.Context, on bool) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		st.Enabled = on
		return st, nil
	})
}

// SetList turns a built-in list on or off. A list the store does not know is
// refused by the store's checks.
func (s *Service) SetList(ctx context.Context, id string, on bool) (View, error) {
	return s.change(ctx, func(st State) (State, error) {
		lists := make(map[string]bool, len(st.Lists)+1)
		for k, v := range st.Lists {
			lists[k] = v
		}
		lists[id] = on
		st.Lists = lists
		return st, nil
	})
}

// change is every changing method: load, make the new state, save it, then
// apply it to pf (or clear pf when the firewall is off). A failure of pf is
// not an error of the call: the saved rules stay and the view says so.
func (s *Service) change(ctx context.Context, edit func(State) (State, error)) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return View{}, ErrClosed
	}
	st, err := s.load()
	if err != nil {
		return View{}, err
	}
	next, err := edit(st)
	if err != nil {
		return View{}, err
	}
	// The store's checks first, so that a refused state is told apart from a
	// file that could not be written.
	next, err = next.checked()
	if err != nil {
		return View{}, err
	}
	if err := ensureFolder(s.Path); err != nil {
		return View{}, fmt.Errorf("%w: %v", ErrSave, err)
	}
	if err := Save(s.Path, next); err != nil {
		return View{}, fmt.Errorf("%w: %v", ErrSave, err)
	}
	out := Generate(next, s.inputs())
	v := View{State: next, Status: out.Status, Cut: out.Cut}
	// Once started, pf is set to its end: a client that goes away does not
	// leave half a rule set.
	run := context.WithoutCancel(ctx)
	if next.Enabled {
		err = s.PF.Apply(run, out)
	} else {
		err = s.PF.Clear(run)
	}
	s.lastApply = ""
	if err != nil {
		s.lastApply = err.Error()
	}
	v.ApplyError = s.lastApply
	s.active(&v)
	return v, nil
}

// active sets v.Active from the token file. An error reading it counts as not
// active and is added to ApplyError.
func (s *Service) active(v *View) {
	ps, err := s.PF.State()
	if err != nil {
		if v.ApplyError != "" {
			v.ApplyError += "; "
		}
		v.ApplyError += err.Error()
		return
	}
	v.Active = ps.Token != ""
}

// Start is called once when the helper starts. When the firewall is on it
// loads the rule set again (pf forgets it at a restart of the Mac). When it is
// off it does nothing at all.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	st, err := s.load()
	if err != nil {
		return err
	}
	if !st.Enabled {
		return nil
	}
	err = s.PF.Apply(context.WithoutCancel(ctx), Generate(st, s.inputs()))
	s.lastApply = ""
	if err != nil {
		s.lastApply = err.Error()
	}
	return err
}

// Close waits for the call that holds the lock; later calls give ErrClosed.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}
