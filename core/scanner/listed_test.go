//go:build preentest

package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
)

// ---- helpers -------------------------------------------------------------

func builtin(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func scanModules(t *testing.T, sc *Scanner, mods ...string) *Session {
	t.Helper()
	s, err := sc.Scan(context.Background(), mods, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.State() != Finished {
		t.Fatalf("state = %v", s.State())
	}
	return s
}

// installTool writes a fake tool at the catalogue's absolute candidate path,
// below the fake home, where a test build looks for binaries.
func installTool(t *testing.T, home, candidate, body string) {
	t.Helper()
	p := filepath.Join(home, candidate)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFixture(t *testing.T, dir, name, text string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func recordedText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "catalogue", "testdata", "tools", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// jsonPath is a path as simctl prints it: slashes escaped.
func jsonPath(p string) string { return strings.ReplaceAll(p, "/", `\/`) }

// xcrunTool installs a fake xcrun that answers the two lists from files and
// logs each call. It returns the call log path.
func xcrunTool(t *testing.T, home, devices, runtimes string) string {
	t.Helper()
	fx := filepath.Join(home, "fixtures")
	d := writeFixture(t, fx, "devices.json", devices)
	r := writeFixture(t, fx, "runtimes.json", runtimes)
	log := filepath.Join(fx, "xcrun.log")
	installTool(t, home, "/usr/bin/xcrun", fmt.Sprintf(`echo "$*" >> '%s'
case "$*" in
  *"runtime list"*) cat '%s';;
  *"list -j devices"*) cat '%s';;
  *) exit 9;;
esac
`, log, r, d))
	return log
}

func callCount(t *testing.T, log, substr string) int {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		return 0
	}
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, substr) {
			n++
		}
	}
	return n
}

func onDisk(t *testing.T, p string) int64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		t.Fatal(err)
	}
	return st.Blocks * 512
}

func itemsOf(s *Session, rule string) []Item {
	var out []Item
	for _, it := range s.Items() {
		if it.RuleID == rule {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func notesOf(s *Session, rule, reason string) []RuleNote {
	var out []RuleNote
	for _, n := range s.Notes() {
		if n.RuleID == rule && n.Reason == reason {
			out = append(out, n)
		}
	}
	return out
}

func rawDevices(home string, devs ...[4]string) string {
	// each dev: udid, name, isAvailable (true/false), dataPath
	var parts []string
	for _, d := range devs {
		parts = append(parts, fmt.Sprintf(`{"dataPath": %q, "udid": %q, "isAvailable": %s, "state": "Shutdown", "name": %q}`,
			d[3], d[0], d[2], d[1]))
	}
	return `{"devices": {"com.apple.CoreSimulator.SimRuntime.iOS-26-5": [` + strings.Join(parts, ",") + `]}}`
}

const (
	udidA = "A1B2C3D4-0000-4000-8000-000000000001" // available in the recorded file
	udidB = "A1B2C3D4-0000-4000-8000-000000000002" // unavailable
)

// ---- simulator devices -----------------------------------------------------

func TestSimulatorDevicesAvailableAndUnavailable(t *testing.T) {
	home := fakeHome(t)
	devs := strings.ReplaceAll(recordedText(t, "simctl-devices-unavailable.json"), jsonPath("/Users/tester"), jsonPath(home))
	log := xcrunTool(t, home, devs, recordedText(t, "simctl-runtime-list.json"))
	devRoot := filepath.Join(home, "Library/Developer/CoreSimulator/Devices")
	mkfile(t, filepath.Join(devRoot, udidA, "data/Library/a.bin"), 9000)
	mkfile(t, filepath.Join(devRoot, udidB, "data/Library/b.bin"), 3000)

	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")

	un := itemsOf(s, "developer.simulators.unavailable")
	if len(un) != 1 {
		t.Fatalf("unavailable items: %+v", un)
	}
	u := un[0]
	if u.Path != filepath.Join(devRoot, udidB) {
		t.Errorf("path %q is not the device folder", u.Path)
	}
	if u.Value != udidB || u.Label != "Old iPhone" || u.Module != "developer" || u.Group != "simulators" {
		t.Errorf("item %+v", u)
	}
	if want := []string{"--no-cache", "simctl", "delete", udidB}; !reflect.DeepEqual(u.Command, want) {
		t.Errorf("command %v, want %v", u.Command, want)
	}
	if u.Preselected || u.Risk != catalogue.RiskSafe || u.Remove != catalogue.RemoveCommand {
		t.Errorf("an unavailable simulator is safe and not preselected: %+v", u)
	}
	if u.SizeOnDisk < 3000 || u.NominalSize != 3000 {
		t.Errorf("size is measured by walking: on disk %d, nominal %d", u.SizeOnDisk, u.NominalSize)
	}
	if u.Identity.Type != unix.S_IFDIR || u.Identity.Ino == 0 {
		t.Errorf("identity %+v", u.Identity)
	}

	av := itemsOf(s, "developer.simulators.available")
	if len(av) != 1 || av[0].Value != udidA || av[0].Preselected || av[0].Risk != catalogue.RiskReview {
		t.Fatalf("available items: %+v", av)
	}
	if want := time.Date(2026, 11, 13, 21, 5, 40, 0, time.UTC); !av[0].LastUsed.Equal(want) {
		t.Errorf("last used %v, want the record's lastBootedAt %v", av[0].LastUsed, want)
	}
	if !u.LastUsed.After(time.Now().Add(-time.Hour)) {
		// no lastBootedAt in the record: the normal rule, the folder's newest file
		t.Errorf("fallback last used %v", u.LastUsed)
	}

	if n := callCount(t, log, "list -j devices"); n != 1 {
		t.Errorf("the devices list ran %d times for two entries, want once", n)
	}
	if n := callCount(t, log, "runtime list"); n != 1 {
		t.Errorf("the runtime list ran %d times, want once", n)
	}
}

func TestSimulatorDeviceRecordsRefused(t *testing.T) {
	home := fakeHome(t)
	devRoot := filepath.Join(home, "Library/Developer/CoreSimulator/Devices")
	mkfile(t, filepath.Join(devRoot, udidA, "data/x"), 10)
	mkfile(t, filepath.Join(home, "Documents/data/x"), 10)
	other := "A1B2C3D4-0000-4000-8000-0000000000FF"
	mkfile(t, filepath.Join(devRoot, other, "data/x"), 10)
	body := rawDevices(home,
		[4]string{udidA, "elsewhere", "false", filepath.Join(home, "Documents/data")},            // not under Devices
		[4]string{udidB, "wrong id", "false", filepath.Join(devRoot, other, "data")},             // folder is another device's
		[4]string{"not-a-uuid", "bad id", "false", filepath.Join(devRoot, "not-a-uuid", "data")}, // fails the pattern
		[4]string{other, "no data leaf", "false", filepath.Join(devRoot, other, "data/deeper")},  // wrong depth
		[4]string{"A1B2C3D4-0000-4000-8000-0000000000EE", "gone", "false", filepath.Join(devRoot, "A1B2C3D4-0000-4000-8000-0000000000EE", "data")},
	)
	xcrunTool(t, home, body, `{}`)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	if got := itemsOf(s, "developer.simulators.unavailable"); len(got) != 0 {
		t.Fatalf("items %+v", got)
	}
	if n := len(notesOf(s, "developer.simulators.unavailable", ReasonUnexpectedPath)); n != 3 {
		t.Errorf("%d unexpected-path notes, want 3: %+v", n, s.Notes())
	}
	if len(notesOf(s, "developer.simulators.unavailable", ReasonBadValue)) != 1 {
		t.Errorf("no bad-value note for the id that fails the pattern: %+v", s.Notes())
	}
	if len(notesOf(s, "developer.simulators.unavailable", ReasonNotFound)) != 1 {
		t.Errorf("no not-found note for the device whose folder is gone: %+v", s.Notes())
	}
}

func TestSimulatorDeviceThroughALink(t *testing.T) {
	home := fakeHome(t)
	devRoot := filepath.Join(home, "Library/Developer/CoreSimulator/Devices")
	mkfile(t, filepath.Join(home, "Elsewhere/data/x"), 10)
	symlink(t, filepath.Join(home, "Elsewhere"), filepath.Join(devRoot, udidB))
	xcrunTool(t, home, rawDevices(home, [4]string{udidB, "linked", "false", filepath.Join(devRoot, udidB, "data")}), `{}`)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	if len(itemsOf(s, "developer.simulators.unavailable")) != 0 || len(notesOf(s, "developer.simulators.unavailable", ReasonLink)) != 1 {
		t.Errorf("items %+v notes %+v", s.Items(), s.Notes())
	}
}

// runtimeCatalogue is the developer module reduced to the runtimes entry,
// with its outside_root set to a folder of the test.
func runtimeCatalogue(t *testing.T, root string) *catalogue.Catalogue {
	t.Helper()
	tools, err := os.ReadFile(filepath.Join("..", "catalogue", "entries", "tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := fstest.MapFS{
		"modules.yaml": {Data: []byte("modules:\n  - id: developer\n    title: Dev\n    summary: Test module.\ngroups:\n  - id: simulators\n    title: Sims\n    module: developer\n")},
		"tools.yaml":   {Data: tools},
		"e.yaml": {Data: []byte(`- id: developer.simulators.runtimes
  module: developer
  group: simulators
  title: Simulator runtimes
  risk: review
  remove: command
  tool: xcrun
  args: ["--no-cache", "simctl", "runtime", "delete", "{value}"]
  value_from: identifier
  value_pattern: "^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$"
  outside_root: ` + root + `
  list: {tool: xcrun, name: runtimes}
`)},
	}
	c, err := catalogue.Load(m, allowAll())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ---- simulator runtimes ----------------------------------------------------

func TestSimulatorRuntimesOutsideTheHomeAreOnlyStatted(t *testing.T) {
	home := fakeHome(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt := strings.ReplaceAll(recordedText(t, "simctl-runtime-list.json"),
		jsonPath("/Library/Developer/CoreSimulator/Volumes")+`\/`, jsonPath(outside)+`\/`)
	xcrunTool(t, home, `{"devices": {}}`, rt)
	for _, d := range []string{"iOS_22F77", "iOS_22E238", "iOS_23F77"} {
		mkfile(t, filepath.Join(outside, d, "inside"), 10)
	}
	// watchOS_23T570 is left out: its folder is gone.
	// The folder of iOS 18.4 cannot be opened at all: it must still be listed.
	locked := filepath.Join(outside, "iOS_22E238")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	s := scanModules(t, &Scanner{Catalogue: runtimeCatalogue(t, outside)}, "developer")
	got := itemsOf(s, "developer.simulators.runtimes")
	if len(got) != 3 {
		t.Fatalf("%d runtime items: %+v", len(got), got)
	}
	byLabel := map[string]Item{}
	for _, it := range got {
		byLabel[it.Label] = it
	}
	it := byLabel["iOS 18.5"]
	if it.Path != filepath.Join(outside, "iOS_22F77") || it.Value != "12D92CFD-F541-4C17-92B7-8BF97C2671D0" {
		t.Fatalf("iOS 18.5: %+v", it)
	}
	if it.SizeOnDisk != 8837333817 || it.NominalSize != 8837333817 {
		t.Errorf("size %d / %d, want what the tool reported", it.SizeOnDisk, it.NominalSize)
	}
	if want := []string{"--no-cache", "simctl", "runtime", "delete", it.Value}; !reflect.DeepEqual(it.Command, want) {
		t.Errorf("command %v", it.Command)
	}
	if it.Preselected || it.Risk != catalogue.RiskReview || it.Partial || !it.SizeFromTool || it.ToolRefuses {
		t.Errorf("flags %+v", it)
	}
	if it.Identity.Type != unix.S_IFDIR || it.Identity.Ino == 0 {
		t.Errorf("identity %+v", it.Identity)
	}
	if lk, ok := byLabel["iOS 18.4"]; !ok || lk.Path != locked {
		t.Errorf("the folder that cannot be opened is not listed: %+v", byLabel)
	}
	if want := time.Date(2026, 11, 13, 21, 5, 41, 0, time.UTC); !byLabel["iOS 26.5"].LastUsed.Equal(want) {
		t.Errorf("last used %v, want lastUsedAt %v", byLabel["iOS 26.5"].LastUsed, want)
	}
	sz := notesOf(s, "developer.simulators.runtimes", ReasonSizeFromTool)
	if len(sz) != 3 {
		t.Errorf("%d size-from-tool notes, want 3: %+v", len(sz), s.Notes())
	}
	if nf := notesOf(s, "developer.simulators.runtimes", ReasonNotFound); len(nf) != 1 || !strings.HasSuffix(nf[0].Path, "watchOS_23T570") {
		t.Errorf("not-found notes %+v", nf)
	}
	// Nothing was walked or measured inside an outside folder.
	for _, it := range got {
		if it.Group != "simulators" || it.Remove != catalogue.RemoveCommand {
			t.Errorf("item %+v", it)
		}
	}
}

func TestSimulatorRuntimeRefusals(t *testing.T) {
	home := fakeHome(t)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	mkfile(t, filepath.Join(outside, "real/x"), 1)
	symlink(t, filepath.Join(outside, "real"), filepath.Join(outside, "link"))
	run := func(id, path string) string {
		return fmt.Sprintf(`{"identifier": %q, "build": "1", "version": "1.0", "runtimeIdentifier": "x.y.iOS-1-0", "sizeBytes": 5, "mountPath": %q, "path": %q}`, id, path, path)
	}
	rts := `{` +
		`"11111111-1111-1111-1111-111111111111": ` + run("11111111-1111-1111-1111-111111111111", home) + `,` +
		`"22222222-2222-2222-2222-222222222222": ` + run("22222222-2222-2222-2222-222222222222", filepath.Dir(home)) + `,` +
		`"33333333-3333-3333-3333-333333333333": ` + run("33333333-3333-3333-3333-333333333333", filepath.Join(outside, "link")) + `,` +
		`"44444444-4444-4444-4444-444444444444": ` + run("44444444-4444-4444-4444-444444444444", filepath.Join(outside, "real")) + `}`
	xcrunTool(t, home, `{"devices": {}}`, rts)
	s := scanModules(t, &Scanner{Catalogue: runtimeCatalogue(t, outside)}, "developer")
	got := itemsOf(s, "developer.simulators.runtimes")
	if len(got) != 1 || got[0].Path != filepath.Join(outside, "real") {
		t.Fatalf("items %+v", got)
	}
	if n := len(notesOf(s, "developer.simulators.runtimes", ReasonProtected)); n != 2 {
		t.Errorf("%d protected notes (the home, and the folder that holds it), want 2", n)
	}
	if len(notesOf(s, "developer.simulators.runtimes", ReasonLink)) != 1 {
		t.Errorf("link not noted: %+v", s.Notes())
	}
}

// ---- tools that are missing or fail ---------------------------------------

func TestToolMissingGivesANoteAndWalkedEntriesStay(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, ".npm/_cacache/x"), 500)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	for _, rule := range []string{"developer.simulators.unavailable", "developer.simulators.available", "developer.simulators.runtimes"} {
		if n := notesOf(s, rule, ReasonToolMissing); len(n) != 1 || n[0].Path != "/usr/bin/xcrun" {
			t.Errorf("%s: tool-missing notes %+v", rule, n)
		}
		if len(itemsOf(s, rule)) != 0 {
			t.Errorf("%s offered items", rule)
		}
	}
	if npm := itemsOf(s, "developer.packages.npm"); len(npm) != 1 || !npm[0].Preselected {
		t.Errorf("a walked entry changed: %+v", npm)
	}
	m := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	if n := notesOf(m, "ai.ollama.models", ReasonToolMissing); len(n) != 1 {
		t.Errorf("ollama notes %+v", m.Notes())
	}
}

func TestToolFailures(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, ".npm/_cacache/x"), 500)
	cases := map[string]struct{ body, want string }{
		"exit":     {"echo boom >&2\nexit 3\n", "exit status 3"},
		"bad json": {"echo 'not json'\n", "not JSON"},
		"cut":      {"echo '{\"devices\": {\"a\": [{\"udid\": \"x\"}]}}'\n", "absolute path"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			installTool(t, home, "/usr/bin/xcrun", c.body)
			s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
			n := notesOf(s, "developer.simulators.available", ReasonToolFailed)
			if len(n) != 1 || !strings.Contains(n[0].Detail, c.want) {
				t.Fatalf("notes %+v, want detail with %q", s.Notes(), c.want)
			}
			if len(itemsOf(s, "developer.simulators.available")) != 0 {
				t.Error("a failed list gave items")
			}
			if len(itemsOf(s, "developer.packages.npm")) != 1 {
				t.Error("a failed list changed a walked entry")
			}
		})
	}
}

// A catalogue of its own, with a tool whose timeout is short.
func timeoutCatalogue(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	m := fstest.MapFS{
		"modules.yaml": {Data: []byte("modules:\n  - id: dev\n    title: Dev\n    summary: Test module.\ngroups:\n  - id: g\n    title: G\n    module: dev\n")},
		"tools.yaml": {Data: []byte(`tools:
  - id: slow
    binaries: ["/opt/slow/tool"]
    lists:
      - name: things
        args: ["list"]
        parse: json
        field: things
        fields: [id, path]
        path_field: path
    timeout: 1s
`)},
		"e.yaml": {Data: []byte(`- id: dev.slow
  module: dev
  group: g
  title: Slow things
  risk: review
  remove: command
  tool: slow
  args: ["rm", "{value}"]
  value_from: id
  value_pattern: "^[a-z]+$"
  list: {tool: slow, name: things}
`)},
	}
	c, err := catalogue.Load(m, allowAll())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestToolTimeout(t *testing.T) {
	home := fakeHome(t)
	installTool(t, home, "/opt/slow/tool", "sleep 30\n")
	start := time.Now()
	s := scanModules(t, &Scanner{Catalogue: timeoutCatalogue(t)}, "dev")
	if time.Since(start) > 20*time.Second {
		t.Error("the scan waited for the tool")
	}
	n := notesOf(s, "dev.slow", ReasonToolFailed)
	if len(n) != 1 || !strings.Contains(n[0].Detail, "timed out") {
		t.Errorf("notes %+v", s.Notes())
	}
	if len(s.Items()) != 0 {
		t.Error("items from a timed out list")
	}
}

func TestOllamaFailureSaysTheServerMustRun(t *testing.T) {
	home := fakeHome(t)
	installTool(t, home, "/Applications/Ollama.app/Contents/Resources/ollama",
		"echo 'Error: could not connect to ollama server' >&2\nexit 1\n")
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	n := notesOf(s, "ai.ollama.models", ReasonToolFailed)
	if len(n) != 1 || !strings.Contains(n[0].Detail, "server must be running") {
		t.Errorf("notes %+v", s.Notes())
	}
}

// ---- Ollama models ---------------------------------------------------------

func hex64(c string) string { return strings.Repeat(c, 64) }

type ollamaFS struct {
	home string
}

func (o ollamaFS) manifest(t *testing.T, rel string, cfg string, layers ...string) string {
	t.Helper()
	type ref struct {
		Digest string `json:"digest"`
	}
	doc := struct {
		Config ref   `json:"config"`
		Layers []ref `json:"layers"`
	}{Config: ref{"sha256:" + cfg}}
	for _, l := range layers {
		doc.Layers = append(doc.Layers, ref{"sha256:" + l})
	}
	b, _ := json.Marshal(doc)
	base := ".ollama/models/manifests/registry.ollama.ai"
	if strings.HasPrefix(rel, "hf.co/") {
		base = ".ollama/models/manifests" // a model of another host
	}
	p := filepath.Join(o.home, base, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (o ollamaFS) blob(t *testing.T, hex string, size int) string {
	t.Helper()
	p := filepath.Join(o.home, ".ollama/models/blobs/sha256-"+hex)
	mkfile(t, p, size)
	return p
}

func ollamaTool(t *testing.T, home, table string) {
	t.Helper()
	f := writeFixture(t, filepath.Join(home, "fixtures"), "ollama.txt", table)
	installTool(t, home, "/Applications/Ollama.app/Contents/Resources/ollama", fmt.Sprintf("cat '%s'\n", f))
}

func ollamaTable(names ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-61s%-16s%-10s%s\n", "NAME", "ID", "SIZE", "MODIFIED")
	for _, n := range names {
		fmt.Fprintf(&b, "%-61s%-16s%-10s%s\n", n, "0123456789ab", "1.0 GB", "7 days ago")
	}
	return b.String()
}

func TestOllamaModelsShareBlobs(t *testing.T) {
	home := fakeHome(t)
	ollamaTool(t, home, recordedText(t, "ollama-list.txt"))
	o := ollamaFS{home}
	cfg, shared, a1, b1 := hex64("c"), hex64("d"), hex64("1"), hex64("2")
	mA := o.manifest(t, "example/llama3/8b-q4", cfg, shared, a1)
	mB := o.manifest(t, "library/nomic-embed-text/latest", cfg, shared, b1)
	pc, ps := o.blob(t, cfg, 5000), o.blob(t, shared, 20000)
	pa, pb := o.blob(t, a1, 30000), o.blob(t, b1, 10000)
	tA := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	tB := time.Date(2026, 6, 2, 11, 0, 0, 0, time.UTC)
	if err := os.Chtimes(mA, tA, tA); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(mB, tB, tB); err != nil {
		t.Fatal(err)
	}

	sc := &Scanner{Catalogue: builtin(t), Owners: fakeOwners(map[string]string{"com.electron.ollama": "Ollama"})}
	s := scanModules(t, sc, "ai-models")
	got := itemsOf(s, "ai.ollama.models")
	if len(got) != 2 {
		t.Fatalf("items %+v (notes %+v)", got, s.Notes())
	}
	byValue := map[string]Item{}
	for _, it := range got {
		byValue[it.Value] = it
	}
	a := byValue["example/llama3:8b-q4"]
	b := byValue["nomic-embed-text:latest"]
	if a.Path != mA || b.Path != mB {
		t.Errorf("paths %q %q", a.Path, b.Path)
	}
	if a.SizeOnDisk != onDisk(t, pa) || a.NominalSize != 30000 {
		t.Errorf("model A size %d/%d, want %d/30000 (only the blob nobody else uses)", a.SizeOnDisk, a.NominalSize, onDisk(t, pa))
	}
	if b.SizeOnDisk != onDisk(t, pb) || b.NominalSize != 10000 {
		t.Errorf("model B size %d/%d", b.SizeOnDisk, b.NominalSize)
	}
	sh := notesOf(s, "ai.ollama.models", ReasonSharedBlobs)
	if len(sh) != 1 || sh[0].Bytes != onDisk(t, pc)+onDisk(t, ps) || !strings.HasPrefix(sh[0].Detail, "2 blobs") {
		t.Errorf("shared-blobs notes %+v", sh)
	}
	if !a.LastUsed.Equal(tA) || !b.LastUsed.Equal(tB) {
		t.Errorf("last used %v %v, want the manifests' times", a.LastUsed, b.LastUsed)
	}
	if want := []string{"rm", "nomic-embed-text:latest"}; !reflect.DeepEqual(b.Command, want) {
		t.Errorf("command %v", b.Command)
	}
	if a.Label != a.Value || a.Preselected || a.Risk != catalogue.RiskNeverAuto || a.Partial {
		t.Errorf("item A %+v", a)
	}
	// The Ollama app runs, and that is expected: the server has to run for
	// ollama rm. Nothing is blocked.
	if a.Blocked != "" || b.Blocked != "" {
		t.Errorf("blocked by its own server: %q %q", a.Blocked, b.Blocked)
	}
	if len(notesOf(s, "ai.ollama.models", ReasonStoredTwice)) != 0 {
		t.Error("two models that share a blob are not the same thing stored twice")
	}
}

func TestNeedsRunningDoesNotBlockButOtherEntriesStillDo(t *testing.T) {
	home := fakeHome(t)
	ollamaTool(t, home, ollamaTable("solo:latest"))
	o := ollamaFS{home}
	o.manifest(t, "library/solo/latest", hex64("c"), hex64("1"))
	o.blob(t, hex64("c"), 100)
	o.blob(t, hex64("1"), 100)
	mkfile(t, filepath.Join(home, ".lmstudio/models/pub/m/model.gguf"), 100)
	sc := &Scanner{Catalogue: builtin(t), Owners: fakeOwners(map[string]string{
		"com.electron.ollama": "Ollama", "ai.elementlabs.lmstudio": "LM Studio"})}
	s := scanModules(t, sc, "ai-models")
	ol := itemsOf(s, "ai.ollama.models")
	lm := itemsOf(s, "ai.lmstudio.models")
	if len(ol) != 1 || ol[0].Blocked != "" {
		t.Errorf("ollama %+v", ol)
	}
	if len(lm) != 1 || lm[0].Blocked != BlockedOwnerRunning || lm[0].BlockedBy != "LM Studio" {
		t.Errorf("lm studio %+v", lm)
	}
}

func TestOllamaNamesThatEscapeAreRefused(t *testing.T) {
	home := fakeHome(t)
	names := []string{
		"good:latest",
		"a/../b:latest",  // a dotted segment
		"x:../../../etc", // a tag that climbs
		"x:..",           // a tag that is ..
		"a/b/c:tag",      // too many parts for the registry folder
		"-flag:latest",   // would pass for an option; the pattern refuses it
		"a/b/c/d",        // too many parts
	}
	ollamaTool(t, home, ollamaTable(names...))
	o := ollamaFS{home}
	o.manifest(t, "library/good/latest", hex64("c"), hex64("1"))
	o.blob(t, hex64("c"), 10)
	o.blob(t, hex64("1"), 10)
	// A file that a climbing name could reach must stay untouched and unlisted.
	mkfile(t, filepath.Join(home, ".ollama/models/etc"), 1)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	got := itemsOf(s, "ai.ollama.models")
	if len(got) != 1 || got[0].Value != "good:latest" {
		t.Fatalf("items %+v", got)
	}
	if n := len(notesOf(s, "ai.ollama.models", ReasonBadValue)); n != len(names)-1 {
		t.Errorf("%d bad-value notes, want %d: %+v", n, len(names)-1, s.Notes())
	}
}

func TestManifestRel(t *testing.T) {
	ok := map[string]string{
		"nomic-embed-text":      "library/nomic-embed-text/latest",
		"nomic-embed-text:v1.5": "library/nomic-embed-text/v1.5",
		"ns/model":              "ns/model/latest",
		"ns/model:tag":          "ns/model/tag",
	}
	for name, want := range ok {
		rel, good := manifestRel(name)
		if !good || filepath.Join(rel[len(manifestsBase)+1:]...) != want {
			t.Errorf("%q -> %v %v, want %s", name, rel, good, want)
		}
	}
	for _, name := range []string{"", ":", "a:", ":b", "/m", "ns/", "a/b/c", "a/../b", "..", "a:..", "a:b/c", "a\\b", "a\x00b", "a::b"} {
		if rel, good := manifestRel(name); good {
			t.Errorf("%q was accepted: %v", name, rel)
		}
	}
}

func TestOllamaManifestProblems(t *testing.T) {
	home := fakeHome(t)
	ollamaTool(t, home, ollamaTable("missing:latest", "badjson:latest", "linked:latest", "big:latest", "ok:latest", "digest:latest"))
	o := ollamaFS{home}
	o.manifest(t, "library/ok/latest", hex64("c"), hex64("1"))
	o.blob(t, hex64("c"), 10)
	o.blob(t, hex64("1"), 10)
	// not valid JSON
	p := filepath.Join(home, ".ollama/models/manifests/registry.ollama.ai/library/badjson/latest")
	mkfile(t, p, 0)
	if err := os.WriteFile(p, []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	// a link in place of the manifest
	target := filepath.Join(home, "elsewhere-manifest")
	mkfile(t, target, 10)
	symlink(t, target, filepath.Join(home, ".ollama/models/manifests/registry.ollama.ai/library/linked/latest"))
	// larger than the limit
	mkfile(t, filepath.Join(home, ".ollama/models/manifests/registry.ollama.ai/library/big/latest"), maxManifest+1)
	// a digest that is not sha256 hex
	o.manifest(t, "library/digest/latest", hex64("c"), hex64("1"))
	if err := os.WriteFile(filepath.Join(home, ".ollama/models/manifests/registry.ollama.ai/library/digest/latest"),
		[]byte(`{"config":{"digest":"sha256:../../x"},"layers":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	byValue := map[string]Item{}
	for _, it := range itemsOf(s, "ai.ollama.models") {
		byValue[it.Value] = it
	}
	if len(byValue) != 4 {
		t.Fatalf("items %v", byValue)
	}
	// The blobs of the unreadable manifests are not known, so no size is sure.
	if it := byValue["ok:latest"]; !it.Partial || it.NominalSize != 20 {
		t.Errorf("ok %+v", it)
	}
	for _, name := range []string{"badjson:latest", "big:latest", "digest:latest"} {
		if !byValue[name].Partial {
			t.Errorf("%s is not partial", name)
		}
	}
	if len(notesOf(s, "ai.ollama.models", ReasonNotFound)) != 1 || len(notesOf(s, "ai.ollama.models", ReasonLink)) != 1 {
		t.Errorf("notes %+v", s.Notes())
	}
	if n := len(notesOf(s, "ai.ollama.models", ReasonUnreadable)); n != 4 {
		t.Errorf("%d unreadable notes, want 4: %+v", n, s.Notes())
	}
}

func TestOllamaWithoutBlobsFolderIsPartial(t *testing.T) {
	home := fakeHome(t)
	ollamaTool(t, home, ollamaTable("ok:latest"))
	ollamaFS{home}.manifest(t, "library/ok/latest", hex64("c"), hex64("1"))
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	got := itemsOf(s, "ai.ollama.models")
	if len(got) != 1 || !got[0].Partial {
		t.Errorf("items %+v notes %+v", got, s.Notes())
	}
}

// ---- stored twice ------------------------------------------------------------

func TestStoredTwice(t *testing.T) {
	home := fakeHome(t)
	ollamaTool(t, home, ollamaTable("m:latest"))
	o := ollamaFS{home}
	same := hex64("e")
	o.manifest(t, "library/m/latest", hex64("c"), same)
	o.blob(t, hex64("c"), 10)
	o.blob(t, same, 10)
	// The same content-hash name in a Hugging Face repository.
	hf := filepath.Join(home, ".cache/huggingface/hub/models--org--name")
	mkfile(t, filepath.Join(hf, "blobs", same), 10)
	mkfile(t, filepath.Join(home, ".cache/huggingface/hub/models--org--other/blobs", hex64("9")), 10)
	// The same big file name and size in two LM Studio folders.
	big := func(p string, size int64) {
		mkfile(t, p, 0)
		if err := os.Truncate(p, size); err != nil {
			t.Fatal(err)
		}
	}
	big(filepath.Join(home, ".lmstudio/models/pub1/m/model.gguf"), StoredTwiceMin+1)
	big(filepath.Join(home, ".cache/lm-studio/models/pub2/m/model.gguf"), StoredTwiceMin+1)
	// Same name, same size, but not above the limit: left alone.
	big(filepath.Join(home, ".lmstudio/models/pub3/m/small.gguf"), StoredTwiceMin)
	big(filepath.Join(home, ".cache/lm-studio/models/pub4/m/small.gguf"), StoredTwiceMin)
	// Same name, different size.
	big(filepath.Join(home, ".lmstudio/models/pub5/m/other.gguf"), StoredTwiceMin+5)
	big(filepath.Join(home, ".cache/lm-studio/models/pub6/m/other.gguf"), StoredTwiceMin+6)

	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	twice := map[string]RuleNote{}
	for _, n := range s.Notes() {
		if n.Reason == ReasonStoredTwice {
			twice[filepath.Base(n.Path)] = n
		}
	}
	var got []string
	for k := range twice {
		got = append(got, k)
	}
	sort.Strings(got)
	want := []string{"latest", "models--org--name", "pub1", "pub2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stored-twice on %v, want %v", got, want)
	}
	if n := twice["pub1"]; n.RuleID != "ai.lmstudio.models" || !strings.Contains(n.Detail, "pub2") {
		t.Errorf("note %+v", n)
	}
	if n := twice["latest"]; n.RuleID != "ai.ollama.models" || !strings.Contains(n.Detail, "models--org--name") {
		t.Errorf("note %+v", n)
	}
}

// ---- device support -------------------------------------------------------

func TestDeviceSupportKeepsTheNewestPerPlatform(t *testing.T) {
	home := fakeHome(t)
	x := filepath.Join(home, "Library/Developer/Xcode")
	for _, d := range []string{
		"iOS DeviceSupport/16.4 (20E247)", "iOS DeviceSupport/17.0 (21A329)", "iOS DeviceSupport/17.9 (21Gx)",
		"iOS DeviceSupport/17.10 (21Hy)", "iOS DeviceSupport/junk",
		"watchOS DeviceSupport/9.4 (20T572)", "watchOS DeviceSupport/10.5 (21T575)", "watchOS DeviceSupport/10.0 (21R355)",
		"tvOS DeviceSupport/17.2 (21K1)",
	} {
		mkfile(t, filepath.Join(x, d, "Symbols/lib"), 100)
	}
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	got := itemsOf(s, "developer.xcode.device-support")
	if len(got) != 9 {
		t.Fatalf("%d items: %v", len(got), rels(home, got))
	}
	notSelected := []string{}
	for _, it := range got {
		if !it.Preselected {
			r, _ := filepath.Rel(x, it.Path)
			notSelected = append(notSelected, r)
		}
		if it.Risk != catalogue.RiskSafe || it.Remove != catalogue.RemoveDelete {
			t.Errorf("item %+v", it)
		}
	}
	want := []string{"iOS DeviceSupport/17.10 (21Hy)", "iOS DeviceSupport/junk", "tvOS DeviceSupport/17.2 (21K1)", "watchOS DeviceSupport/10.5 (21T575)"}
	sort.Strings(notSelected)
	if !reflect.DeepEqual(notSelected, want) {
		t.Errorf("not preselected: %v, want %v", notSelected, want)
	}
}

func TestVersionOrder(t *testing.T) {
	v := func(s string) []int { x, ok := versionOf(s); _ = ok; return x }
	if x, ok := versionOf("iPhone15,2 17.5 (21F79)"); !ok || !reflect.DeepEqual(x, []int{17, 5}) {
		t.Errorf("device-prefixed name: %v %v", x, ok)
	}
	if _, ok := versionOf("junk (1)"); ok {
		t.Error("junk has a version")
	}
	if cmpVersion(v("17.10"), true, v("17.9"), true) <= 0 || cmpVersion(v("18"), true, v("17.99"), true) <= 0 ||
		cmpVersion(v("17.0"), true, v("17"), true) != 0 || cmpVersion(nil, false, v("0.1"), true) >= 0 {
		t.Error("version order is wrong")
	}
}

func TestDeviceSupportTiesAreAllKept(t *testing.T) {
	home := fakeHome(t)
	x := filepath.Join(home, "Library/Developer/Xcode/iOS DeviceSupport")
	for _, d := range []string{"iPhone15,2 17.5 (21F79)", "iPhone14,1 17.5 (21F79)", "16.0 (20A1)"} {
		mkfile(t, filepath.Join(x, d, "f"), 10)
	}
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	for _, it := range itemsOf(s, "developer.xcode.device-support") {
		if want := strings.HasPrefix(filepath.Base(it.Path), "16."); it.Preselected != want {
			t.Errorf("%s preselected = %v", filepath.Base(it.Path), it.Preselected)
		}
	}
}

// ---- preselect: false and markers -------------------------------------------

func TestGradleIsSafeButNotPreselected(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, ".gradle/caches/x"), 100)
	mkfile(t, filepath.Join(home, ".npm/_cacache/x"), 100)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	g := itemsOf(s, "developer.packages.gradle")
	n := itemsOf(s, "developer.packages.npm")
	if len(g) != 1 || g[0].Risk != catalogue.RiskSafe || g[0].Preselected {
		t.Errorf("gradle %+v", g)
	}
	if len(n) != 1 || !n[0].Preselected {
		t.Errorf("npm %+v", n)
	}
	grp := map[string]GroupSummary{}
	for _, gs := range s.Groups() {
		grp[gs.ID] = gs
	}
	if pc := grp["package-caches"]; pc.Items != 2 || pc.Selected != 1 {
		t.Errorf("group %+v", pc)
	}
}

func TestGoModuleCacheItemCarriesItsCommand(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "go/pkg/mod/x/y"), 100)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	g := itemsOf(s, "developer.packages.go-modules")
	if len(g) != 1 || g[0].Remove != catalogue.RemoveCommand || g[0].Value != "" ||
		!reflect.DeepEqual(g[0].Command, []string{"clean", "-modcache"}) {
		t.Errorf("go modules %+v", g)
	}
}

func TestVMBundlesNeedTheirMarker(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, ".lima/default/lima.yaml"), 10)
	mkfile(t, filepath.Join(home, ".lima/default/disk"), 1000)
	mkfile(t, filepath.Join(home, ".lima/_config/user"), 10)
	mkfile(t, filepath.Join(home, ".lima/_networks.yaml"), 10)
	mkfile(t, filepath.Join(home, "VirtualBox VMs/vm1/vm1.vbox"), 10)
	mkfile(t, filepath.Join(home, "VirtualBox VMs/vm2/notes.txt"), 10)
	mkfile(t, filepath.Join(home, "VirtualBox VMs/vm3.vbox"), 10) // a file, and no folder
	mkfile(t, filepath.Join(home, ".colima/default/colima.yaml"), 10)
	mkfile(t, filepath.Join(home, ".colima/_lima/colima/lima.yaml"), 10)
	mkfile(t, filepath.Join(home, ".colima/_lima/colima/diffdisk"), 1000)
	mkfile(t, filepath.Join(home, ".colima/_lima/_config/user"), 10)
	mkfile(t, filepath.Join(home, ".colima/_store/x"), 10)

	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "virtual-machines")
	if got := rels(home, itemsOf(s, "vm.linux.lima")); !reflect.DeepEqual(got, []string{".lima/default"}) {
		t.Errorf("lima %v", got)
	}
	if got := rels(home, itemsOf(s, "vm.other.virtualbox")); !reflect.DeepEqual(got, []string{"VirtualBox VMs/vm1"}) {
		t.Errorf("virtualbox %v", got)
	}
	// Colima's machines are the Lima instances under _lima; its profile
	// folder and its own _config and _store folders are not machines.
	if got := rels(home, itemsOf(s, "vm.linux.colima")); !reflect.DeepEqual(got, []string{".colima/_lima/colima"}) {
		t.Errorf("colima %v", got)
	}
	for _, it := range s.Items() {
		if it.Preselected || it.Risk != catalogue.RiskNeverAuto {
			t.Errorf("%s: %+v", it.Path, it)
		}
	}
	if len(s.Notes()) != 0 {
		t.Errorf("a folder that is not that kind of folder gets no note: %+v", s.Notes())
	}
}

// ---- the seam, and what other modules do -------------------------------------

func TestListSeamIsUsedInsteadOfTheTool(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidB, "data/x"), 10)
	var calls atomic.Int32
	sc := &Scanner{Catalogue: builtin(t), List: func(_ context.Context, tl catalogue.Tool, name string) ([]owner.Record, error) {
		calls.Add(1)
		if tl.ID != "xcrun" {
			return nil, nil
		}
		if name != "devices" {
			return nil, nil
		}
		return []owner.Record{{
			Path:   filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidB, "data"),
			Fields: map[string]string{"udid": udidB, "name": "Fake", "isAvailable": "false"},
		}}, nil
	}}
	s := scanModules(t, sc, "developer")
	if got := itemsOf(s, "developer.simulators.unavailable"); len(got) != 1 || got[0].Label != "Fake" {
		t.Errorf("items %+v", got)
	}
	if n := calls.Load(); n != 2 { // devices and runtimes, once each
		t.Errorf("%d list calls", n)
	}
}

func TestCleanupScanDoesNotRunAnyList(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/plain/f"), 10)
	sc := &Scanner{Catalogue: builtin(t), List: func(context.Context, catalogue.Tool, string) ([]owner.Record, error) {
		t.Error("a list ran for a Cleanup scan")
		return nil, nil
	}}
	s := scanModules(t, sc, "cleanup")
	if len(itemsOf(s, "cleanup.user-caches")) == 0 && len(s.Items()) == 0 {
		t.Error("no cleanup items")
	}
}

// ---- outside_root, tool says no, hosts, blobs, concurrency ----

// rtRec is one runtime record as simctl prints it. extra is more JSON fields.
func rtRec(id, path, extra string) string {
	return fmt.Sprintf(`%q: {"identifier": %q, "build": "1", "version": "1.0", "runtimeIdentifier": "x.y.iOS-1-0", "mountPath": %q, "path": %q%s}`,
		id, id, path, path, extra)
}

func rtDoc(recs ...string) string { return "{" + strings.Join(recs, ",") + "}" }

const (
	rt1 = "11111111-1111-1111-1111-111111111111"
	rt2 = "22222222-2222-2222-2222-222222222222"
	rt3 = "33333333-3333-3333-3333-333333333333"
	rt4 = "44444444-4444-4444-4444-444444444444"
	rt5 = "55555555-5555-5555-5555-555555555555"
	rt6 = "66666666-6666-6666-6666-666666666666"
)

func TestOutsidePathsMustLieBelowTheEntrysRoot(t *testing.T) {
	home := fakeHome(t)
	const root = "/Library/Developer/CoreSimulator"
	xcrunTool(t, home, `{"devices": {}}`, rtDoc(
		rtRec(rt1, strings.ToUpper(home)+"/Library/Keychains", `, "sizeBytes": 1`),                     // the home, in other case
		rtRec(rt2, "/System/Volumes/Data"+home+"/Library/x", `, "sizeBytes": 1`),                       // the data volume form
		rtRec(rt3, "/Users/someoneelse/Library/Developer/CoreSimulator/Volumes/x", `, "sizeBytes": 1`), // another user
		rtRec(rt4, root+"X/Volumes/a", `, "sizeBytes": 1`),                                             // a neighbour of the root
		rtRec(rt5, "/library/developer/coresimulator/Volumes/ghost", `, "sizeBytes": 1`),               // below the root, in other case
		rtRec(rt6, root, `, "sizeBytes": 1`),                                                           // the root itself
	))
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "developer")
	if got := itemsOf(s, "developer.simulators.runtimes"); len(got) != 0 {
		t.Fatalf("items %+v", got)
	}
	count := func(reason string) int { return len(notesOf(s, "developer.simulators.runtimes", reason)) }
	if count(ReasonProtected) != 1 || count(ReasonUnexpectedPath) != 4 || count(ReasonNotFound) != 1 {
		t.Errorf("protected %d, unexpected %d, not-found %d: %+v", count(ReasonProtected), count(ReasonUnexpectedPath), count(ReasonNotFound), s.Notes())
	}
	for _, n := range notesOf(s, "developer.simulators.runtimes", ReasonNotFound) {
		if !strings.HasSuffix(n.Path, "/ghost") {
			t.Errorf("not-found note %+v: only the path below the root, in other case, gets as far as the file system", n)
		}
	}
}

func TestOutsideRefusedWithoutARootOrForAWalkedEntry(t *testing.T) {
	r := &run{notes: map[RuleNote]bool{}, sess: newSession(nil, nil)}
	for _, e := range []catalogue.Entry{
		{ID: "x.walk", Remove: catalogue.RemoveDelete, OutsideRoot: "/Library/X"},
		{ID: "x.noroot", Remove: catalogue.RemoveCommand},
	} {
		if err := r.offerOutside(e, owner.Record{Path: "/Library/X/a"}, &listedExt{}); err != nil {
			t.Fatal(err)
		}
		if n := notesOf(r.sess, e.ID, ReasonUnexpectedPath); len(n) != 1 {
			t.Errorf("%s: notes %+v", e.ID, r.sess.Notes())
		}
	}
	if len(r.sess.Items()) != 0 {
		t.Error("an item was offered")
	}
}

func TestRuntimeInTheHomeOnlyBelowCoreSimulatorAndDuplicates(t *testing.T) {
	home := fakeHome(t)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	mkfile(t, filepath.Join(home, "Documents/rt/x"), 10)
	mkfile(t, filepath.Join(home, "Library/Developer/CoreSimulator/Volumes/rtA/x"), 700)
	mkfile(t, filepath.Join(outside, "same/x"), 10)
	xcrunTool(t, home, `{"devices": {}}`, rtDoc(
		rtRec(rt1, filepath.Join(home, "Documents/rt"), `, "sizeBytes": 5`),
		rtRec(rt2, filepath.Join(home, "Library/Developer/CoreSimulator/Volumes/rtA"), `, "sizeBytes": 5`),
		rtRec(rt3, filepath.Join(outside, "same"), `, "sizeBytes": 5`),
		rtRec(rt4, filepath.Join(outside, "same"), `, "sizeBytes": 6`), // a second record for one folder
	))
	s := scanModules(t, &Scanner{Catalogue: runtimeCatalogue(t, outside)}, "developer")
	got := itemsOf(s, "developer.simulators.runtimes")
	if len(got) != 2 {
		t.Fatalf("items %+v notes %+v", got, s.Notes())
	}
	for _, it := range got {
		if strings.HasSuffix(it.Path, "rtA") && (it.SizeFromTool || it.NominalSize != 700) {
			t.Errorf("an item in the home is walked, not sized by the tool: %+v", it)
		}
		if strings.HasSuffix(it.Path, "same") && (!it.SizeFromTool || it.Value != rt3) {
			t.Errorf("outside item %+v", it)
		}
	}
	if len(notesOf(s, "developer.simulators.runtimes", ReasonUnexpectedPath)) != 1 {
		t.Errorf("the runtime in Documents is not refused: %+v", s.Notes())
	}
	if len(notesOf(s, "developer.simulators.runtimes", ReasonDuplicate)) != 1 {
		t.Errorf("the dropped duplicate leaves no note: %+v", s.Notes())
	}
}

func TestRuntimeWithoutSizeAndOneTheToolWillNotRemove(t *testing.T) {
	home := fakeHome(t)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	for _, d := range []string{"a", "b", "c"} {
		mkfile(t, filepath.Join(outside, d, "x"), 1)
	}
	xcrunTool(t, home, `{"devices": {}}`, rtDoc(
		rtRec(rt1, filepath.Join(outside, "a"), ``),
		rtRec(rt2, filepath.Join(outside, "b"), `, "sizeBytes": 9, "deletable": false`),
		rtRec(rt3, filepath.Join(outside, "c"), `, "sizeBytes": 9, "deletable": true`),
	))
	s := scanModules(t, &Scanner{Catalogue: runtimeCatalogue(t, outside)}, "developer")
	by := map[string]Item{}
	for _, it := range s.Items() {
		by[filepath.Base(it.Path)] = it
	}
	if a := by["a"]; !a.Partial || a.SizeFromTool || a.SizeOnDisk != 0 {
		t.Errorf("no size: %+v", a)
	}
	var said bool
	for _, n := range notesOf(s, "developer.simulators.runtimes", ReasonSizeFromTool) {
		said = said || (strings.HasSuffix(n.Path, "/a") && strings.Contains(n.Detail, "gave no size"))
	}
	if !said {
		t.Errorf("no note that the tool gave no size: %+v", s.Notes())
	}
	if b, c := by["b"], by["c"]; !b.ToolRefuses || c.ToolRefuses || !b.SizeFromTool {
		t.Errorf("b %+v c %+v", b, c)
	}
	if n := notesOf(s, "developer.simulators.runtimes", ReasonToolRefuses); len(n) != 1 || !strings.HasSuffix(n[0].Path, "/b") {
		t.Errorf("notes %+v", n)
	}
}

func TestOllamaHostNames(t *testing.T) {
	for name, want := range map[string]string{
		"hf.co/user/repo:Q4": "hf.co/user/repo/Q4",
		"hf.co/user/repo":    "hf.co/user/repo/latest",
		"my.name/model:v1":   "registry.ollama.ai/my.name/model/v1", // two parts: a namespace with a dot
	} {
		rel, ok := manifestRel(name)
		if !ok || filepath.Join(rel[len(manifestsBase):]...) != want {
			t.Errorf("%q -> %v %v, want %s", name, rel, ok, want)
		}
	}
	for _, name := range []string{"nodot/ns/model", "hf.co/../m", "hf.co//m", "./ns/m", "hf.co/ns/m/x", "hf.co/ns/m:t/x", "../a/b"} {
		if rel, ok := manifestRel(name); ok {
			t.Errorf("%q accepted: %v", name, rel)
		}
	}

	home := fakeHome(t)
	ollamaTool(t, home, ollamaTable("hf.co/user/repo:Q4", "plain:latest"))
	o := ollamaFS{home}
	cfg, shared, own := hex64("c"), hex64("d"), hex64("1")
	o.manifest(t, "hf.co/user/repo/Q4", cfg, shared, own)
	o.manifest(t, "library/plain/latest", cfg, shared)
	pc, ps, po := o.blob(t, cfg, 5000), o.blob(t, shared, 6000), o.blob(t, own, 7000)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	by := map[string]Item{}
	for _, it := range itemsOf(s, "ai.ollama.models") {
		by[it.Value] = it
	}
	hf := by["hf.co/user/repo:Q4"]
	if hf.SizeOnDisk != onDisk(t, po) || hf.Partial || !strings.Contains(hf.Path, "manifests/hf.co/user/repo/Q4") {
		t.Errorf("hf model %+v", hf)
	}
	if pl := by["plain:latest"]; pl.SizeOnDisk != 0 {
		t.Errorf("plain model has size %d: all its blobs are shared with the hf model", pl.SizeOnDisk)
	}
	sh := notesOf(s, "ai.ollama.models", ReasonSharedBlobs)
	if len(sh) != 1 || sh[0].Bytes != onDisk(t, pc)+onDisk(t, ps) {
		t.Errorf("shared notes %+v", sh)
	}
}

func TestOllamaBlobProblemsMakeTheModelPartial(t *testing.T) {
	home := fakeHome(t)
	ollamaTool(t, home, ollamaTable("gone:latest", "linked:latest", "fine:latest"))
	o := ollamaFS{home}
	good := hex64("a")
	o.blob(t, good, 100)
	o.manifest(t, "library/fine/latest", good)
	o.manifest(t, "library/gone/latest", good, hex64("b")) // blob b does not exist
	o.manifest(t, "library/linked/latest", good, hex64("c"))
	target := filepath.Join(home, "elsewhere-blob")
	mkfile(t, target, 100)
	symlink(t, target, filepath.Join(home, ".ollama/models/blobs/sha256-"+hex64("c")))
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	by := map[string]Item{}
	for _, it := range itemsOf(s, "ai.ollama.models") {
		by[it.Value] = it
	}
	if by["gone:latest"].Partial != true || by["linked:latest"].Partial != true || by["fine:latest"].Partial {
		t.Errorf("partial flags: %v %v %v", by["gone:latest"].Partial, by["linked:latest"].Partial, by["fine:latest"].Partial)
	}
	if len(notesOf(s, "ai.ollama.models", ReasonNotFound)) != 1 || len(notesOf(s, "ai.ollama.models", ReasonLink)) != 1 {
		t.Errorf("notes %+v", s.Notes())
	}
}

func TestListsRunBesideTheWalks(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, ".npm/_cacache/x"), 10)
	npmSeen := make(chan struct{})
	var once atomic.Bool
	var waited atomic.Bool
	sc := &Scanner{Catalogue: builtin(t), List: func(ctx context.Context, tl catalogue.Tool, name string) ([]owner.Record, error) {
		if tl.ID == "xcrun" && name == "devices" {
			// A slow tool: it answers only after a walked item was streamed.
			select {
			case <-npmSeen:
				waited.Store(true)
			case <-time.After(10 * time.Second):
				return nil, fmt.Errorf("the scan did not stream a walked item while the list was running")
			}
			return []owner.Record{{
				Path:   filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidB, "data"),
				Fields: map[string]string{"udid": udidB, "name": "Slow", "isAvailable": "false"},
			}}, nil
		}
		return nil, nil
	}}
	mkfile(t, filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidB, "data/x"), 10)
	var order []string
	s, err := sc.Scan(context.Background(), []string{"developer"}, func(it Item) {
		order = append(order, it.RuleID)
		if it.RuleID == "developer.packages.npm" && once.CompareAndSwap(false, true) {
			close(npmSeen)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !waited.Load() || len(notesOf(s, "developer.simulators.unavailable", ReasonToolFailed)) != 0 {
		t.Fatalf("the list did not run beside the walk: %+v", s.Notes())
	}
	if !reflect.DeepEqual(order, []string{"developer.packages.npm", "developer.simulators.unavailable"}) {
		t.Errorf("order %v", order)
	}
}

func TestStoredTwiceCheckSaysWhenItStopsEarly(t *testing.T) {
	home := fakeHome(t)
	deep := filepath.Join(home, ".cache/huggingface/hub/models--a--deep/1/2/3/4/5/6/7/8/f")
	mkfile(t, deep, 10)
	mkfile(t, filepath.Join(home, ".cache/huggingface/hub/models--a--other/blobs", hex64("9")), 10)
	s := scanModules(t, &Scanner{Catalogue: builtin(t)}, "ai-models")
	n := notesOf(s, "ai.huggingface.repositories", ReasonCheckIncomplete)
	if len(n) != 1 || !strings.HasSuffix(n[0].Path, "models--a--deep") || !strings.Contains(n[0].Detail, "deeper") {
		t.Errorf("notes %+v", s.Notes())
	}
}

// A scan cancelled while a tool's list runs ends cancelled, with no items and
// no wait for the list: the list's context is the scan's own.
func TestScanCancelledWhileAToolListRuns(t *testing.T) {
	fakeHome(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 4)
	var sawCancel atomic.Int32
	sc := &Scanner{Catalogue: builtin(t), List: func(lctx context.Context, tl catalogue.Tool, name string) ([]owner.Record, error) {
		started <- struct{}{}
		select {
		case <-lctx.Done():
			sawCancel.Add(1)
			return nil, lctx.Err()
		case <-time.After(30 * time.Second):
			return nil, errors.New("the list was never cancelled")
		}
	}}
	go func() {
		<-started
		cancel()
	}()
	begin := time.Now()
	s, err := sc.Scan(ctx, []string{"developer"}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(begin); d > 10*time.Second {
		t.Errorf("the scan waited %s for the list", d)
	}
	if s.State() != Cancelled {
		t.Errorf("state %v", s.State())
	}
	if sawCancel.Load() == 0 {
		t.Error("no list saw the cancel")
	}
}

// An entry that needs its owner running names it: a folder name that looks
// like a bundle id is never taken as the owner for it, as that would turn a
// block into a pass.
func TestOwnersAreNeverInferredForNeedsRunning(t *testing.T) {
	plain := catalogue.Entry{}
	if got := owners(plain, "com.example.app"); len(got) != 1 || got[0] != "com.example.app" {
		t.Errorf("the owner read from the name changed: %v", got)
	}
	needs := catalogue.Entry{NeedsRunning: true}
	if got := owners(needs, "com.example.app"); len(got) != 0 {
		t.Errorf("owners inferred for a needs_running entry: %v", got)
	}
	named := catalogue.Entry{NeedsRunning: true, Owners: []string{"com.example.srv"}}
	if got := owners(named, "com.example.app"); len(got) != 1 || got[0] != "com.example.srv" {
		t.Errorf("%v", got)
	}
}
