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

// preferencesEntry is the protected-list entry that CheckPreference lifts
// for one shape of path, and for nothing else.
const preferencesEntry = "~/Library/Preferences"

// preferenceID reports whether name is "<id>.plist" with a bundle id of at
// least two dot-separated parts, each made of ASCII letters, digits, "-"
// or "_". The suffix is lower case exactly, and the name is not hidden.
//
// Apple's own files are never allowed: any id with the consecutive parts
// "com" and "apple" (so com.apple.dock, group.com.apple.mail and
// systemgroup.com.apple.x), in any letter case, and any id whose first part
// is "group" or "systemgroup", since such a file belongs to an app group and
// not to one app. The applications module has its own Apple rule; this one
// is here on purpose as well, so the safety package does not depend on
// another package's list being right.
//
// The explicit leading-dot rule below, and the control-byte, UTF-8 and slash
// rules in CheckPreference, repeat what this alphabet already refuses
// (a leading dot gives an empty first part, and no control byte, byte above
// 0x7f or "/" is in the alphabet). They stay on purpose, so that a later
// change to the alphabet does not silently drop them.
func preferenceID(name string) bool {
	const suffix = ".plist"
	if !strings.HasSuffix(name, suffix) || strings.HasPrefix(name, ".") {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(name, suffix), ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
			if !ok {
				return false
			}
		}
	}
	if strings.EqualFold(parts[0], "group") || strings.EqualFold(parts[0], "systemgroup") {
		return false
	}
	for i := 0; i+1 < len(parts); i++ {
		if strings.EqualFold(parts[i], "com") && strings.EqualFold(parts[i+1], "apple") {
			return false
		}
	}
	return true
}

// stepInfo is what the walk learns about one entry from lstat.
type stepInfo struct {
	isLink, isDir, isRegular bool
	nlink, dev               uint64
}

// preferenceStep decides one step of the walk, from plain values. A folder
// must be a folder and not a link. The file must be a regular file, not a
// link, with a link count of one, on the device of its folder (folderDev).
// It returns ReasonNone when the step passes.
func preferenceStep(file bool, s stepInfo, folderDev uint64) Reason {
	if s.isLink {
		return ReasonPreferenceLink
	}
	if !file {
		if !s.isDir {
			return ReasonNotDirectory
		}
		return ReasonNone
	}
	switch {
	case !s.isRegular:
		return ReasonNotRegular
	case s.nlink != 1:
		return ReasonPreferenceLink
	case s.dev != folderDev:
		return ReasonOtherDevice
	}
	return ReasonNone
}

// withoutPreferences returns a snapshot of c whose subtree list lacks the
// ~/Library/Preferences entry, in every spelling. Everything else is kept.
func (c *Checker) withoutPreferences() *Checker {
	d := *c
	d.subtree = nil
	for _, e := range c.subtree {
		if e.name != preferencesEntry {
			d.subtree = append(d.subtree, e)
		}
	}
	return &d
}

// CheckPreference decides whether path may be offered as one preference
// file. It is the single allowance inside the subtree-protected folder
// ~/Library/Preferences, and only the applications module may use it, for
// a file it matched by exact bundle id. Check and CheckResolved are not
// changed and keep refusing everything in that folder.
//
// A path is allowed only when all of these hold:
//   - it is absolute and clean, valid UTF-8, with no byte below 0x20 and no
//     0x7f;
//   - it is exactly <home>/Library/Preferences/<name>, in the written or the
//     resolved spelling of the home, with one component below the folder;
//   - <name> is "<id>.plist": ".plist" in lower case exactly, not hidden,
//     and <id> a bundle id of at least two parts of ASCII letters, digits,
//     "-" and "_";
//   - Library, Preferences and the file exist; the two folders are folders
//     and not links; the file is a regular file, not a link, with a link
//     count of one; the folder as written resolves to itself below the
//     resolved home; the file is on the device of its folder;
//   - Check refuses the path only because of the Preferences entry: with
//     that one entry taken out of the list, the ordinary check allows it.
//     Any other refusal of the ordinary check is returned as it is.
//
// The answer is about the moment of the call, as the file system is then.
// The move to the Trash must check again through handles.
func CheckPreference(path string) Verdict {
	if !filepath.IsAbs(path) {
		return refuse(ReasonNotAbsolute, "")
	}
	if !isClean(path) {
		return refuse(ReasonUnresolvable, "")
	}
	if !utf8.ValidString(path) {
		return refuse(ReasonPreferenceShape, "")
	}
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 || path[i] == 0x7f {
			return refuse(ReasonPreferenceShape, "")
		}
	}
	// One snapshot, one read of the home: the shape, the walk and the lists
	// all judge the same home.
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	userHome, userHomeRes := c.plain, c.resolved

	var home, name string
	for _, h := range []string{userHome, userHomeRes} {
		pre := h + "/Library/Preferences/"
		if strings.HasPrefix(path, pre) {
			home, name = h, path[len(pre):]
			break
		}
	}
	if home == "" || strings.Contains(name, "/") || !preferenceID(name) {
		return refuse(ReasonPreferenceShape, preferencesEntry)
	}

	// Walk from the home down: Library, Preferences, the file.
	steps := []string{home + "/Library", home + "/Library/Preferences", path}
	var folderDev uint64
	for i, p := range steps {
		fi, err := os.Lstat(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				return refuse(ReasonGone, preferencesEntry)
			}
			return refuse(ReasonUnresolvable, preferencesEntry)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return refuse(ReasonUnresolvable, preferencesEntry)
		}
		info := stepInfo{
			isLink:    fi.Mode()&fs.ModeSymlink != 0,
			isDir:     fi.IsDir(),
			isRegular: fi.Mode().IsRegular(),
			nlink:     uint64(st.Nlink),
			dev:       uint64(st.Dev),
		}
		if r := preferenceStep(i == 2, info, folderDev); r != ReasonNone {
			return refuse(r, preferencesEntry)
		}
		if i == 1 {
			folderDev = info.dev
		}
	}

	// The folder, resolved, is the resolved home plus the two names.
	got, err := filepath.EvalSymlinks(steps[1])
	if err != nil {
		return refuse(ReasonUnresolvable, preferencesEntry)
	}
	if got != userHomeRes+"/Library/Preferences" {
		return refuse(ReasonPreferenceLink, preferencesEntry)
	}

	// The protected lists, through the one check that owns them, with only
	// the Preferences entry taken out.
	if v := c.withoutPreferences().Check(path); !v.Allowed {
		return v
	}
	return Verdict{Allowed: true}
}
