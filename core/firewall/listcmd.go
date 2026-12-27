package firewall

// The changes of the lists as the command line makes them: the same checks and
// limits as the Service, on the same files, but pf is never touched. The
// helper sees the saved rule file at its next tick and applies it.

import (
	"errors"
	"fmt"
	"os"
)

func offline(rules, dir string) *Service {
	s := &Service{Path: rules, ListsDir: dir}
	s.loadOwn()
	return s
}

func (s *Service) hasOwn(id string) bool {
	for _, f := range s.own {
		if f.list.ID == id {
			return true
		}
	}
	return false
}

// OwnLists gives the person's own lists in dir and the text of the files it
// skipped, "" when none.
func OwnLists(dir string) ([]UserList, string) {
	s := offline("", dir)
	out := make([]UserList, 0, len(s.own))
	for _, f := range s.own {
		out = append(out, f.list)
	}
	return out, s.ownProblem
}

// CheckNewList says why a new list cannot be added to dir, nil when it can.
func CheckNewList(dir, name, action string, domains []string) error {
	if err := CheckUserListName(name); err != nil {
		return err
	}
	if action != ListBlock && action != ListAllow {
		return refuse("the action of a list is not block or allow")
	}
	if err := checkUserListDomains(domains); err != nil {
		return err
	}
	if len(offline("", dir).own) >= MaxUserLists {
		return refuse(fmt.Sprintf("there are already %d lists", MaxUserLists))
	}
	return nil
}

// AddListFile saves a new own list and gives its id.
func AddListFile(rules, dir, name, action string, domains []string) (string, error) {
	if err := CheckNewList(dir, name, action, domains); err != nil {
		return "", err
	}
	s := offline(rules, dir)
	l := UserList{Name: name, Action: action, Domains: domains, Added: nowUnix()}
	for try := 0; ; try++ {
		if try == 8 {
			return "", fmt.Errorf("%w: no free list id", ErrSave)
		}
		l.ID = newUserListID()
		if _, err := os.Lstat(s.users.listFile(l.ID)); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	// A rule file that cannot be read refuses the list before it is written.
	if _, err := Load(rules); err != nil {
		return "", fmt.Errorf("%w: %v", ErrLoad, err)
	}
	if err := s.users.write(l); err != nil {
		return "", err
	}
	_, err := Edit(rules, func(st State) (State, error) {
		s.loadOwn()
		st.Lists = copyLists(st)
		delete(st.Lists, l.ID)
		s.pruneUserKeys(st.Lists)
		return st, nil
	})
	if err != nil {
		_ = s.users.remove(l.ID)
		return "", err
	}
	return l.ID, nil
}

// RemoveListFile removes one own list: its file and its key in the rule file.
func RemoveListFile(rules, dir, id string) error {
	if !IsUserListID(id) {
		return refuse("only your own lists can be removed")
	}
	s := offline(rules, dir)
	if !s.hasOwn(id) {
		return ErrNoList
	}
	if _, err := Load(rules); err != nil {
		return fmt.Errorf("%w: %w", ErrLoad, err)
	}
	// The rule file first: the list file has no copy.
	var was, had bool
	if _, err := Edit(rules, func(st State) (State, error) {
		s.loadOwn()
		st.Lists = copyLists(st)
		was, had = st.Lists[id]
		delete(st.Lists, id)
		s.pruneUserKeys(st.Lists)
		return st, nil
	}); err != nil {
		return err
	}
	if err := s.users.remove(id); err != nil {
		if had {
			_, _ = Edit(rules, func(st State) (State, error) {
				st.Lists = copyLists(st)
				st.Lists[id] = was
				return st, nil
			})
		}
		return fmt.Errorf("the list could not be removed and is still there: %w", err)
	}
	return nil
}

// CheckListID says why id cannot be turned on or off.
func CheckListID(dir, id string) error {
	if IsUserListID(id) {
		if !offline("", dir).hasOwn(id) {
			return ErrNoList
		}
	} else if !IsBuiltinID(id) {
		return ErrNoList
	}
	return nil
}

// SetListFile turns one list on or off.
func SetListFile(rules, dir, id string, on bool) error {
	if err := CheckListID(dir, id); err != nil {
		return err
	}
	s := offline(rules, dir)
	_, err := Edit(rules, func(st State) (State, error) {
		st.Lists = copyLists(st)
		s.pruneUserKeys(st.Lists)
		st.Lists[id] = on
		return st, nil
	})
	return err
}
