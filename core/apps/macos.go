package apps

import (
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/paths"
)

// sfRestricted is SF_RESTRICTED, the flag the system sets on what System
// Integrity Protection guards. An administrator cannot set it while that
// protection is on.
const sfRestricted = 0x80000

// dataVolumePath is the mount point of the volume every removable app sits on.
// The volumes macOS keeps are the system volume and those mounted below /System/
// besides this one.
const dataVolumePath = "/System/Volumes/Data"

// MacOSText is what the person is told about an app that macOS keeps.
const MacOSText = "macOS keeps this app. It cannot be removed."

// protectedByMacOS says whether macOS itself protects the bundle, by the rules
// of the design (part 8, 6.7). Any one is enough:
//
//  1. its path, or the target of the link it was reached through, lies under
//     /System;
//  2. it, a folder from "/" down to it, or the link it was reached through
//     carries the restricted flag, read without following a link;
//  3. its volume is one macOS keeps (volumeKeptByMacOS): the volume of "/", or
//     one mounted below /System/ other than /System/Volumes/Data.
//
// The stricter reading wins where a fact cannot be read: a flag or a volume
// that cannot be asked about makes the bundle protected, never offered.
func protectedByMacOS(path, linkPath string) bool {
	if underSystem(path) || (linkPath != "" && underSystem(linkPath)) {
		return true
	}
	if restrictedAlong(path) {
		return true
	}
	if linkPath != "" && restrictedAlong(linkPath) {
		return true
	}
	return volumeKeptByMacOS(path)
}

// underSystem says whether p is /System or lies below it, below the system
// root (a fake folder in a test build). The first name is compared without
// regard to case, as the default volume does.
func underSystem(p string) bool {
	bases := []string{}
	if b, err := paths.SystemRoot(); err == nil {
		bases = append(bases, b)
		if r, err := filepath.EvalSymlinks(b); err == nil && r != b {
			bases = append(bases, r)
		}
	}
	if len(bases) == 0 {
		// The system root is unknown: the stricter reading is to match a
		// literal /System too.
		bases = append(bases, "/")
	}
	p = filepath.Clean(p)
	for _, b := range bases {
		rel, err := filepath.Rel(b, p)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		first := rel
		if i := strings.IndexByte(rel, filepath.Separator); i >= 0 {
			first = rel[:i]
		}
		if strings.EqualFold(first, "System") {
			return true
		}
	}
	return false
}

// restrictedAlong says whether p or any folder from "/" down to it carries the
// restricted flag. A path that cannot be read counts as restricted.
func restrictedAlong(p string) bool {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		return true
	}
	cur := "/"
	rest := strings.TrimPrefix(p, "/")
	chain := []string{cur}
	if rest != "" {
		for _, name := range strings.Split(rest, "/") {
			cur = filepath.Join(cur, name)
			chain = append(chain, cur)
		}
	}
	for _, c := range chain {
		flags, err := statFlags(c)
		if err != nil || flags&sfRestricted != 0 {
			return true
		}
	}
	return false
}

// volumeKeptByMacOS says whether the volume of p is one macOS keeps: the volume
// of "/" itself (the sealed system volume), or a volume mounted below /System/
// other than /System/Volumes/Data (the Preboot volume of the cryptex). Any
// other volume (an external disk, a disk image, a network volume) is not, and
// the bundle on it keeps the reason it had before, other-device. A volume that
// cannot be read counts as kept.
func volumeKeptByMacOS(p string) bool {
	info, err := volumeInfo(p)
	if err != nil {
		return true
	}
	if mountKeptByMacOS(info.Mount) {
		return true
	}
	root, err := paths.SystemRoot()
	if err != nil {
		return true
	}
	ref, err := volumeInfo(root)
	if err != nil {
		return true
	}
	return info.ID == ref.ID
}

// mountKeptByMacOS says whether a mount point names the system volume or a
// volume below /System/ that is not the Data volume.
func mountKeptByMacOS(m string) bool {
	if m == "/" {
		return true
	}
	return strings.HasPrefix(m, "/System/") && m != dataVolumePath && !strings.HasPrefix(m, dataVolumePath+"/")
}

// VolumeInfo names the volume that holds a path: an id of the volume and the
// folder it is mounted on.
type VolumeInfo struct {
	ID    string
	Mount string
}
