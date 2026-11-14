//go:build preentest

// Package cmdtest is the fixture of the tests of command items: a fake home,
// a folder outside it, two fake tools that log their argument list and do what
// a test tells them, and a small catalogue whose entries remove by command. No
// real tool is ever started.
package cmdtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/owner"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The fake tool does what $FT_DIR/mode says for "rm": remove the path in
// $FT_DIR/target (default), keep it, fail, or sleep. "where" prints
// $FT_DIR/where. Every call appends its argument list to $FT_DIR/argv.
const script = `#!/bin/sh
echo "$*" >> "$FT_DIR/argv"
mode=remove
[ -f "$FT_DIR/mode" ] && mode=$(cat "$FT_DIR/mode")
case "$1" in
where)
	[ -f "$FT_DIR/where_remove" ] && rm -rf "$(cat "$FT_DIR/where_remove")"
	[ -f "$FT_DIR/where_sleep" ] && sleep 30
	cat "$FT_DIR/where" ;;
rm)
	case "$mode" in
	remove) rm -rf "$(cat "$FT_DIR/target")"; exit 0 ;;
	keep) exit 0 ;;
	fail) echo "boom" >&2; exit 1 ;;
	signal) kill -9 $$ ;;
	sleep) sleep 30 ;;
	utf8) printf 'bad \377\376 "quoted" back\\slash\n' >&2; exit 1 ;;
	cut) { printf '\303\251'; head -c 4095 /dev/zero | tr '\0' x; } >&2; exit 1 ;;
	noisy) head -c 10000 /dev/zero | tr '\0' x >&2; echo END >&2; exit 1 ;;
	esac ;;
esac
`

// Rule ids of the catalogue.
const (
	Walk  = "c.walk"  // safe, walks ~/Library/Caches/ftwalk, tool ft with locate
	Owned = "c.owned" // safe, walks ~/Library/Caches/ftowned, owner com.example.app
	Val   = "c.val"   // review, listed, one value, outside_root, tool ft2 (no locate)
	Never = "c.never" // never-auto, listed, one value, tool ft2
	Run   = "c.run"   // safe, listed, owner com.example.srv that must run, tool ft2
)

// Fixture is one test's fake world.
type Fixture struct {
	T       *testing.T
	Home    string // the fake home, links resolved
	Outside string // the folder the outside_root of Val points at
	Ctl     string // the fake tools' control folder
	Cat     *catalogue.Catalogue
}

// New makes the fake home, the outside folder, the fake tools and the
// catalogue. timeout is the tools' timeout.
func New(t *testing.T, timeout string) *Fixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctl, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Fixture{T: t, Home: home, Outside: outside, Ctl: ctl}
	for _, b := range []string{"/opt/ft/bin/ft", "/opt/ft2/bin/ft2"} {
		p := filepath.Join(home, b)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tools := fmt.Sprintf(`tools:
  - id: ft
    binaries: ["/opt/ft/bin/ft"]
    env: {FT_DIR: %q}
    locate: {args: ["where"], parse: line}
    lists:
      - {name: things, args: ["list"], parse: json, field: things, fields: [id, path], path_field: path}
    timeout: %s
  - id: ft2
    binaries: ["/opt/ft2/bin/ft2"]
    env: {FT_DIR: %q}
    lists:
      - {name: things, args: ["list"], parse: json, field: things, fields: [id, path], path_field: path}
    timeout: %s
`, ctl, timeout, ctl, timeout)
	entries := fmt.Sprintf(`- id: c.walk
  module: cleanup
  group: g
  title: Walk
  paths: ["~/Library/Caches/ftwalk"]
  risk: safe
  remove: command
  tool: ft
  args: ["rm", "all"]
- id: c.owned
  module: cleanup
  group: g
  title: Owned
  paths: ["~/Library/Caches/ftowned"]
  risk: safe
  remove: command
  tool: ft
  args: ["rm", "all"]
  owners: ["com.example.app"]
- id: c.val
  module: cleanup
  group: g
  title: Val
  risk: review
  remove: command
  tool: ft2
  args: ["rm", "{value}"]
  value_from: id
  value_pattern: "^[a-z0-9]+$"
  outside_root: %s
  list: {tool: ft2, name: things}
- id: c.never
  module: cleanup
  group: g
  title: Never
  risk: never-auto
  remove: command
  tool: ft2
  args: ["rm", "{value}"]
  value_from: id
  value_pattern: "^[a-z0-9]+$"
  list: {tool: ft2, name: things}
- id: c.run
  module: cleanup
  group: g
  title: Run
  risk: safe
  remove: command
  tool: ft2
  args: ["rm", "{value}"]
  value_from: id
  value_pattern: "^[a-z0-9]+$"
  owners: ["com.example.srv"]
  needs_running: true
  list: {tool: ft2, name: things}
`, outside)
	m := cattest.FS(entries).(fstest.MapFS)
	m["tools.yaml"] = &fstest.MapFile{Data: []byte(tools)}
	f.Cat, err = catalogue.Load(m, catalogue.DefaultOptions())
	if err != nil {
		t.Fatalf("catalogue: %v", err)
	}
	return f
}

// Mode tells the fake tools what "rm" does: remove (default), keep, fail,
// signal, sleep, noisy, utf8 (invalid bytes and quotes on stderr) or cut
// (a multibyte character that the end of stderr cuts in half).
func (f *Fixture) Mode(mode string) { f.write("mode", mode) }

// Target is the path the fake tools remove in mode remove.
func (f *Fixture) Target(p string) { f.write("target", p) }

// WhereRemoves makes the fake locate remove a path while it runs, as
// something else on the machine might.
func (f *Fixture) WhereRemoves(p string) { f.write("where_remove", p) }

// WhereSleeps makes the fake locate take a long time.
func (f *Fixture) WhereSleeps() { f.write("where_sleep", "1") }

// Where is what the fake tool's locate prints, one folder per line.
func (f *Fixture) Where(dirs ...string) { f.write("where", strings.Join(dirs, "\n")+"\n") }

func (f *Fixture) write(name, body string) {
	f.T.Helper()
	if err := os.WriteFile(filepath.Join(f.Ctl, name), []byte(body), 0o600); err != nil {
		f.T.Fatal(err)
	}
}

// Calls returns the argument lines the fake tools were called with.
func (f *Fixture) Calls() []string {
	b, err := os.ReadFile(filepath.Join(f.Ctl, "argv"))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// Removes returns the calls that remove something.
func (f *Fixture) Removes() []string {
	var out []string
	for _, c := range f.Calls() {
		if strings.HasPrefix(c, "rm ") {
			out = append(out, c)
		}
	}
	return out
}

// Item builds the item of a rule at path, as the scanner would: identity from
// the system, the value filled into the command. The path must exist.
func (f *Fixture) Item(rule, path, value string) scanner.Item {
	f.T.Helper()
	e, ok := f.Cat.Entry(rule)
	if !ok {
		f.T.Fatalf("no rule %s", rule)
	}
	args, err := owner.CommandArgs(e, value)
	if err != nil {
		f.T.Fatal(err)
	}
	return scanner.Item{
		ID: "item-" + rule, Session: "s", Path: path, RuleID: rule, Module: "cleanup", Group: "g", Title: e.Title,
		Risk: e.Risk, Remove: e.Remove, SizeOnDisk: 4096, NominalSize: 100,
		Owners: append([]string(nil), e.Owners...), Identity: IdentityOf(f.T, path),
		Value: value, Command: args,
	}
}

// IdentityOf is the identity of a path, no link followed in any component.
func IdentityOf(t *testing.T, p string) fsx.Identity {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Fstatat(unix.AT_FDCWD, p, &st, 0x0800); err != nil {
		t.Fatal(err)
	}
	return fsx.Identity{Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT,
		Birth: time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec))}
}

// Mkdir makes a folder with one file in it and returns its path.
func (f *Fixture) Mkdir(p string) string {
	f.T.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		f.T.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "f"), make([]byte, 100), 0o644); err != nil {
		f.T.Fatal(err)
	}
	return p
}
