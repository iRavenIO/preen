package paths

import (
	"strings"
	"unicode/utf8"
)

// The root allow-list and the root protected list (root helper design, 6.2
// and 6.3). They are data. A root engine acts on a path only when it is in
// the allow-list and not in the protected list; the protected list wins.
// They are separate from the catalogue: a bug in one list alone cannot reach
// a new place.

// RootShape is the form a name must have directly below a place.
type RootShape string

const (
	// RootShapeAny accepts any plain file name.
	RootShapeAny RootShape = "any"
	// RootShapeApp is an app bundle: the name ends in ".app".
	RootShapeApp RootShape = "app"
	// RootShapePlist is a launch item: a plist name that launchAgentName
	// accepts (so never one of Apple's).
	RootShapePlist RootShape = "plist"
	// RootShapeID is a bundle identifier of at least three parts, or an
	// identifier followed by more parts (a helper tool's name). Never Apple's.
	RootShapeID RootShape = "id"
)

// RootPlace is one row of the allow-list.
type RootPlace struct {
	// Path is the place, absolute, as macOS names it.
	Path string
	// MinDepth and MaxDepth are the levels below Path an item may sit at. A
	// place that is itself the item (a database file) has both at 0.
	MinDepth, MaxDepth int
	// Shape is the form of the last name. For a depth below 2 it is also the
	// form of every name.
	Shape RootShape
	// Exclude names entries directly inside Path that are never items.
	Exclude []string
	// OnlyFiles says an item that exists must be a regular file.
	OnlyFiles bool
	// ReadOnly says the place may be read, through its reader only, and never
	// acted on.
	ReadOnly bool
}

var rootPlaces = []RootPlace{
	{Path: "/Library/Caches", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny},
	{Path: "/Library/Logs", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny},
	{Path: "/Library/Logs/DiagnosticReports", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny},
	{Path: "/private/var/log", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny,
		Exclude: []string{"asl", "DiagnosticMessages"}, OnlyFiles: true},
	{Path: "/Applications", MinDepth: 1, MaxDepth: 2, Shape: RootShapeApp},
	{Path: "/Library/LaunchDaemons", MinDepth: 1, MaxDepth: 1, Shape: RootShapePlist, OnlyFiles: true},
	{Path: "/Library/LaunchAgents", MinDepth: 1, MaxDepth: 1, Shape: RootShapePlist, OnlyFiles: true},
	{Path: "/Library/PrivilegedHelperTools", MinDepth: 1, MaxDepth: 1, Shape: RootShapeID},
	{Path: "/Library/Application Support", MinDepth: 1, MaxDepth: 1, Shape: RootShapeID},
	{Path: "/Library/Application Support/com.apple.TCC/TCC.db", ReadOnly: true},
	{Path: "/private/var/db/receipts", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny, ReadOnly: true},
}

// RootProtect is one row of the protected list. A path equal to Path, inside
// it, or containing it is protected, unless it is equal to or inside one of
// Except. With Prefix set, Path ends in the beginning of a name: every entry
// of the folder whose name starts so is protected (and what is inside it).
type RootProtect struct {
	Path   string
	Except []string
	Prefix bool
}

// preenSupportPrefix is the beginning of the names of Preen's own folders
// under /Library/Application Support (the app's bundle id).
const preenSupportPrefix = "/Library/Application Support/dev.koushamad.preen"

// appSupportDir is the folder of the apps' support folders, and tccDBPath the
// privacy database inside Apple's folder there, the one read-only place.
const (
	appSupportDir = "/Library/Application Support"
	tccDBPath     = appSupportDir + "/com.apple.TCC/TCC.db"
)

var rootProtectedList = []RootProtect{
	// The sealed system volume and its firmlinked folders.
	{Path: "/System"},
	{Path: "/usr", Except: []string{"/usr/local"}},
	{Path: "/bin"},
	{Path: "/sbin"},
	{Path: "/private/var/db", Except: []string{"/private/var/db/receipts"}},
	{Path: "/Library/Apple"},
	// Secrets, settings, kernel and system extensions.
	{Path: "/Library/Keychains"},
	{Path: "/Library/Security"},
	{Path: "/Library/Preferences"},
	{Path: "/Library/Managed Preferences"},
	{Path: "/private/etc"},
	{Path: "/private/var/vm"},
	{Path: "/private/var/protected"},
	{Path: "/private/var/folders"},
	{Path: "/Library/Extensions"},
	{Path: "/Library/SystemExtensions"},
	{Path: "/Library/Filesystems"},
	{Path: "/Library/StagedExtensions"},
	// The people's data.
	{Path: "/Users"},
	{Path: "/Users/Shared"},
	// Other volumes and the backing store of Time Machine.
	{Path: "/Volumes"},
	{Path: "/.MobileBackups"},
	{Path: "/.MobileBackups.trash"},
	{Path: "/Backups.backupdb"},
	// /private as a whole, with the two exceptions the design has: the system
	// logs the allow-list names, and the receipts, which are read only.
	{Path: "/private", Except: []string{"/private/var/log", "/private/var/db/receipts"}},
	// Root's home, where root's log and the helper's floor file live.
	{Path: "/private/var/root"},
	// The same places under the names of the links macOS keeps for them: /var,
	// /tmp and /etc are links into /private, and the disk has other mount
	// points and folders that are not Preen's to touch.
	{Path: "/etc"},
	{Path: "/var"},
	{Path: "/var/root"},
	{Path: "/tmp"},
	{Path: "/cores"},
	{Path: "/Network"},
	{Path: "/net"},
	{Path: "/home"},
	// Preen's own places: the app, and the folders of the helper's records.
	{Path: "/Applications/Preen.app"},
	{Path: preenSupportPrefix, Prefix: true},
	// Preen's id under the folders of launch items and helper tools too: its
	// helper is registered from inside the app, but a file of that name there
	// is never an item. Prefix rows fold case, as the volume does.
	{Path: "/Library/LaunchDaemons/dev.koushamad.preen", Prefix: true},
	{Path: "/Library/LaunchAgents/dev.koushamad.preen", Prefix: true},
	{Path: "/Library/PrivilegedHelperTools/dev.koushamad.preen", Prefix: true},
	// Apple's own names under the folders of the apps (part 8, 6.4.3): the id
	// shape already refuses them, the rows say it a second time. The privacy
	// database stays readable through its reader, and only that file.
	{Path: appSupportDir + "/com.apple.", Prefix: true, Except: []string{tccDBPath}},
	{Path: "/Library/LaunchDaemons/com.apple.", Prefix: true},
	{Path: "/Library/LaunchAgents/com.apple.", Prefix: true},
	{Path: "/Library/PrivilegedHelperTools/com.apple.", Prefix: true},
	{Path: appSupportDir + "/Apple"},
	{Path: appSupportDir + "/com.apple.TCC", Except: []string{tccDBPath}},
	// Safari is a link into the cryptex; a link is never an item.
	{Path: "/Applications/Safari.app"},
}

// RootPlaces returns a copy of the allow-list.
func RootPlaces() []RootPlace {
	out := make([]RootPlace, len(rootPlaces))
	for i, p := range rootPlaces {
		p.Exclude = append([]string(nil), p.Exclude...)
		out[i] = p
	}
	return out
}

// RootProtectedList returns a copy of the protected list.
func RootProtectedList() []RootProtect {
	out := make([]RootProtect, len(rootProtectedList))
	for i, p := range rootProtectedList {
		p.Except = append([]string(nil), p.Except...)
		out[i] = p
	}
	return out
}

// rootBundleID reports whether name looks like a bundle identifier of at
// least three parts: ASCII letters, digits and hyphens between dots, and not
// one of Apple's (the consecutive parts "com" and "apple", in any case).
func rootBundleID(name string) bool {
	parts := strings.Split(name, ".")
	if len(parts) < 3 || len(name) > 255 {
		return false
	}
	for i, p := range parts {
		if p == "" {
			return false
		}
		for j := 0; j < len(p); j++ {
			c := p[j]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
		if i+1 < len(parts) && strings.EqualFold(p, "com") && strings.EqualFold(parts[i+1], "apple") {
			return false
		}
	}
	return true
}

// rootNameOK is the hygiene every name below a place must have: not empty, at
// most 255 bytes, valid text, no control byte.
func rootNameOK(name string) bool {
	if name == "" || len(name) > 255 {
		return false
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < 0x20 || c == 0x7f || c == '/' {
			return false
		}
	}
	return utf8.ValidString(name)
}

// rootShapeOK reports whether the last name has the shape of the place.
func rootShapeOK(s RootShape, name string) bool {
	switch s {
	case RootShapeAny:
		return true
	case RootShapeApp:
		return len(name) > len(".app") && strings.HasSuffix(name, ".app")
	case RootShapePlist:
		return launchAgentName(name)
	case RootShapeID:
		return rootBundleID(name)
	}
	return false
}
