package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

// launchAgentsFolder is the folder of the person's own launch agents, which
// the general check keeps as a root-protected folder: no item may be the
// folder itself or contain it.
const launchAgentsFolder = "~/Library/LaunchAgents"

// launchAgentName reports whether name is a plain file name that a launch
// agent's plist may have: it ends in ".plist" in lower case exactly, has
// something before the suffix, does not start with a dot, holds no "/", no
// control byte and no byte above 0x7e that is not part of valid UTF-8, and is
// at most 255 bytes. Names of Apple's own jobs are refused: any name with the
// consecutive parts "com" and "apple", in any letter case.
func launchAgentName(name string) bool {
	const suffix = ".plist"
	if len(name) > 255 || !strings.HasSuffix(name, suffix) || len(name) == len(suffix) ||
		strings.HasPrefix(name, ".") || !utf8.ValidString(name) {
		return false
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < 0x20 || c == 0x7f || c == '/' {
			return false
		}
	}
	parts := strings.Split(strings.TrimSuffix(name, suffix), ".")
	for i := 0; i+1 < len(parts); i++ {
		if strings.EqualFold(parts[i], "com") && strings.EqualFold(parts[i+1], "apple") {
			return false
		}
	}
	return true
}

// CheckLaunchAgent decides whether path may be offered as one launch agent
// plist of the person. It is the single allowance of the startup module for
// one shape of path, and for nothing else. Check and CheckResolved are not
// changed.
//
// A path is allowed only when all of these hold:
//   - it is absolute and clean, valid UTF-8, with no byte below 0x20 and no
//     0x7f;
//   - it is exactly <home>/Library/LaunchAgents/<name>, in the written or the
//     resolved spelling of the home, with one component below the folder;
//   - <name> is accepted by launchAgentName;
//   - Library, LaunchAgents and the file exist; the two folders are folders
//     and not links; the file is a regular file, not a link, with a link
//     count of one, on the device of its folder; the folder as written
//     resolves to itself below the resolved home;
//   - the ordinary check allows the path as it is, so every other protection
//     still holds.
//
// The answer is about the moment of the call. The move to the Trash must
// check again through handles.
func CheckLaunchAgent(path string) Verdict {
	if !filepath.IsAbs(path) {
		return refuse(ReasonNotAbsolute, "")
	}
	if !isClean(path) {
		return refuse(ReasonUnresolvable, "")
	}
	if !utf8.ValidString(path) {
		return refuse(ReasonLaunchAgentShape, launchAgentsFolder)
	}
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 || path[i] == 0x7f {
			return refuse(ReasonLaunchAgentShape, launchAgentsFolder)
		}
	}
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	var home, name string
	for _, h := range []string{c.plain, c.resolved} {
		pre := h + "/Library/LaunchAgents/"
		if strings.HasPrefix(path, pre) {
			home, name = h, path[len(pre):]
			break
		}
	}
	if home == "" || strings.Contains(name, "/") || !launchAgentName(name) {
		return refuse(ReasonLaunchAgentShape, launchAgentsFolder)
	}
	steps := []string{home + "/Library", home + "/Library/LaunchAgents", path}
	var folderDev uint64
	for i, p := range steps {
		fi, err := os.Lstat(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				return refuse(ReasonGone, launchAgentsFolder)
			}
			return refuse(ReasonUnresolvable, launchAgentsFolder)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return refuse(ReasonUnresolvable, launchAgentsFolder)
		}
		info := stepInfo{
			isLink:    fi.Mode()&fs.ModeSymlink != 0,
			isDir:     fi.IsDir(),
			isRegular: fi.Mode().IsRegular(),
			nlink:     uint64(st.Nlink),
			dev:       uint64(st.Dev),
		}
		if r := launchAgentStep(i == 2, info, folderDev); r != ReasonNone {
			return refuse(r, launchAgentsFolder)
		}
		if i == 1 {
			folderDev = info.dev
		}
	}
	got, err := filepath.EvalSymlinks(steps[1])
	if err != nil {
		return refuse(ReasonUnresolvable, launchAgentsFolder)
	}
	if got != c.resolved+"/Library/LaunchAgents" {
		return refuse(ReasonLaunchAgentLink, launchAgentsFolder)
	}
	// Every other protection, through the one check that owns the lists.
	if v := c.Check(path); !v.Allowed {
		return v
	}
	return Verdict{Allowed: true}
}

// launchAgentStep decides one step of the walk like preferenceStep, with the
// reasons of this check for a link.
func launchAgentStep(file bool, s stepInfo, folderDev uint64) Reason {
	switch r := preferenceStep(file, s, folderDev); r {
	case ReasonPreferenceLink:
		return ReasonLaunchAgentLink
	default:
		return r
	}
}
