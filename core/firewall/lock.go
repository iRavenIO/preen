package firewall

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// lockFile takes the lock of the rule file at path: an exclusive flock on
// path + ".lock", which it makes (0600) when it is missing. The lock file must
// be a regular file, never a link, and as root owned by root. unlock releases
// the lock and closes the file; the lock file is never removed, so that two
// processes always lock the same file.
func lockFile(path string) (unlock func(), err error) {
	name := path + ".lock"
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("firewall: cannot open the lock of the rule file: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("firewall: cannot read the lock of the rule file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("firewall: the lock of the rule file is not a regular file")
	}
	if isRoot() {
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Uid != 0 {
			f.Close()
			return nil, errors.New("firewall: the lock of the rule file is not owned by root")
		}
	}
	fd := int(f.Fd())
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("firewall: cannot lock the rule file: %w", err)
	}
	return func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		f.Close()
	}, nil
}
