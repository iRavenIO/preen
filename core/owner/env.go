package owner

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

// reservedEnv are the keys the engine sets itself.
var reservedEnv = map[string]bool{"HOME": true, "USER": true, "LOGNAME": true, "TMPDIR": true, "PATH": true, "LANG": true}

// userTempDir returns the per-user temporary folder from the system and
// checks it: a clean absolute folder, owned by the user, mode 0700.
func userTempDir() (string, error) {
	raw, err := systemTempDir()
	if err != nil {
		return "", err
	}
	p := strings.TrimRight(raw, "/")
	if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("owner: the system's temporary folder %q is not a clean absolute path", raw)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return "", fmt.Errorf("owner: the temporary folder cannot be read: %v", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	switch {
	case !fi.IsDir():
		return "", errors.New("owner: the temporary folder is not a folder")
	case !ok || st.Uid != currentUID():
		return "", errors.New("owner: the temporary folder is not owned by the user")
	case fi.Mode().Perm() != 0o700:
		return "", fmt.Errorf("owner: the temporary folder has mode %o, not 700", fi.Mode().Perm())
	}
	return p, nil
}

// Env builds the whole environment of a tool process: HOME, USER, LOGNAME,
// TMPDIR, PATH, LANG and the tool's own fixed keys. Nothing else of the
// engine's environment passes through, TMPDIR included: it comes from the
// system. A tool key that is reserved or changes how programs load is refused.
func Env(t catalogue.Tool) ([]string, error) {
	for k := range t.Env {
		if reservedEnv[k] || strings.HasPrefix(k, "DYLD_") || strings.HasPrefix(k, "LD_") {
			return nil, fmt.Errorf("owner: tool %q: env key %q is not allowed", t.ID, k)
		}
	}
	home, err := paths.Expand("~")
	if err != nil {
		return nil, err
	}
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return nil, errors.New("owner: the user name is unknown")
	}
	tmp, err := userTempDir()
	if err != nil {
		return nil, err
	}
	env := []string{
		"HOME=" + home,
		"USER=" + u.Username,
		"LOGNAME=" + u.Username,
		"TMPDIR=" + tmp,
		"PATH=/usr/bin:/bin",
		"LANG=C",
	}
	keys := make([]string, 0, len(t.Env))
	for k := range t.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+t.Env[k])
	}
	return env, nil
}
