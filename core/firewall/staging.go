package firewall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// StageTimeout is how long a list that comes in parts waits for its next part
// before its staging file is dropped. Tests change it.
var StageTimeout = 60 * time.Second

// stagePrefix starts the name of a staging file in the lists folder. The
// store reads only <u-id>.json, so a staging file never acts as a list.
const stagePrefix = ".staging-"

// errStageGap is the refusal of a part that is not the next one.
var errStageGap = refuse("a part of the list is missing; send the list again from the start")

// listStage is the one list that comes in parts: whose it is, its name and
// action from part 0, the part it waits for, the names so far and the
// staging file that holds them, one per line.
type listStage struct {
	owner        string
	name, action string
	next         int
	count        int
	last         string
	path         string
	f            *os.File
	timer        *time.Timer
}

// AddListPart takes one part of a new own list that is too large for one
// request. Part 0 starts the list (and drops any list still in parts); each
// later part must be the next one, from the same owner, with the same name and
// action. Each part's names are canonical and continue the sorted order
// without repeats, and the whole holds at most MaxUserListNames. The names go
// to a staging file in the lists folder. On the last part the staging file is
// read back and the list is saved as AddList saves it: done is true and the
// view and id are set. A gap, a wrong part or 60 seconds without a part drop
// the staging file.
func (s *Service) AddListPart(ctx context.Context, owner string, part int, last bool, name, action string, domains []string) (v View, id string, done bool, err error) {
	names, done, err := s.takePart(ctx, owner, part, last, name, action, domains)
	if err != nil || !done {
		return View{}, "", false, err
	}
	// The list is saved and loaded into pf without the lock of the parts.
	v, id, err = s.AddList(ctx, name, action, names)
	if err != nil {
		return View{}, "", false, err
	}
	return v, id, true, nil
}

// takePart takes one part under the lock of the parts. done is true after the
// last part, with all names.
func (s *Service) takePart(ctx context.Context, owner string, part int, last bool, name, action string, domains []string) (names []string, done bool, err error) {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	// The connection of a part handled after it closed is gone, and the drop of
	// its stage has run: it makes no new one.
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	st := s.stage
	if part == 0 {
		s.dropStageLocked()
		if err := CheckUserListName(name); err != nil {
			return nil, false, err
		}
		if action != ListBlock && action != ListAllow {
			return nil, false, refuse("the action of a list is not block or allow")
		}
		if st, err = s.newStage(owner, name, action); err != nil {
			return nil, false, err
		}
		s.stage = st
	} else if st == nil || st.owner != owner || st.next != part || st.name != name || st.action != action {
		s.dropStageLocked()
		return nil, false, errStageGap
	}
	if err := st.add(domains); err != nil {
		s.dropStageLocked()
		return nil, false, err
	}
	st.next++
	if !last {
		st.timer.Reset(StageTimeout)
		return nil, false, nil
	}
	names, err = st.readBack()
	s.dropStageLocked()
	if err != nil {
		return nil, false, err
	}
	return names, true, nil
}

// newStage makes the staging file in the lists folder: a new file, never a
// link, open to root only. Staging files a stopped helper left are removed
// first.
func (s *Service) newStage(owner, name, action string) (*listStage, error) {
	if s.ListsDir == "" {
		return nil, refuse("there is no folder for lists")
	}
	path := filepath.Join(s.ListsDir, stagePrefix+NewID())
	if err := ensureFolder(path, 0o700); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSave, err)
	}
	removeStale(s.ListsDir)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSave, err)
	}
	st := &listStage{owner: owner, name: name, action: action, path: path, f: f}
	st.timer = time.AfterFunc(StageTimeout, func() {
		s.stageMu.Lock()
		if s.stage == st {
			s.dropStageLocked()
		}
		s.stageMu.Unlock()
	})
	return st, nil
}

// removeStale removes the staging files in dir. A link of that name is
// removed itself, never followed.
func removeStale(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), stagePrefix) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// add checks one part's names and writes them to the staging file.
func (st *listStage) add(domains []string) error {
	if st.count+len(domains) > MaxUserListNames {
		return refuse(fmt.Sprintf("a list holds at most %d names", MaxUserListNames))
	}
	var b strings.Builder
	for _, d := range domains {
		c, ok := CanonicalName(d)
		if !ok || c != d {
			return refuse("the list holds a name that is not a plain host name")
		}
		if st.count > 0 && d <= st.last {
			return refuse("the names of a list are sorted and each is there once")
		}
		st.last = d
		st.count++
		b.WriteString(d)
		b.WriteByte('\n')
	}
	if _, err := st.f.WriteString(b.String()); err != nil {
		return fmt.Errorf("%w: %v", ErrSave, err)
	}
	return nil
}

// readBack reads the staging file again, without following a link, and
// checks that it holds what was written.
func (st *listStage) readBack() ([]string, error) {
	if err := st.f.Close(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSave, err)
	}
	st.f = nil
	f, err := os.OpenFile(st.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLoad, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: the staging file is not a regular file", ErrLoad)
	}
	limit := int64(st.count) * 255
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLoad, err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: the staging file changed", ErrLoad)
	}
	names := []string{}
	if len(b) > 0 {
		names = strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	}
	if len(names) != st.count {
		return nil, fmt.Errorf("%w: the staging file changed", ErrLoad)
	}
	return names, nil
}

// dropStageLocked closes and removes the staging file, if any. stageMu is
// held.
func (s *Service) dropStageLocked() {
	st := s.stage
	if st == nil {
		return
	}
	s.stage = nil
	if st.timer != nil {
		st.timer.Stop()
	}
	if st.f != nil {
		_ = st.f.Close()
	}
	if err := os.Remove(st.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
}

// DropStage drops the list in parts that owner started, and frees it. A list
// of another owner, or none, is left alone. It is safe from any goroutine.
func (s *Service) DropStage(owner string) {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	if s.stage != nil && s.stage.owner == owner {
		s.dropStageLocked()
	}
}

// staging says whether a list is in parts now (for tests).
func (s *Service) staging() bool {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	return s.stage != nil
}
