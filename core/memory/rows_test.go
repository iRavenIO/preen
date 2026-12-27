package memory

import (
	"strings"
	"testing"
	"time"
)

func p(pid int, exe string, mb uint64) Process {
	return Process{PID: pid, Start: time.Unix(int64(1000+pid), 0), UID: 501, Exe: exe, Footprint: mb << 20}
}

func testEnv(ids map[string]string, kinds map[int][2]bool, s self) env {
	if s.UID == 0 && s.EUID == 0 {
		s.UID, s.EUID = 501, 501 // the processes of p() belong to 501
	}
	return env{
		bundleID: func(path string) string { return ids[path] },
		appKind: func(pid int) (bool, bool) {
			k, ok := kinds[pid]
			if !ok {
				return false, false
			}
			return k[0], k[1]
		},
		self: s,
	}
}

func rowByKey(t *testing.T, rows []Row, key string) Row {
	t.Helper()
	for _, r := range rows {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no row %q in %v", key, keys(rows))
	return Row{}
}

func keys(rows []Row) []string {
	var k []string
	for _, r := range rows {
		k = append(k, r.Key)
	}
	return k
}

func TestOuterBundle(t *testing.T) {
	for _, c := range []struct{ exe, path, name string }{
		{"/Applications/Foo.app/Contents/MacOS/Foo", "/Applications/Foo.app", "Foo"},
		{"/Applications/Foo.app/Contents/Frameworks/H.app/Contents/MacOS/H", "/Applications/Foo.app", "Foo"},
		{"/Applications/Foo.APP/Contents/MacOS/Foo", "/Applications/Foo.APP", "Foo"},
		{"/usr/bin/zsh", "", ""},
		{"/opt/.app/bin/x", "", ""},       // a bare ".app" is not a bundle name
		{"/Applications/Foo.app", "", ""}, // the executable itself never counts
		{"/Applications/Foo.app/Contents/MacOS/../MacOS/Foo", "/Applications/Foo.app", "Foo"},
	} {
		path, name := outerBundle(c.exe)
		if path != c.path || name != c.name {
			t.Errorf("%s = %q, %q; want %q, %q", c.exe, path, name, c.path, c.name)
		}
	}
}

func TestGroupingSumsSharesAndOrder(t *testing.T) {
	procs := []Process{
		p(10, "/Applications/Browser.app/Contents/MacOS/Browser", 500),
		p(11, "/Applications/Browser.app/Contents/Frameworks/Helper.app/Contents/MacOS/Helper", 300),
		p(12, "/Applications/Browser.app/Contents/Frameworks/Helper.app/Contents/Frameworks/Deep.app/Contents/MacOS/Deep", 200),
		p(20, "/usr/local/bin/tool", 100),
		p(21, "/Applications/Other.APP/Contents/MacOS/Other", 1000),
		p(22, "/Applications/Alpha.app/Contents/MacOS/Alpha", 100),
	}
	e := testEnv(map[string]string{"/Applications/Browser.app": "org.example.browser"}, nil, self{PID: 1})
	rows := buildRows(procs, 4096<<20, e)
	if len(rows) != 4 {
		t.Fatalf("rows = %v", keys(rows))
	}
	b := rowByKey(t, rows, "/Applications/Browser.app")
	if b.Footprint != 1000<<20 || len(b.PIDs) != 3 || b.Name != "Browser" || b.BundleID != "org.example.browser" {
		t.Errorf("browser row = %+v", b)
	}
	if b.PIDs[0].PID != 10 || !b.PIDs[0].Start.Equal(time.Unix(1010, 0)) {
		t.Errorf("pids = %+v", b.PIDs)
	}
	if got := b.Share; got < 0.2441 || got > 0.2442 {
		t.Errorf("share = %v", got)
	}
	lone := rowByKey(t, rows, "pid:20")
	if lone.Name != "tool" || lone.BundlePath != "" || lone.BundleID != "" {
		t.Errorf("lone row = %+v", lone)
	}
	up := rowByKey(t, rows, "/Applications/Other.APP")
	if up.Name != "Other" {
		t.Errorf("upper-case bundle row = %+v", up)
	}
	// Largest first; Browser and Other tie at 1000 MB, so by name.
	want := []string{"/Applications/Browser.app", "/Applications/Other.APP", "pid:20", "/Applications/Alpha.app"}
	// pid:20 and Alpha tie at 100 MB: by name, "Alpha" sorts before "tool".
	want = []string{"/Applications/Browser.app", "/Applications/Other.APP", "/Applications/Alpha.app", "pid:20"}
	if got := keys(rows); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("order = %v, want %v", got, want)
	}
	// The same input in another order gives the same rows and keys.
	rev := make([]Process, len(procs))
	for i := range procs {
		rev[len(procs)-1-i] = procs[i]
	}
	if got := keys(buildRows(rev, 4096<<20, e)); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("reversed order = %v", got)
	}
}

func TestEmptyProcessList(t *testing.T) {
	if rows := buildRows(nil, 1<<30, testEnv(nil, nil, self{})); len(rows) != 0 {
		t.Errorf("rows = %v", rows)
	}
}

func TestNeverListIsCaseInsensitive(t *testing.T) {
	for _, id := range []string{"com.apple.finder", "COM.APPLE.FINDER", "com.apple.Dock", "com.apple.loginwindow",
		"com.apple.windowserver", "com.apple.SystemUIServer", "com.apple.controlcenter",
		"com.apple.NotificationCenterUI", "com.apple.spotlight", "com.apple.windowmanager", "DEV.KOUSHAMAD.PREEN"} {
		if !onNeverList(id) {
			t.Errorf("%s not on the list", id)
		}
	}
	if len(neverQuit) != 10 {
		t.Errorf("never list has %d entries", len(neverQuit))
	}
	for _, id := range []string{"", "com.apple.finder.extra", "com.apple.Safari"} {
		if onNeverList(id) {
			t.Errorf("%q wrongly on the list", id)
		}
	}
}

func TestQuittableRulesAndWhyNot(t *testing.T) {
	const mac = "/Contents/MacOS/"
	procs := []Process{
		p(100, "/Applications/Regular.app"+mac+"R", 10),
		p(101, "/Applications/Regular.app/Contents/Frameworks/H.app"+mac+"H", 10), // helper, not the main process
		p(110, "/Applications/Agent.app"+mac+"A", 10),
		p(120, "/System/Library/CoreServices/Finder.app"+mac+"Finder", 10),
		p(121, "/System/Library/CoreServices/Dock.app"+mac+"Dock", 10), // accessory and on the list: system wins
		p(130, "/Applications/Mystery.app"+mac+"M", 10),
		p(140, "/usr/bin/lone", 10),
		p(150, "/Applications/NoMain.app/Contents/Helpers/Only", 10), // nothing in Contents/MacOS
		p(160, "/Applications/Terminal.app"+mac+"Terminal", 10),      // the engine's parent
		p(170, "/Applications/Preen.app"+mac+"Preen", 10),            // not the engine's pid, but holds its executable
		p(171, "/Applications/Preen.app/Contents/Resources/engine", 10),
		p(180, "/usr/local/bin/preen-engine", 10), // the engine itself
	}
	ids := map[string]string{
		"/Applications/Regular.app":               "org.example.regular",
		"/Applications/Agent.app":                 "org.example.agent",
		"/System/Library/CoreServices/Finder.app": "COM.APPLE.FINDER",
		"/System/Library/CoreServices/Dock.app":   "com.apple.dock",
		"/Applications/Mystery.app":               "org.example.mystery",
	}
	kinds := map[int][2]bool{ // regular, known
		100: {true, true}, 101: {false, true}, 110: {false, true}, 120: {true, true}, 121: {false, true},
		160: {true, true}, 170: {true, true},
	}
	e := testEnv(ids, kinds, self{PID: 180, PPID: 160, Exe: "/Applications/Preen.app/Contents/Resources/engine"})
	rows := buildRows(procs, 16<<30, e)
	for _, c := range []struct {
		key       string
		quittable bool
		why       string
	}{
		{"/Applications/Regular.app", true, ""},
		{"/Applications/Agent.app", false, WhyBackground},
		{"/System/Library/CoreServices/Finder.app", false, WhySystem},
		{"/System/Library/CoreServices/Dock.app", false, WhySystem},
		{"/Applications/Mystery.app", false, WhyUnknown},
		{"pid:140", false, WhyNotApp},
		{"/Applications/NoMain.app", false, WhyUnknown},
		{"/Applications/Terminal.app", false, WhyPreen},
		{"/Applications/Preen.app", false, WhyPreen},
		{"pid:180", false, WhyPreen},
	} {
		r := rowByKey(t, rows, c.key)
		if r.Quittable != c.quittable || r.WhyNot != c.why {
			t.Errorf("%s: quittable %v why %q; want %v %q", c.key, r.Quittable, r.WhyNot, c.quittable, c.why)
		}
	}
}

func TestPreenOwnPIDInsideABundleRow(t *testing.T) {
	procs := []Process{
		p(1, "/Applications/Host.app/Contents/MacOS/Host", 10),
		p(2, "/Applications/Host.app/Contents/Helpers/engine", 10),
	}
	e := testEnv(nil, map[int][2]bool{1: {true, true}}, self{PID: 2, PPID: 999})
	rows := buildRows(procs, 1<<30, e)
	if rows[0].Quittable || rows[0].WhyNot != WhyPreen {
		t.Errorf("row = %+v", rows[0])
	}
}

// A helper bundle inside Contents/MacOS, with a lower pid, is not the main
// process: its kind must not decide the row.
func TestMainProcessIsNotANestedHelper(t *testing.T) {
	procs := []Process{
		p(5, "/Applications/Fox.app/Contents/MacOS/plugin-container.app/Contents/MacOS/plugin-container", 10),
		p(9, "/Applications/Fox.app/Contents/MacOS/fox", 10),
	}
	e := testEnv(map[string]string{"/Applications/Fox.app": "org.example.fox"}, map[int][2]bool{5: {false, true}, 9: {true, true}}, self{PID: 1})
	rows := buildRows(procs, 1<<30, e)
	if !rows[0].Quittable {
		t.Errorf("row = %+v", rows[0])
	}
}

// An app whose own process is not running, while a helper inside its bundle
// is, gets its own reason. Every other cause keeps "unknown".
func TestHelperOnlyRowHasItsOwnReason(t *testing.T) {
	const mac = "/Contents/MacOS/"
	procs := []Process{
		p(200, "/Applications/Widget.app/Contents/PlugIns/W.appex"+mac+"W", 10),
		p(201, "/Applications/Helper.app/Contents/Frameworks/H.app"+mac+"H", 10),
		p(210, "/Applications/Mystery.app"+mac+"M", 10),
		p(220, "/Applications/NoId.app/Contents/Helpers/Only", 10),
	}
	ids := map[string]string{
		"/Applications/Widget.app":  "org.example.widget",
		"/Applications/Helper.app":  "org.example.helper",
		"/Applications/Mystery.app": "org.example.mystery",
	}
	kinds := map[int][2]bool{210: {true, false}}
	rows := buildRows(procs, 16<<30, testEnv(ids, kinds, self{PID: 900}))
	for key, want := range map[string]string{
		"/Applications/Widget.app":  WhyHelperOnly,
		"/Applications/Helper.app":  WhyHelperOnly,
		"/Applications/Mystery.app": WhyUnknown, // its kind cannot be read
		"/Applications/NoId.app":    WhyUnknown, // its identifier cannot be read
	} {
		if r := rowByKey(t, rows, key); r.Quittable || r.WhyNot != want {
			t.Errorf("%s: quittable %v why %q; want %q", key, r.Quittable, r.WhyNot, want)
		}
	}
}
