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

// appRoot is a folder that holds app bundles. plain and resolved are its
// spellings, written and link-resolved; name is how a verdict names it.
type appRoot struct {
	name            string
	plain, resolved string
}

// hasAppSuffix reports whether name ends in ".app", in any case.
func hasAppSuffix(name string) bool { return hasSuffixFold(name, ".app") }

func hasSuffixFold(name, s string) bool {
	return len(name) >= len(s) && strings.EqualFold(name[len(name)-len(s):], s)
}

// packageSuffixes are the endings of folders that are a bundle of some
// kind. The middle folder of <approot>/<folder>/<name>.app is none of them.
var packageSuffixes = []string{
	".app", ".appex", ".xpc", ".framework", ".bundle", ".plugin", ".qlgenerator",
	".mdimporter", ".systemextension", ".prefPane", ".saver", ".kext", ".dext", ".component",
}

// isPackageName reports whether a folder name ends in a package suffix.
func isPackageName(name string) bool {
	for _, s := range packageSuffixes {
		if hasSuffixFold(name, s) {
			return true
		}
	}
	return false
}

// underSystem reports whether p is /System or inside it, in the written or
// the resolved spelling of the system root.
func underSystem(p string, sys []string) bool {
	for _, s := range sys {
		if r := Relate(p, s); r == Equal || r == Inside {
			return true
		}
	}
	return false
}

// devOf returns the device of a file from an lstat result.
func devOf(fi os.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// CheckBundle decides whether path may be offered as an app bundle outside
// the home check of Check, which stays as it is and refuses everything
// outside the home. It answers only about the shape of the path, links,
// devices and the protected lists, as the file system is at the time of the
// call: it is a snapshot, and the later move must check again through
// handles. The rules that depend on what the bundle is (its id, Apple's
// bundles, the engine's own bundle, the owner) are not here; the engine
// applies them on top of this answer.
//
// A path is allowed only when all of these hold:
//   - it is absolute and clean, with no NUL byte, no other control byte and
//     no invalid UTF-8;
//   - it is exactly <approot>/<name>.app or <approot>/<folder>/<name>.app,
//     where <approot> is the system "/Applications" or the home's
//     "Applications" folder, <name>.app ends in ".app" in any case, and
//     <folder> is not a bundle of any kind (a package suffix, or a Contents
//     entry inside it);
//   - no component below the app folder starts with a dot;
//   - it is not under /System, and the app folder is not either;
//   - the app folder, the folder and the bundle exist, are folders, are not
//     links, and sit on the device of the app folder; the parent as written
//     resolves to itself, apart from the links in the spelling of the app
//     folder's own parents;
//   - under the home's Applications folder, Check allows the path; under the
//     system app folder, Check refuses it only as outside the home, which
//     means it meets no protected path by name or by identity.
func CheckBundle(path string) Verdict {
	userHome, userHomeRes := root()
	sysPlain, sysRes := sysRoot()
	return checkBundle(path, userHome, userHomeRes, sysPlain, sysRes)
}

// checkBundle is CheckBundle with the two roots given, so the tests can
// reach the rules that the overlap rule of the test roots keeps out of
// reach.
func checkBundle(path, userHome, userHomeRes, sysPlain, sysRes string) Verdict {
	if !filepath.IsAbs(path) {
		return refuse(ReasonNotAbsolute, "")
	}
	if !isClean(path) {
		return refuse(ReasonUnresolvable, "")
	}
	if !utf8.ValidString(path) {
		return refuse(ReasonBundleShape, "")
	}
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 || path[i] == 0x7f {
			return refuse(ReasonBundleShape, "")
		}
	}
	if userHome == "" || userHomeRes == "" || sysPlain == "" || sysRes == "" {
		return refuse(ReasonUnresolvable, "")
	}
	roots := []appRoot{
		{"/Applications", filepath.Join(sysPlain, "Applications"), filepath.Join(sysRes, "Applications")},
		{"~/Applications", filepath.Join(userHome, "Applications"), filepath.Join(userHomeRes, "Applications")},
	}
	sys := []string{filepath.Join(sysPlain, "System"), filepath.Join(sysRes, "System")}

	for _, r := range roots {
		if underSystem(r.plain, sys) || underSystem(r.resolved, sys) {
			return refuse(ReasonBundleSystem, r.name)
		}
	}
	if underSystem(path, sys) {
		return refuse(ReasonBundleSystem, "/System")
	}

	// Find the app folder by the exact spelling of its written or resolved
	// form. Roots are compared as written; only the names below are folded.
	var ar *appRoot
	var rel string
	for i := range roots {
		for _, pre := range []string{roots[i].plain, roots[i].resolved} {
			if path == pre {
				return refuse(ReasonBundleShape, roots[i].name)
			}
			if strings.HasPrefix(path, pre+"/") {
				ar, rel = &roots[i], path[len(pre)+1:]
				break
			}
		}
		if ar != nil {
			break
		}
	}
	if ar == nil {
		return refuse(ReasonOutsideAppRoots, "")
	}

	comps := strings.Split(rel, "/")
	if len(comps) < 1 || len(comps) > 2 {
		return refuse(ReasonBundleShape, ar.name)
	}
	for _, c := range comps {
		if c == "" || strings.HasPrefix(c, ".") {
			return refuse(ReasonBundleShape, ar.name)
		}
	}
	name := comps[len(comps)-1]
	if !hasAppSuffix(name) || len(name) <= len(".app") {
		return refuse(ReasonBundleShape, ar.name)
	}
	if len(comps) == 2 && isPackageName(comps[0]) {
		return refuse(ReasonBundleShape, ar.name)
	}

	// Walk from the app folder down: each step must exist, be a folder, not
	// be a link, and be on the device of the app folder.
	prefix := path[:len(path)-len(rel)-1]
	steps := []string{prefix}
	for _, c := range comps {
		steps = append(steps, steps[len(steps)-1]+"/"+c)
	}
	var rootDev uint64
	for i, p := range steps {
		fi, err := os.Lstat(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				return refuse(ReasonGone, ar.name)
			}
			return refuse(ReasonUnresolvable, ar.name)
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return refuse(ReasonBundleLink, ar.name)
		}
		if !fi.IsDir() {
			return refuse(ReasonNotDirectory, ar.name)
		}
		dev, ok := devOf(fi)
		if !ok {
			return refuse(ReasonUnresolvable, ar.name)
		}
		if i == 0 {
			rootDev = dev
		} else if dev != rootDev {
			return refuse(ReasonOtherDevice, ar.name)
		}
		// A folder that holds a Contents entry of any type is a package.
		if i == 1 && len(comps) == 2 {
			if _, err := os.Lstat(p + "/Contents"); err == nil {
				return refuse(ReasonBundleShape, ar.name)
			} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				return refuse(ReasonUnresolvable, ar.name)
			}
		}
	}

	// The parent, resolved, must be the resolved app folder plus the folder
	// as written. The links above the app folder (a temporary folder behind
	// a link, a home behind a link) are the only ones that may differ.
	parent := steps[len(steps)-2]
	want := ar.resolved
	if len(comps) == 2 {
		want = filepath.Join(want, comps[0])
	}
	got, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return refuse(ReasonUnresolvable, ar.name)
	}
	if got != want {
		return refuse(ReasonBundleLink, ar.name)
	}
	if underSystem(filepath.Join(got, name), sys) {
		return refuse(ReasonBundleSystem, "/System")
	}

	// The protected lists, through the one check that owns them. Under the
	// home the path must be allowed by it. Under the system app folder it
	// is outside the home, so the check refuses it as outside-home when no
	// protected entry is equal to it, inside it or around it, by name or by
	// identity; any other answer is a protected-path hit and is returned.
	// An allowed answer would put a system bundle inside the home, which
	// cannot be: that is refused too.
	cv := Check(path)
	if ar.name == "~/Applications" {
		if !cv.Allowed {
			return cv
		}
	} else {
		if cv.Reason == ReasonOutsideHome {
			return Verdict{Allowed: true}
		}
		if !cv.Allowed {
			return cv
		}
		return refuse(ReasonOutsideAppRoots, ar.name)
	}
	return Verdict{Allowed: true}
}
