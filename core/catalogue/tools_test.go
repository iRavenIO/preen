package catalogue

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// devDesc describes one ready module and one that is not ready.
const devDesc = `modules:
  - id: cleanup
    title: Cleanup
    summary: Test module.
  - id: dev
    title: Dev
    summary: Test module.
    ready: false
groups:
  - id: g
    title: Group G
    module: dev
`

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// loadWith loads one entries file against a tools file.
func loadWith(entries, tools string) (*Catalogue, error) {
	m := fstest.MapFS{
		"e.yaml":  &fstest.MapFile{Data: []byte(entries)},
		descFile:  &fstest.MapFile{Data: []byte(devDesc)},
		toolsFile: &fstest.MapFile{Data: []byte(tools)},
	}
	return Load(m, allowAll())
}

func TestBadEntryFiles(t *testing.T) {
	want := map[string]error{
		"command-unknown-tool":           ErrCommand,
		"command-no-tool":                ErrCommand,
		"command-no-args":                ErrCommand,
		"command-two-values":             ErrCommand,
		"command-value-inside-argument":  ErrCommand,
		"command-empty-argument":         ErrCommand,
		"command-pattern-unanchored":     ErrCommand,
		"command-pattern-no-end":         ErrCommand,
		"command-pattern-escaped-dollar": ErrCommand,
		"command-pattern-bad-regexp":     ErrCommand,
		"command-pattern-accepts-empty":  ErrCommand,
		"command-pattern-accepts-option": ErrCommand,
		"command-no-pattern":             ErrCommand,
		"command-no-value-from":          ErrCommand,
		"command-value-from-not-a-field": ErrCommand,
		"command-value-without-list":     ErrCommand,
		"command-pattern-without-value":  ErrCommand,
		"list-with-paths":                ErrCommand,
		"list-unknown-name":              ErrCommand,
		"list-unknown-filter-field":      ErrCommand,
		"list-other-tool":                ErrCommand,
		"list-on-delete":                 ErrCommand,
		"tool-fields-on-delete":          ErrCommand,
		"needs-running-on-delete":        ErrCommand,
		"delete-review":                  ErrRemovePolicy,
		"delete-never-auto":              ErrRemovePolicy,
		"keep-newest-on-list":            ErrField,
		"marker-with-slash":              ErrField,
		"marker-two-stars":               ErrField,
		"marker-without-paths":           ErrField,
		"command-without-paths-or-list":  ErrField,
	}
	files, err := filepath.Glob("testdata/bad-entries/*.yaml")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d files, %d expectations (%v)", len(files), len(want), err)
	}
	tools := readFile(t, "good-tools.yaml")
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			c, err := loadWith(readFile(t, "bad-entries/"+name+".yaml"), tools)
			if c != nil || !errors.Is(err, want[name]) {
				t.Fatalf("got %v, %v; want %v and no catalogue", c, err, want[name])
			}
			if !strings.Contains(err.Error(), "x.") {
				t.Errorf("error %v does not name the entry", err)
			}
		})
	}
}

func TestBadToolFiles(t *testing.T) {
	entries := entry("x.del", "~/a/b")
	entries = strings.Replace(entries, "module: cleanup", "module: dev", 1)
	files, err := filepath.Glob("testdata/bad-tools/*.yaml")
	if err != nil || len(files) != 26 {
		t.Fatalf("%d files (%v)", len(files), err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			want := ErrTool
			if name == "unknown-key" {
				want = ErrDecode
			}
			c, err := loadWith(entries, readFile(t, "bad-tools/"+name+".yaml"))
			if c != nil || !errors.Is(err, want) {
				t.Fatalf("got %v, %v; want %v and no catalogue", c, err, want)
			}
		})
	}
}

const goodCommand = `- id: x.cmd
  module: dev
  group: g
  title: T
  risk: review
  remove: command
  tool: t
  args: ["rm", "{value}"]
  value_from: id
  value_pattern: "^[a-z]+$"
  needs_running: true
  owners: ["com.example.srv"]
  list:
    tool: t
    name: things
    filter: {state: "false"}
`

func TestCommandEntryLoadsInANotReadyModule(t *testing.T) {
	c, err := loadWith(goodCommand, readFile(t, "good-tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	e, ok := c.Entry("x.cmd")
	if !ok {
		t.Fatal("entry missing")
	}
	if e.Remove != RemoveCommand || e.Tool != "t" || !reflect.DeepEqual(e.Args, []string{"rm", "{value}"}) ||
		e.ValueFrom != "id" || e.ValuePattern != "^[a-z]+$" || !e.NeedsRunning || len(e.Paths) != 0 {
		t.Fatalf("entry %+v", e)
	}
	if e.List == nil || e.List.Tool != "t" || e.List.Name != "things" || e.List.Filter["state"] != "false" {
		t.Fatalf("list %+v", e.List)
	}
	if re := e.ValueRegexp(); re == nil || !re.MatchString("abc") || re.MatchString("ab c") {
		t.Fatalf("value regexp %v", re)
	}
	// The copies share nothing with the catalogue.
	e.Args[0] = "changed"
	e.List.Filter["state"] = "changed"
	e.List.Name = "changed"
	again, _ := c.Entry("x.cmd")
	if again.Args[0] != "rm" || again.List.Filter["state"] != "false" || again.List.Name != "things" {
		t.Errorf("Entry returned shared storage: %+v", again)
	}
	if len(c.Module("dev")) != 1 {
		t.Error("Module does not return the entry of a not ready module")
	}
}

func TestCommandWithoutValueNeedsNoPattern(t *testing.T) {
	text := `- id: x.go
  module: dev
  group: g
  title: T
  paths: ["~/go/pkg/mod"]
  risk: safe
  remove: command
  tool: t
  args: ["clean", "-modcache"]
`
	c, err := loadWith(text, readFile(t, "good-tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	e, _ := c.Entry("x.go")
	if e.ValueRegexp() != nil || e.List != nil || len(e.Paths) != 1 {
		t.Fatalf("entry %+v", e)
	}
}

func TestCommandAllowedAtEveryRisk(t *testing.T) {
	for _, risk := range []string{"safe", "review", "never-auto"} {
		text := strings.Replace(goodCommand, "risk: review", "risk: "+risk, 1)
		if _, err := loadWith(text, readFile(t, "good-tools.yaml")); err != nil {
			t.Errorf("%s: %v", risk, err)
		}
	}
}

func TestMarkerAndKeepNewestLoad(t *testing.T) {
	text := `- id: x.vm
  module: dev
  group: g
  title: T
  paths: ["~/VMs/*"]
  kind: dir
  marker: "*.vbox"
  risk: never-auto
  remove: trash
- id: x.support
  module: dev
  group: g
  title: T
  paths: ["~/Support/*"]
  keep_newest: true
  risk: safe
  remove: delete
`
	c, err := loadWith(text, readFile(t, "good-tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Entry("x.vm"); e.Marker != "*.vbox" || e.KeepNewest {
		t.Errorf("x.vm %+v", e)
	}
	if e, _ := c.Entry("x.support"); e.Marker != "" || !e.KeepNewest {
		t.Errorf("x.support %+v", e)
	}
}

func TestToolsLoadAndCopy(t *testing.T) {
	c, err := loadWith(strings.Replace(entry("x.del", "~/a/b"), "module: cleanup", "module: dev", 1), readFile(t, "good-tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tl, ok := c.Tool("t")
	if !ok || len(c.Tools()) != 1 {
		t.Fatalf("tools %+v", c.Tools())
	}
	if tl.Timeout != time.Minute || tl.Binaries[0] != "/usr/bin/t" || tl.Locate.Parse != ParseLine || len(tl.Lists) != 2 {
		t.Fatalf("tool %+v", tl)
	}
	if l := tl.Lists[0]; l.Name != "things" || l.Parse != ParseJSON || l.Field != "things" || l.PathField != "path" || !l.hasField("state") {
		t.Fatalf("list %+v", l)
	}
	tl.Binaries[0], tl.Lists[0].Fields[0], tl.Locate.Args[0] = "x", "x", "x"
	again, _ := c.Tool("t")
	if again.Binaries[0] != "/usr/bin/t" || again.Lists[0].Fields[0] != "id" || again.Locate.Args[0] != "where" {
		t.Errorf("Tool returned shared storage: %+v", again)
	}
	if _, ok := c.Tool("nope"); ok {
		t.Error("unknown tool found")
	}
}

func TestNoToolsFileMeansNoTools(t *testing.T) {
	c := mustLoad(t, entry("x", "~/a/b"))
	if len(c.Tools()) != 0 {
		t.Fatalf("tools %+v", c.Tools())
	}
}

func TestModuleReadiness(t *testing.T) {
	desc := devDesc + "  - id: h\n    title: Group H\n    module: cleanup\n"
	text := strings.Replace(entry("x.dev", "~/a/b"), "module: cleanup", "module: dev", 1) +
		strings.Replace(strings.Replace(entry("x.clean", "~/c/d"), "group: g", "group: h", 1), "module: cleanup", "module: cleanup", 1)
	c, err := withDesc(desc, text)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(c.Modules()); !reflect.DeepEqual(got, []string{"cleanup"}) {
		t.Errorf("Modules = %v", got)
	}
	if got := ids(c.AllModules()); !reflect.DeepEqual(got, []string{"cleanup", "dev"}) {
		t.Errorf("AllModules = %v", got)
	}
	if !c.ModuleReady("cleanup") || c.ModuleReady("dev") || c.ModuleReady("nope") {
		t.Error("ModuleReady")
	}
	if g, ok := c.Group("g"); !ok || g.Module != "dev" {
		t.Errorf("Group of a not ready module: %+v %v", g, ok)
	}
	// A ready flag that is absent means ready.
	if c2 := mustLoad(t, entry("x", "~/a/b")); !c2.ModuleReady("cleanup") {
		t.Error("module without ready is not ready")
	}
}

func ids(ms []Module) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func TestBuiltinPartThree(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(c.Modules()); !reflect.DeepEqual(got, []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications", "files"}) {
		t.Errorf("ready modules = %v", got)
	}
	if got := ids(c.AllModules()); !reflect.DeepEqual(got, []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications", "files"}) {
		t.Errorf("all modules = %v", got)
	}
	for _, id := range []string{"developer", "virtual-machines", "ai-models"} {
		if !c.ModuleReady(id) || len(c.Module(id)) == 0 {
			t.Errorf("%s: ready %v, entries %d", id, c.ModuleReady(id), len(c.Module(id)))
		}
	}
	for _, id := range []string{"go", "xcrun", "ollama"} {
		if _, ok := c.Tool(id); !ok {
			t.Errorf("tool %s missing", id)
		}
	}
	for _, e := range c.Entries() {
		switch {
		case e.Remove == RemoveCommand:
			if e.Tool == "" || len(e.Args) == 0 {
				t.Errorf("%s: command without tool or args", e.ID)
			}
		case e.List != nil:
			t.Errorf("%s: only command entries may list", e.ID)
		}
		if strings.HasPrefix(e.ID, "vm.") || strings.HasPrefix(e.ID, "ai.") {
			if e.Risk != RiskNeverAuto {
				t.Errorf("%s: VM disks and models are never-auto", e.ID)
			}
		}
	}
	sim, _ := c.Entry("developer.simulators.unavailable")
	if sim.Risk != RiskSafe || sim.List.Filter["isAvailable"] != "false" || sim.Tool != "xcrun" {
		t.Errorf("unavailable simulators %+v", sim)
	}
	oll, _ := c.Entry("ai.ollama.models")
	if !oll.NeedsRunning || oll.Risk != RiskNeverAuto || oll.ValueFrom != "name" {
		t.Errorf("ollama %+v", oll)
	}
	for _, name := range []string{"huihui_ai/gemma-4-abliterated:12b-qat", "nomic-embed-text:latest"} {
		if !oll.ValueRegexp().MatchString(name) {
			t.Errorf("ollama pattern refuses %q", name)
		}
	}
	for _, bad := range []string{"", "-x", "a b", "a;b", "a\nb", "$(x)"} {
		if oll.ValueRegexp().MatchString(bad) {
			t.Errorf("ollama pattern accepts %q", bad)
		}
	}
	rt, _ := c.Entry("developer.simulators.runtimes")
	if !rt.ValueRegexp().MatchString("08A6F3B3-3784-4CF0-82BC-98A4FFBCF806") || rt.ValueRegexp().MatchString("../x") {
		t.Error("runtime pattern")
	}
}

// sample makes a path an entry pattern matches, with every * replaced by x.
func sample(p Pattern) []string {
	var out []string
	for _, c := range p.comps {
		out = append(out, strings.ReplaceAll(c, "*", "x"))
	}
	return out
}

func TestPartThreeEntriesClaimTheirOwnPaths(t *testing.T) {
	c := builtin(t)
	n := 0
	for _, e := range c.Entries() {
		if e.Module == "cleanup" {
			continue
		}
		for _, p := range e.Paths {
			n++
			got, ok := c.Claim(sample(p))
			if !ok || got.ID != e.ID {
				t.Errorf("%s: %s is claimed by %q (%v)", e.ID, p, got.ID, ok)
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d paths checked", n)
	}
	// The module cache is its own entry, not a derived-data folder.
	if e, _ := c.Claim(strings.Split("Library/Developer/Xcode/DerivedData/ModuleCache.noindex", "/")); e.ID != "developer.xcode.module-cache" {
		t.Errorf("module cache claimed by %q", e.ID)
	}
	if e, _ := c.Claim(strings.Split("Library/Developer/Xcode/DerivedData/App-abc", "/")); e.ID != "developer.xcode.derived-data" {
		t.Errorf("derived data claimed by %q", e.ID)
	}
	// Playwright browsers sit inside Cleanup's user caches folder and win there.
	if e, _ := c.Claim(strings.Split("Library/Caches/ms-playwright/chromium-1", "/")); e.ID != "developer.editors.playwright" {
		t.Errorf("playwright claimed by %q", e.ID)
	}
	if e, _ := c.Claim(strings.Split("Library/Caches/Other", "/")); e.ID != "cleanup.user-caches" {
		t.Errorf("other cache claimed by %q", e.ID)
	}
}

// The recorded outputs fit the list descriptions of tools.yaml.
func TestRecordedOutputsFitTheLists(t *testing.T) {
	c := builtin(t)
	items := func(raw []byte, field string) []map[string]any {
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		for _, k := range strings.Split(field, ".") {
			if k == "" {
				continue
			}
			doc = doc.(map[string]any)[k]
		}
		var out []map[string]any
		var add func(v any)
		add = func(v any) {
			switch x := v.(type) {
			case []any:
				for _, i := range x {
					add(i)
				}
			case map[string]any:
				if container(x) {
					for _, i := range x {
						add(i)
					}
					return
				}
				out = append(out, x)
			}
		}
		add(doc)
		return out
	}
	x, _ := c.Tool("xcrun")
	for _, tc := range []struct{ list, file string }{
		{"devices", "simctl-devices.json"}, {"devices", "simctl-devices-unavailable.json"}, {"runtimes", "simctl-runtime-list.json"},
	} {
		var l ToolList
		for _, tl := range x.Lists {
			if tl.Name == tc.list {
				l = tl
			}
		}
		got := items([]byte(readFile(t, "tools/"+tc.file)), l.Field)
		if len(got) == 0 {
			t.Errorf("%s: no items", tc.file)
		}
		for _, f := range l.Fields {
			seen := false
			for _, it := range got {
				_, ok := it[f]
				seen = seen || ok
			}
			if !seen {
				t.Errorf("%s: no item has field %q", tc.file, f)
			}
		}
		for _, it := range got {
			if it[l.PathField] == nil {
				t.Errorf("%s: an item has no %s", tc.file, l.PathField)
			}
		}
	}
	o, _ := c.Tool("ollama")
	head := strings.Fields(strings.SplitN(readFile(t, "tools/ollama-list.txt"), "\n", 2)[0])
	if !reflect.DeepEqual(head, o.Lists[0].Header) {
		t.Errorf("ollama header %v, tools.yaml %v", head, o.Lists[0].Header)
	}
}

// container reports whether the object only holds other objects or arrays
// (a list of devices per runtime, or runtimes by id) rather than being an item.
func container(m map[string]any) bool {
	for _, v := range m {
		switch v.(type) {
		case map[string]any:
		case []any:
		default:
			return false
		}
	}
	return len(m) > 0
}

// Every key the engine sets itself, and every loader-changing prefix, is
// refused as an env key of a tool.
func TestToolEnvKeysRefused(t *testing.T) {
	entries := strings.Replace(entry("x.del", "~/a/b"), "module: cleanup", "module: dev", 1)
	for _, k := range []string{"HOME", "USER", "LOGNAME", "TMPDIR", "PATH", "LANG", "DYLD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "LD_X"} {
		tools := strings.Replace(readFile(t, "bad-tools/env-reserved-key.yaml"), `PATH: "/bin"`, k+`: "/x"`, 1)
		if c, err := loadWith(entries, tools); c != nil || !errors.Is(err, ErrTool) {
			t.Errorf("%s: got %v, %v", k, c, err)
		}
	}
	tools := strings.Replace(readFile(t, "bad-tools/env-reserved-key.yaml"), `PATH: "/bin"`, `GOENV: "off"`, 1)
	if _, err := loadWith(entries, tools); err != nil {
		t.Errorf("an ordinary key is refused: %v", err)
	}
}

// The go tool must not read the user's own go env file.
func TestGoToolIgnoresTheUserEnvFile(t *testing.T) {
	g, ok := builtin(t).Tool("go")
	if !ok || g.Env["GOENV"] != "off" || g.Env["GOTOOLCHAIN"] != "local" {
		t.Fatalf("%+v", g.Env)
	}
	if v, set := g.Env["GOFLAGS"]; !set || v != "" {
		t.Errorf("GOFLAGS %q set %v", v, set)
	}
}

func TestPreselectLoad(t *testing.T) {
	entryText := func(risk, remove, extra string) string {
		return "- id: x.p\n  module: dev\n  group: g\n  title: T\n  paths: [\"~/P/*\"]\n  risk: " + risk +
			"\n  remove: " + remove + "\n" + extra
	}
	tools := readFile(t, "good-tools.yaml")

	c, err := loadWith(entryText("safe", "delete", "  preselect: false\n"), tools)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Entry("x.p"); !e.NoPreselect {
		t.Errorf("preselect: false did not set NoPreselect: %+v", e)
	}
	c, err = loadWith(entryText("safe", "delete", ""), tools)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Entry("x.p"); e.NoPreselect {
		t.Errorf("an entry without the field has NoPreselect: %+v", e)
	}

	for name, text := range map[string]string{
		"review":     entryText("review", "trash", "  preselect: false\n"),
		"never-auto": entryText("never-auto", "trash", "  preselect: false\n"),
		"true":       entryText("safe", "delete", "  preselect: true\n"),
	} {
		c, err := loadWith(text, tools)
		if c != nil || !errors.Is(err, ErrField) || !strings.Contains(err.Error(), "x.p") {
			t.Errorf("%s: got %v, %v; want ErrField naming the entry and no catalogue", name, c, err)
		}
	}
}

func TestOutsideRootLoad(t *testing.T) {
	tools := readFile(t, "good-tools.yaml")
	c, err := loadWith(goodCommand+"  outside_root: /Library/Developer/CoreSimulator\n", tools)
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Entry("x.cmd"); e.OutsideRoot != "/Library/Developer/CoreSimulator" {
		t.Errorf("entry %+v", e)
	}
	for _, root := range []string{"/", "/Users", "/Users/me/x", "/users/me", "/System/Volumes/Data/Users/me",
		"/System/Volumes/Data", "/home", "/home/me/x", "/HOME/me", "relative/x", "/a/../b", "/a/", "/private/var/root/x"} {
		c, err := loadWith(goodCommand+"  outside_root: "+root+"\n", tools)
		if c != nil || !errors.Is(err, ErrField) || !strings.Contains(err.Error(), "x.cmd") {
			t.Errorf("%q: got %v, %v; want ErrField naming the entry", root, c, err)
		}
	}
	// Only a list entry that removes by command may have one.
	text := `- id: x.walk
  module: dev
  group: g
  title: T
  paths: ["~/a/b"]
  risk: safe
  remove: delete
  outside_root: /Library/Developer
`
	if c, err := loadWith(text, tools); c != nil || !errors.Is(err, ErrField) {
		t.Errorf("walked entry: %v, %v", c, err)
	}
}

func TestNeedsRunningWithoutOwnersIsRefusedAtLoad(t *testing.T) {
	text := strings.Replace(goodCommand, "  owners: [\"com.example.srv\"]\n", "", 1)
	if text == goodCommand {
		t.Fatal("the fixture has no owners line")
	}
	_, err := loadWith(text, readFile(t, "good-tools.yaml"))
	if !errors.Is(err, ErrOwners) || !strings.Contains(err.Error(), "x.cmd") {
		t.Fatalf("got %v", err)
	}
}
