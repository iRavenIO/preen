package startup

import (
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/progpath"
)

// interpreters are the programs whose first absolute argument is the script
// they run. The list is fixed: the shells in /bin and the interpreters and
// /usr/bin/env in /usr/bin.
var interpreters = map[string]bool{
	"/bin/sh": true, "/bin/bash": true, "/bin/zsh": true, "/bin/dash": true,
	"/bin/ksh": true, "/bin/csh": true, "/bin/tcsh": true,
	"/usr/bin/python3": true, "/usr/bin/perl": true, "/usr/bin/ruby": true,
	"/usr/bin/osascript": true, "/usr/bin/env": true,
}

func isInterpreter(program string) bool { return interpreters[program] }

// normPath cleans an absolute path and drops the data volume's second name.
func normPath(p string) string { return progpath.LogicalForm(filepath.Clean(p)) }

// samePath compares two paths as the volume does, ignoring case.
func samePath(a, b string) bool { return strings.EqualFold(normPath(a), normPath(b)) }

// under says whether p is dir or lies below it, ignoring case.
func under(p, dir string) bool {
	p, dir = strings.ToLower(normPath(p)), strings.ToLower(normPath(dir))
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// systemProgram says whether the path lies in the places that are macOS:
// /System, /usr (but not /usr/local), /bin, /sbin and /Library/Apple.
func systemProgram(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	if under(p, "/usr/local") {
		return false
	}
	for _, d := range []string{"/System", "/usr", "/bin", "/sbin", "/Library/Apple"} {
		if under(p, d) {
			return true
		}
	}
	return false
}

// outerBundle returns the path of the outermost .app folder on p, or "". The
// last component never counts.
func outerBundle(p string) string {
	parts := strings.Split(filepath.Clean(p), "/")
	for i := 1; i < len(parts)-1; i++ {
		c := parts[i]
		if len(c) > len(".app") && strings.EqualFold(c[len(c)-len(".app"):], ".app") {
			return strings.Join(parts[:i+1], "/")
		}
	}
	return ""
}

// relInside resolves a bundle-relative path inside the bundle at app. It
// refuses an absolute path, an empty one and one with "..".
func relInside(app, rel string) (string, bool) {
	if rel == "" || filepath.IsAbs(rel) || strings.ContainsRune(rel, 0) {
		return "", false
	}
	for _, c := range strings.Split(rel, "/") {
		if c == ".." {
			return "", false
		}
	}
	return filepath.Join(app, rel), true
}

// combineStates gives the state of what an item runs: missing when any of the
// paths is missing, else unknown when any is unknown, else present.
func combineStates(states ...string) string {
	out := ProgramPresent
	for _, s := range states {
		switch s {
		case ProgramMissing:
			return ProgramMissing
		case ProgramPresent:
		default:
			out = Unknown
		}
	}
	return out
}
