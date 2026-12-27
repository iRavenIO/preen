package firewall

// The last good copy of the rule file: written after each successful save,
// used when the helper starts and the rule file is damaged.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ErrDamaged is a rule file that was read and whose content fails a check: too
// large, not valid, or a state the store refuses. A link, another owner, wrong
// rights or a failed read are not damage.
var ErrDamaged = errors.New("firewall: the rule file is damaged")

// Where the rules came from when the rule file was not taken: the copy or the
// default for a damaged file, "newer" for a file of a newer version, which is
// left as it is.
const (
	RepairedCopy    = "copy"
	RepairedDefault = "default"
	RepairedNewer   = "newer"
)

const (
	copySuffix    = ".good"
	damagedSuffix = ".damaged"
	// unreadSuffix keeps a copy that did not load before one is written over it.
	unreadSuffix = ".good-unread"
	// maxDamaged is how many damaged files are kept: the oldest stay.
	maxDamaged = 3
)

// writeCopyFile writes the copy. A variable so that a test can fill the disk.
var writeCopyFile = writeAtomic

// linkFile is os.Link. A variable so that a test can refuse it.
var linkFile = os.Link

// saveRepaired is Save for a repair. A variable so that a test can fill the disk.
var saveRepaired = Save

// keepCopy writes b, the bytes of a rule file just saved or read, beside it.
// When that fails the older copy is removed: it could say "off" for a firewall
// that was turned on since, and a missing copy only ever turns it on.
func keepCopy(path string, b []byte) {
	if err := writeCopyFile(path+copySuffix, b); err != nil {
		_ = os.Remove(path + copySuffix)
	}
}

// goodCopy reads the copy with the checks of the rule file. False when there
// is none or it fails any of them.
func goodCopy(path string) (State, bool) {
	if existing(path+copySuffix) != nil {
		return State{}, false
	}
	st, err := Load(path + copySuffix)
	return st, err == nil
}

// standIn is what to run on when the rule file is not taken at the start: the
// state, where it came from ("" when the file is sound after all) and, for a
// damaged file, whether it still has to be saved. An error means a file that
// is refused: a link, another owner, wrong rights. Nothing is written here.
func standIn(path string) (State, string, error) {
	st, err := Load(path)
	if err == nil {
		return st, "", nil
	}
	var newer newerError
	isNewer := errors.As(err, &newer)
	if !isNewer && !errors.Is(err, ErrDamaged) {
		return State{}, "", err
	}
	st, ok := goodCopy(path)
	from := RepairedCopy
	if !ok {
		st, from = DefaultState(), RepairedDefault
	}
	if isNewer {
		from = RepairedNewer
		if newer.enabled != nil {
			st.Enabled = *newer.enabled
		}
	}
	return st, from, nil
}

// repair keeps the damaged file under another name and saves st in its place,
// under the store's lock. Nothing is done to a file that is not damaged.
func repair(path string, st State) error {
	unlock, err := lockFile(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSave, err)
	}
	defer unlock()
	// Under the lock: the command line may have saved it since.
	_, serr := os.Lstat(path)
	if missing := errors.Is(serr, os.ErrNotExist); !missing {
		if _, err := Load(path); err == nil || !errors.Is(err, ErrDamaged) {
			return nil
		}
		if err := keepDamaged(path); err != nil {
			return fmt.Errorf("%w: the damaged file cannot be kept: %v", ErrSave, err)
		}
	}
	if err := keepUnread(path); err != nil {
		return err
	}
	if err := saveRepaired(path, st); err != nil {
		return fmt.Errorf("%w: %v", ErrSave, err)
	}
	return nil
}

// keepUnread moves a copy that is there and does not load out of the way of
// the next save.
func keepUnread(path string) error {
	if existing(path+copySuffix) != nil {
		return nil
	}
	if _, ok := goodCopy(path); ok {
		return nil
	}
	if err := os.Rename(path+copySuffix, path+unreadSuffix); err != nil {
		return fmt.Errorf("%w: %v", ErrSave, err)
	}
	return nil
}

// keepDamaged gives the damaged file one more name, at most maxDamaged of
// them; one that already has such a name gets no other.
func keepDamaged(path string) error {
	now, err := os.Lstat(path)
	if err != nil {
		return err
	}
	ents, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	prefix, kept := filepath.Base(path)+damagedSuffix, 0
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		kept++
		if fi, err := e.Info(); err == nil && os.SameFile(fi, now) {
			return nil
		}
	}
	if kept >= maxDamaged {
		return nil
	}
	name := path + damagedSuffix
	for n := 0; ; n++ {
		err = linkFile(path, name)
		if !errors.Is(err, syscall.EEXIST) || n == maxDamaged {
			return err
		}
		name = path + damagedSuffix + "-" + strconv.FormatInt(nowUnix(), 10) + "-" + strconv.Itoa(n)
	}
}
