// Package owner runs the programs that own data (go, xcrun, ollama). It
// vets a binary before use, gives it a fixed environment and runs it without
// a shell. It never removes a file itself.
package owner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/iRavenIO/preen/core/catalogue"
)

// Group ids whose members can already act as root: wheel and admin.
const (
	gidWheel = 0
	gidAdmin = 80
)

// ErrNoBinary means no candidate binary of a tool passed the checks.
var ErrNoBinary = errors.New("owner: no usable binary")

// Binary is a vetted program: the candidate as the catalogue lists it, and the
// path after every symbolic link is resolved. The resolved path is what runs.
// Its fields are private so that only Resolve makes one; Run vets it again
// before it starts anything.
type Binary struct {
	tool      string
	candidate string
	resolved  string
	// input is the text for the program's standard input; nil input when
	// hasInput is false.
	input    string
	hasInput bool
}

// WithInput is b with a text for its standard input.
func (b Binary) WithInput(text []byte) Binary {
	b.input, b.hasInput = string(text), true
	return b
}

// Tool is the id of the tool the binary belongs to.
func (b Binary) Tool() string { return b.tool }

// Candidate is the path as the catalogue lists it.
func (b Binary) Candidate() string { return b.candidate }

// Resolved is the path that runs, after every symbolic link is resolved.
func (b Binary) Resolved() string { return b.resolved }

// Resolve tries the tool's candidates in order and returns the first that
// passes. PATH is never used.
func Resolve(t catalogue.Tool) (Binary, error) {
	var reasons []string
	for _, c := range t.Binaries {
		resolved, reason := vet(c)
		if reason == "" {
			return Binary{tool: t.ID, candidate: c, resolved: resolved}, nil
		}
		reasons = append(reasons, fmt.Sprintf("%s: %s", c, reason))
	}
	if len(reasons) == 0 {
		reasons = []string{"the tool lists no binary"}
	}
	return Binary{}, fmt.Errorf("%w for tool %q (%s)", ErrNoBinary, t.ID, strings.Join(reasons, "; "))
}

// vet checks one candidate and returns the resolved path, or the reason it
// failed.
func vet(candidate string) (string, string) {
	if !path.IsAbs(candidate) || path.Clean(candidate) != candidate || candidate == "/" || strings.ContainsRune(candidate, 0) {
		return "", "not a clean absolute path"
	}
	p, err := candidatePath(candidate)
	if err != nil {
		return "", fmt.Sprintf("cannot be looked up: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", "not found"
		}
		return "", fmt.Sprintf("cannot be resolved: %v", err)
	}
	if !filepath.IsAbs(resolved) {
		return "", "resolves to a relative path"
	}
	me := currentUID()
	fi, err := os.Lstat(resolved)
	if err != nil {
		return "", fmt.Sprintf("cannot be read: %v", err)
	}
	if reason := checkFile(fi, me); reason != "" {
		return "", reason
	}
	for dir := filepath.Dir(resolved); ; dir = filepath.Dir(dir) {
		di, err := os.Lstat(dir)
		if err != nil {
			return "", fmt.Sprintf("folder %s cannot be read: %v", dir, err)
		}
		if reason := checkDir(di, me); reason != "" {
			return "", fmt.Sprintf("folder %s: %s", dir, reason)
		}
		if dir == "/" {
			break
		}
	}
	return resolved, ""
}

func owners(fi fs.FileInfo) (uid, gid uint32, ok bool) {
	st, isStat := fi.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}
	return st.Uid, st.Gid, true
}

// checkFile returns why a binary file is not acceptable, or "".
func checkFile(fi fs.FileInfo, me uint32) string {
	uid, gid, ok := owners(fi)
	return fileReason(fi.Mode(), uid, gid, ok, me)
}

func fileReason(mode fs.FileMode, uid, _ uint32, known bool, me uint32) string {
	switch {
	case !known:
		return "owner cannot be read"
	case !mode.IsRegular():
		return "not a regular file"
	case mode.Perm()&0o111 == 0:
		return "not executable"
	case uid != 0 && uid != me:
		return fmt.Sprintf("owned by user %d", uid)
	case mode.Perm()&0o022 != 0:
		return "writable by group or others"
	}
	return ""
}

// checkDir returns why a folder above a binary is not acceptable, or "".
func checkDir(fi fs.FileInfo, me uint32) string {
	uid, gid, ok := owners(fi)
	return dirReason(fi.Mode(), uid, gid, ok, me)
}

func dirReason(mode fs.FileMode, uid, gid uint32, known bool, me uint32) string {
	switch {
	case !known:
		return "owner cannot be read"
	case !mode.IsDir():
		return "not a folder"
	case uid != 0 && uid != me:
		return fmt.Sprintf("owned by user %d", uid)
	case mode.Perm()&0o002 != 0:
		return "writable by others"
	case mode.Perm()&0o020 != 0 && gid != gidWheel && gid != gidAdmin:
		return fmt.Sprintf("writable by group %d", gid)
	}
	return ""
}
