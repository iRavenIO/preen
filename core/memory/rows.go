package memory

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Process is one running process whose memory could be read.
type Process struct {
	PID int `json:"pid"`
	// Start is the kernel's start time of the process. A pid that comes back
	// with another start time is a different process.
	Start time.Time `json:"start"`
	UID   uint32    `json:"uid"`
	// Exe is the absolute path of the executable.
	Exe string `json:"exe"`
	// Footprint is ri_phys_footprint in bytes.
	Footprint uint64 `json:"footprint"`
}

// ProcRef names one process of a row. The start time, the executable and the
// user are what later tell a reused pid, or a process that was replaced, from
// the original.
type ProcRef struct {
	PID   int       `json:"pid"`
	Start time.Time `json:"start"`
	Exe   string    `json:"exe"`
	UID   uint32    `json:"uid"`
}

// Why a row cannot be quit.
const (
	WhyNotApp     = "not-an-app"
	WhyBackground = "background"
	WhySystem     = "system"
	WhyPreen      = "preen"
	WhyUnknown    = "unknown"
	// WhyHelperOnly: the app itself does not run; only a helper or widget
	// inside its bundle does.
	WhyHelperOnly    = "helper-only"
	WhyOtherUser     = "other-user"
	whyQuittableNone = ""
)

// Row is one consumer: an app with all its processes, or one lone process.
type Row struct {
	// Key is stable inside one snapshot only: the bundle path, or
	// "pid:<pid>" for a process outside any bundle.
	Key        string    `json:"key"`
	Name       string    `json:"name"`
	BundleID   string    `json:"bundle_id,omitempty"`
	BundlePath string    `json:"bundle_path,omitempty"`
	PIDs       []ProcRef `json:"pids"`
	// Main is the process of the app itself, the only one a quit asks. Its
	// PID is zero when the row has none, and then the row cannot be quit.
	Main      ProcRef `json:"main"`
	Footprint uint64  `json:"footprint"`
	// Share is Footprint over installed memory, 0 to 1.
	Share     float64 `json:"share"`
	Quittable bool    `json:"quittable"`
	// WhyNot is empty when Quittable, else one of the WhyNot values.
	WhyNot string `json:"why_not,omitempty"`
}

// neverQuit lists bundle ids of system programs whose quitting disturbs the
// session. Compared without regard to case.
var neverQuit = []string{
	"com.apple.finder",
	"com.apple.dock",
	"com.apple.loginwindow",
	"com.apple.WindowServer",
	"com.apple.systemuiserver",
	"com.apple.controlcenter",
	"com.apple.notificationcenterui",
	"com.apple.Spotlight",
	"com.apple.WindowManager",
	"dev.koushamad.preen", // Preen's own app
}

func onNeverList(id string) bool {
	for _, n := range neverQuit {
		if strings.EqualFold(n, id) {
			return true
		}
	}
	// Preen's own id, and everything under it at a dot, as in the startup list.
	return strings.HasPrefix(strings.ToLower(id), preenIDLower+".")
}

const preenIDLower = "dev.koushamad.preen"

// Ancestor is one process on the engine's parent chain.
type Ancestor struct {
	PID int
	Exe string
}

// self is what the engine knows about itself: its place in the process tree
// and the user it runs as.
type self struct {
	PID, PPID int
	Exe       string
	// UID and EUID are the real and the effective user of the engine.
	UID, EUID uint32
	// Ancestors is the parent chain, nearest first, up to and including
	// pid 1. Every process on it is Preen's own for the quit rules: a
	// terminal that runs the engine must not be quit from it.
	Ancestors []Ancestor
	// AncestorsUnreadable is set when the chain could not be read in full.
	// Then nothing is quittable.
	AncestorsUnreadable bool
}

// ownPID reports whether pid is the engine or one of its ancestors.
func (s self) ownPID(pid int) bool {
	if pid <= 0 {
		return false
	}
	if pid == s.PID || pid == s.PPID {
		return true
	}
	for _, a := range s.Ancestors {
		if a.PID == pid {
			return true
		}
	}
	return false
}

// holdsOwnExe reports whether the engine's executable, or one of its
// ancestors', lies inside the bundle at dir.
func (s self) holdsOwnExe(dir string) bool {
	if s.Exe != "" && insideBundle(s.Exe, dir) {
		return true
	}
	for _, a := range s.Ancestors {
		if a.Exe != "" && insideBundle(a.Exe, dir) {
			return true
		}
	}
	return false
}

// env holds the lookups grouping needs, so tests can supply them.
type env struct {
	bundleID func(bundlePath string) string
	appKind  func(pid int) (regular, known bool)
	self     self
}

// outerBundle returns the path of the outermost .app directory on exe and
// that bundle's name without the suffix, or empty strings when exe lies in
// no bundle.
func outerBundle(exe string) (path, name string) {
	exe = filepath.Clean(exe)
	parts := strings.Split(exe, "/")
	// The last component is the executable itself and never counts.
	for i := 1; i < len(parts)-1; i++ {
		c := parts[i]
		if len(c) > len(".app") && strings.EqualFold(c[len(c)-len(".app"):], ".app") {
			return strings.Join(parts[:i+1], "/"), c[:len(c)-len(".app")]
		}
	}
	return "", ""
}

// insideBundle reports whether exe lies below dir, without regard to case.
func insideBundle(exe, dir string) bool {
	exe, dir = strings.ToLower(filepath.Clean(exe)), strings.ToLower(filepath.Clean(dir))
	return strings.HasPrefix(exe, dir+"/")
}

// buildRows groups processes under their outermost app bundle and decides
// which rows can be quit. It does not sort for display beyond a fixed order.
func buildRows(procs []Process, installed uint64, e env) []Row {
	byKey := map[string]*Row{}
	main := map[string]ProcRef{} // bundle key -> the main process
	var order []string
	for _, p := range procs {
		bp, name := outerBundle(p.Exe)
		key := bp
		if bp == "" {
			key = "pid:" + strconv.Itoa(p.PID)
			name = filepath.Base(p.Exe)
		}
		r := byKey[key]
		if r == nil {
			r = &Row{Key: key, Name: name, BundlePath: bp}
			byKey[key] = r
			order = append(order, key)
		}
		r.PIDs = append(r.PIDs, ProcRef{PID: p.PID, Start: p.Start, Exe: p.Exe, UID: p.UID})
		r.Footprint += p.Footprint
		// The main process is one run directly from Contents/MacOS of the
		// bundle itself, not from a bundle nested inside it. With several,
		// the lowest pid is the main one.
		if bp != "" && strings.EqualFold(filepath.Dir(p.Exe), bp+"/Contents/MacOS") {
			if cur, ok := main[key]; !ok || p.PID < cur.PID {
				main[key] = ProcRef{PID: p.PID, Start: p.Start, Exe: p.Exe, UID: p.UID}
			}
		}
	}
	rows := make([]Row, 0, len(order))
	for _, key := range order {
		r := byKey[key]
		sort.Slice(r.PIDs, func(i, j int) bool { return r.PIDs[i].PID < r.PIDs[j].PID })
		if installed > 0 {
			r.Share = float64(r.Footprint) / float64(installed)
		}
		if r.BundlePath != "" {
			r.BundleID = e.bundleID(r.BundlePath)
		}
		r.Main = main[key]
		r.Quittable, r.WhyNot = decide(r, r.Main.PID, e)
		rows = append(rows, *r)
	}
	sortRows(rows)
	return rows
}

// decide applies the quit rules of the design, section 3.
func decide(r *Row, mainPID int, e env) (bool, string) {
	if ok, why := decideStatic(r, e); !ok {
		return false, why
	}
	if mainPID == 0 {
		return false, WhyHelperOnly
	}
	regular, known := e.appKind(mainPID)
	if !known {
		return false, WhyUnknown
	}
	if !regular {
		return false, WhyBackground
	}
	return true, whyQuittableNone
}

// decideStatic is the part of decide that needs no running process: the row
// is not Preen's own (the engine, any process above it in the process tree,
// or a bundle holding one of their programs), it is an app bundle whose
// identifier could be read and is not on the never list, and all its
// processes belong to the user the engine runs as.
func decideStatic(r *Row, e env) (bool, string) {
	for _, p := range r.PIDs {
		if e.self.ownPID(p.PID) {
			return false, WhyPreen
		}
	}
	if r.BundlePath != "" && e.self.holdsOwnExe(r.BundlePath) {
		return false, WhyPreen
	}
	if r.BundlePath == "" {
		return false, WhyNotApp
	}
	if r.BundleID != "" && onNeverList(r.BundleID) {
		return false, WhySystem
	}
	// A bundle whose identifier cannot be read cannot be checked against
	// the never list.
	if r.BundleID == "" {
		return false, WhyUnknown
	}
	// If the engine's ancestry is not known, nothing can be said to be
	// outside it.
	if e.self.AncestorsUnreadable {
		return false, WhyUnknown
	}
	for _, p := range r.PIDs {
		if p.UID != e.self.UID {
			return false, WhyOtherUser
		}
	}
	return true, whyQuittableNone
}

// sortRows orders by footprint, largest first, then by name and key, so the
// order never depends on map iteration.
func sortRows(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Footprint != b.Footprint {
			return a.Footprint > b.Footprint
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Key < b.Key
	})
}
