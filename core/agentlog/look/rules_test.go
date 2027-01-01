package look

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func ids(marks []Mark) []string {
	var out []string
	for _, m := range marks {
		out = append(out, m.Rule)
	}
	return out
}

func TestDataRules(t *testing.T) {
	e := &Extra{Rules: []Rule{{ID: "cloud.destroy", Programs: []string{"tool"}, AllOf: []string{"destroy"},
		AnyOf: []string{"--all", "--target=*"}, NoneOf: []string{"--dry-run*"}, Level: "high", Words: "Removes things."}}}
	if err := e.Check(); err != nil {
		t.Fatal(err)
	}
	w := NewWords(e)
	for text, want := range map[string]bool{
		"tool destroy --all":                           true,
		"sudo /usr/local/bin/tool destroy --target=db": true,
		"sh -c 'tool destroy --all'":                   true,
		"tool destroy":                                 false,
		"tool --all":                                   false,
		"tool destroy --all --dry-run=true":            false,
		"tool destroyed --all":                         false,
		"echo tool destroy --all":                      false,
	} {
		if got := slices.Contains(ids(judgeWith(w, text)), "cloud.destroy"); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func TestSubcommandRules(t *testing.T) {
	e := &Extra{Rules: []Rule{{ID: "cloud.destroy", Programs: []string{"tool"}, Subcommand: []string{"destroy", "all remove"},
		ValueOptions: []string{"--dir"}, Level: "high", Words: "Removes things."}}}
	if err := e.Check(); err != nil {
		t.Fatal(err)
	}
	w := NewWords(e)
	for text, want := range map[string]bool{
		"tool destroy":             true,
		"tool destroy new":         true,
		"tool -v --dir=x destroy":  true,
		"tool --dir x destroy":     true,
		"tool --dir destroy":       true,
		"tool all remove":          true,
		"tool --dir x all remove":  true,
		"tool":                     false,
		"tool --dir":               false,
		"tool --dir x":             false,
		"tool all":                 false,
		"tool all -v remove":       false,
		"tool new destroy":         false,
		"tool -v new destroy":      false,
		"tool --dir x new destroy": false,
		"tool --dir -v x destroy":  false,
		"tool destroyed":           false,
		"tool --name=destroy new":  false,
	} {
		if got := slices.Contains(ids(judgeWith(w, text)), "cloud.destroy"); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func TestOffSilencesOnlyCaution(t *testing.T) {
	e := &Extra{Off: []string{"security-off.quarantine", "history-rewritten.push"}}
	if err := e.Check(); err != nil {
		t.Fatal(err)
	}
	w := NewWords(e)
	if got := ids(judgeWith(w, "xattr -d com.apple.quarantine /tmp/x")); slices.Contains(got, SecurityOff) {
		t.Errorf("quarantine still marked: %v", got)
	}
	if got := ids(judgeWith(nil, "xattr -d com.apple.quarantine /tmp/x")); !slices.Contains(got, SecurityOff) {
		t.Errorf("without off: %v", got)
	}
	// A force push to the main branch is high and stays.
	if got := judgeWith(w, "git push --force origin main"); !slices.ContainsFunc(got, func(m Mark) bool { return m.Rule == HistoryRewritten && m.High }) {
		t.Errorf("the high mark is gone: %v", got)
	}
	if got := ids(judgeWith(w, "git push --force origin topic")); slices.Contains(got, HistoryRewritten) {
		t.Errorf("the caution is not silenced: %v", got)
	}
}

func TestDataRulesRefused(t *testing.T) {
	good := Rule{ID: "a.b", Programs: []string{"tool"}, Level: "caution", Words: "Does a thing."}
	with := func(f func(*Rule)) *Extra {
		r := good
		f(&r)
		return &Extra{Rules: []Rule{r}}
	}
	many := strings.Split(strings.Repeat("x ", 21), " ")[:21]
	for name, e := range map[string]*Extra{
		"no id":                with(func(r *Rule) { r.ID = "" }),
		"built-in id":          with(func(r *Rule) { r.ID = "admin.sudo" }),
		"category id":          with(func(r *Rule) { r.ID = Admin }),
		"twice":                {Rules: []Rule{good, good}},
		"no program":           with(func(r *Rule) { r.Programs = nil }),
		"path program":         with(func(r *Rule) { r.Programs = []string{"/bin/rm"} }),
		"level":                with(func(r *Rule) { r.Level = "low" }),
		"words":                with(func(r *Rule) { r.Words = "no full stop" }),
		"hidden words":         with(func(r *Rule) { r.Words = "Bad\u200b." }),
		"lone star":            with(func(r *Rule) { r.AnyOf = []string{"*"} }),
		"star inside":          with(func(r *Rule) { r.AllOf = []string{"a*b"} }),
		"too many":             with(func(r *Rule) { r.NoneOf = many }),
		"too many rules":       {Rules: make([]Rule, 201)},
		"empty subcommand":     with(func(r *Rule) { r.Subcommand = []string{""} }),
		"option as subcommand": with(func(r *Rule) { r.Subcommand = []string{"-rm"} }),
		"star in subcommand":   with(func(r *Rule) { r.Subcommand = []string{"rm*"} }),
		"two spaces":           with(func(r *Rule) { r.Subcommand = []string{"a  b"} }),
		"many subcommands":     with(func(r *Rule) { r.Subcommand = many }),
		"options alone":        with(func(r *Rule) { r.ValueOptions = []string{"--dir"} }),
		"word as option":       with(func(r *Rule) { r.Subcommand, r.ValueOptions = []string{"rm"}, []string{"dir"} }),
		"option with value":    with(func(r *Rule) { r.Subcommand, r.ValueOptions = []string{"rm"}, []string{"--dir=x"} }),
		"off unknown":          {Off: []string{"nothing.here"}},
		"off high":             {Off: []string{"security-off.gatekeeper"}},
	} {
		if e.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Every id that the code marks is in the table, and the table holds no other.
func TestBuiltinIDs(t *testing.T) {
	re := regexp.MustCompile(`(?:mark|off)\("([a-z-]+(?:\.[a-z-]+)?)"`)
	found := map[string]bool{}
	for _, f := range []string{"code.go", "command.go", "net.go", "places.go", "programs.go", "system.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			id := m[1]
			if !strings.Contains(id, ".") {
				id = "security-off." + id
			}
			if found[id] {
				t.Errorf("%s is used twice", id)
			}
			found[id] = true
			if _, ok := builtins[id]; !ok {
				t.Errorf("%s is not in the table", id)
			}
		}
	}
	for id := range builtins {
		if !found[id] {
			t.Errorf("%s is in the table and not in the code", id)
		}
	}
}

// However many high rules of the data match, a high mark of the code that
// comes after them is not cut away.
func TestDataMarksNeverDropABuiltInHighOne(t *testing.T) {
	e := &Extra{}
	for i := range MaxMarks + 2 {
		e.Rules = append(e.Rules, Rule{ID: fmt.Sprintf("cloud.rule-%d", i), Programs: []string{"tool"},
			Level: "high", Words: "Removes things."})
	}
	if err := e.Check(); err != nil {
		t.Fatal(err)
	}
	got := Judge(Input{Kind: "command", Text: "tool go; rm -rf ~", Home: "/Users/a", Words: NewWords(e)})
	if len(got) != MaxMarks || got[0].Rule != BigDelete || !got[0].High {
		t.Fatal(got)
	}
}
