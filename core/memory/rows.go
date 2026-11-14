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

// ProcRef names one process of a row. The start time is what later tells
// a reused pid from the original.
type ProcRef struct {
	PID   int       `json:"pid"`
	Start time.Time `json:"start"`
}

// Why a row cannot be quit.
const (
	WhyNotApp        = "not-an-app"
	WhyBackground    = "background"
	WhySystem        = "system"
	WhyPreen         = "preen"
	WhyUnknown       = "unknown"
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
	Footprint  uint64    `json:"footprint"`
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
}

func onNeverList(id string) bool {
	for _, n := range neverQuit {
		if strings.EqualFold(n, id) {
			return true
		}
	}
	return false
}

// self is what the engine knows about its own place in the process tree.
type self struct {
	PID, PPID int
	Exe       string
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
	main := map[string]int{} // bundle key -> pid of the main process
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
		r.PIDs = append(r.PIDs, ProcRef{PID: p.PID, Start: p.Start})
		r.Footprint += p.Footprint
		// The main process is one run directly from Contents/MacOS of the
		// bundle itself, not from a bundle nested inside it. With several,
		// the lowest pid is the main one.
		if bp != "" && strings.EqualFold(filepath.Dir(p.Exe), bp+"/Contents/MacOS") {
			if cur, ok := main[key]; !ok || p.PID < cur {
				main[key] = p.PID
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
		r.Quittable, r.WhyNot = decide(r, main[key], e)
		rows = append(rows, *r)
	}
	sortRows(rows)
	return rows
}

// decide applies the quit rules of the design, section 3.
func decide(r *Row, mainPID int, e env) (bool, string) {
	if r.containsPID(e.self.PID) || r.containsPID(e.self.PPID) ||
		(r.BundlePath != "" && e.self.Exe != "" && insideBundle(e.self.Exe, r.BundlePath)) {
		return false, WhyPreen
	}
	if r.BundlePath == "" {
		return false, WhyNotApp
	}
	if r.BundleID != "" && onNeverList(r.BundleID) {
		return false, WhySystem
	}
	if mainPID == 0 {
		return false, WhyUnknown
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

func (r *Row) containsPID(pid int) bool {
	if pid <= 0 {
		return false
	}
	for _, p := range r.PIDs {
		if p.PID == pid {
			return true
		}
	}
	return false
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
