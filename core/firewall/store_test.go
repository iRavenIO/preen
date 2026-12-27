package firewall

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func idN(i int) string { return fmt.Sprintf("%016x", i+1) }

func sampleState() State {
	r1 := rule(Block, KindDomain, "Example.com", Out).withID(idN(0))
	r1.Note = "ads"
	r2 := rule(Allow, KindIP, "203.0.113.7", Both).withID(idN(1))
	r3 := rule(Block, KindApp, "", Both).withID(idN(2))
	r3.App = testApp()
	return State{Version: 1, Enabled: true, Rules: []Rule{r1, r2, r3}, Lists: map[string]bool{"trackers": true}}
}

func writeFile(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustRefuse(t *testing.T, path, what string) {
	t.Helper()
	s, err := Load(path)
	if err == nil {
		t.Fatalf("%s: loaded %+v", what, s)
	}
	if s.Rules != nil || s.Enabled {
		t.Fatalf("%s: a refused file gave a state %+v", what, s)
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "firewall.json"))
	if err != nil || s.Version != 1 || s.Enabled || len(s.Rules) != 0 || s.Rules == nil || s.Lists == nil {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "firewall.json")
	if err := Save(p, sampleState()); err != nil {
		t.Fatal(err)
	}
	s, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Enabled || len(s.Rules) != 3 || s.Rules[0].Value != "example.com" || s.Rules[0].Note != "ads" ||
		s.Rules[2].App == nil || s.Rules[2].App.TeamID != "ABCDE12345" || !s.Lists["trackers"] {
		t.Fatalf("round trip: %+v", s)
	}
	// An empty state writes an empty list, never null.
	if err := Save(p, State{}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `"rules": []`) || strings.Contains(string(b), "null") {
		t.Fatalf("empty state written as %s", b)
	}
}

func TestLoadRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.json")
	if err := Save(real, sampleState()); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "firewall.json")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	mustRefuse(t, link, "symlink")
	// A folder is not a regular file either.
	mustRefuse(t, dir, "folder")
}

func TestLoadRefusesUnknownField(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	writeFile(t, p, `{"version":1,"enabled":true,"rules":[],"lists":{},"pass":"all"}`)
	mustRefuse(t, p, "top-level field")
	writeFile(t, p, `{"version":1,"enabled":true,"rules":[{"id":"0123456789abcdef","action":"block","kind":"ip","value":"8.8.8.8","direction":"out","raw":"pass"}],"lists":{}}`)
	mustRefuse(t, p, "rule field")
	writeFile(t, p, `{"version":1,"enabled":false,"rules":[],"lists":{}} {}`)
	mustRefuse(t, p, "trailing data")
	writeFile(t, p, `{"version":2,"enabled":false,"rules":[],"lists":{}}`)
	mustRefuse(t, p, "version 2")
}

func TestLoadRefusesBadRule(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.json")
	writeFile(t, p, `{"version":1,"enabled":true,"rules":[{"id":"0123456789abcdef","action":"block","kind":"port","value":"tcp 25\npass all","direction":"out"}],"lists":{}}`)
	mustRefuse(t, p, "bad port")
}

func TestLoadRefusesDuplicateID(t *testing.T) {
	s := sampleState()
	s.Rules[1].ID = s.Rules[0].ID
	b, _ := json.Marshal(s)
	p := filepath.Join(t.TempDir(), "a.json")
	writeFile(t, p, string(b))
	mustRefuse(t, p, "duplicate id")
	if err := Save(p+"2", s); err == nil {
		t.Fatal("Save wrote a duplicate id")
	}
}

func TestLoadRefusesTooLarge(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.json")
	writeFile(t, p, `{"version":1,"enabled":false,"rules":[],"lists":{}}`+strings.Repeat(" ", maxFile))
	mustRefuse(t, p, "larger than 4 MiB")
}

func TestLoadRefusesTooManyRules(t *testing.T) {
	s := State{Version: 1, Lists: map[string]bool{}}
	for i := 0; i <= MaxRules; i++ {
		s.Rules = append(s.Rules, rule(Block, KindPort, fmt.Sprintf("tcp %d", i+1), Out).withID(idN(i)))
	}
	b, _ := json.Marshal(s)
	p := filepath.Join(t.TempDir(), "a.json")
	writeFile(t, p, string(b))
	mustRefuse(t, p, "too many rules")
	s.Rules = s.Rules[:MaxRules]
	b, _ = json.Marshal(s)
	writeFile(t, p, string(b))
	if _, err := Load(p); err != nil {
		t.Fatalf("MaxRules rules refused: %v", err)
	}
}

func TestLoadRefusesUnknownList(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.json")
	writeFile(t, p, `{"version":1,"enabled":true,"rules":[],"lists":{"everything":true}}`)
	mustRefuse(t, p, "unknown list")
}

func TestLoadAsRootRefusesFileOthersCanChange(t *testing.T) {
	old := isRoot
	isRoot = func() bool { return true }
	defer func() { isRoot = old }()
	p := filepath.Join(t.TempDir(), "a.json")
	writeFile(t, p, `{"version":1,"enabled":false,"rules":[],"lists":{}}`)
	// The test does not run as root, so the file is not owned by root.
	mustRefuse(t, p, "not owned by root")
}

func TestAddRefusesDuplicate(t *testing.T) {
	s := sampleState()
	dup := s.Rules[0].withID(idN(9))
	dup.Value = "EXAMPLE.com."
	if _, err := s.Add(dup); err == nil {
		t.Fatal("same rule added twice")
	}
	if _, err := s.Add(rule(Block, KindHost, "x.example.com", Out).withID(s.Rules[1].ID)); err == nil {
		t.Fatal("same id added twice")
	}
	// Another direction is another rule.
	other := dup
	other.Direction = In
	n, err := s.Add(other)
	if err != nil || len(n.Rules) != 4 || len(s.Rules) != 3 || n.Rules[3].Value != "example.com" {
		t.Fatalf("add: %v %d %d", err, len(n.Rules), len(s.Rules))
	}
	// A bad rule is refused.
	if _, err := s.Add(rule(Block, KindIP, "127.0.0.1", Out).withID(idN(10))); err == nil {
		t.Fatal("loopback added")
	}
}

func TestAddRefusesOverCap(t *testing.T) {
	s := State{Version: 1}
	var err error
	for i := 0; i < MaxRules; i++ {
		if s, err = s.Add(rule(Block, KindPort, fmt.Sprintf("tcp %d", i+1), Out).withID(idN(i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Add(rule(Block, KindPort, "udp 1", Out).withID(idN(MaxRules))); err == nil {
		t.Fatal("rule past MaxRules added")
	}
}

func TestRemoveAndReplace(t *testing.T) {
	s := sampleState()
	n, ok := s.Remove(s.Rules[1].ID)
	if !ok || len(n.Rules) != 2 || len(s.Rules) != 3 || s.Rules[1].Value != "203.0.113.7" {
		t.Fatalf("remove: %v %+v", ok, n.Rules)
	}
	if _, ok := s.Remove(idN(99)); ok {
		t.Fatal("removed a rule that does not exist")
	}
	ch := s.Rules[1]
	ch.Value = "203.0.113.8"
	n, err := s.Replace(ch)
	if err != nil || n.Rules[1].Value != "203.0.113.8" || s.Rules[1].Value != "203.0.113.7" {
		t.Fatalf("replace: %v %+v", err, n.Rules)
	}
	if _, err := s.Replace(ch.withID(idN(99))); err == nil {
		t.Fatal("replaced a rule that does not exist")
	}
	same := s.Rules[0]
	same.ID = s.Rules[1].ID
	if _, err := s.Replace(same); err == nil {
		t.Fatal("replace made two rules the same")
	}
	bad := s.Rules[1]
	bad.Value = "0.0.0.0"
	if _, err := s.Replace(bad); err == nil {
		t.Fatal("replace accepted a bad rule")
	}
}

func TestSaveIsAtomicAndPrivate(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "firewall.json")
	writeFile(t, p, "old")
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, sampleState()); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode() != 0o600 {
		t.Fatalf("mode %v %v", fi.Mode(), err)
	}
	// The rule file and its last good copy, both private, and no temporary file.
	names, _ := os.ReadDir(dir)
	if len(names) != 2 || names[1].Name() != filepath.Base(p)+copySuffix {
		t.Fatalf("files left: %v", names)
	}
	if fi, err := os.Lstat(p + copySuffix); err != nil || fi.Mode() != 0o600 {
		t.Fatalf("copy %v %v", fi, err)
	}
	// A refused state leaves the old file as it was and no temporary file.
	bad := sampleState()
	bad.Version = 3
	if err := Save(p, bad); err == nil {
		t.Fatal("bad state saved")
	}
	if s, err := Load(p); err != nil || len(s.Rules) != 3 {
		t.Fatalf("old file changed: %v", err)
	}
	// No folder is made.
	if err := Save(filepath.Join(dir, "missing", "firewall.json"), sampleState()); err == nil {
		t.Fatal("Save made a folder")
	}
	names, _ = os.ReadDir(dir)
	if len(names) != 2 {
		t.Fatalf("files left: %v", names)
	}
}

func TestLoadDropsARuleWhoseUntilIsNotANumber(t *testing.T) {
	good := `{"id":"` + idN(1) + `","action":"block","kind":"domain","value":"keep.example","direction":"out"}`
	for _, until := range []string{`"soon"`, `1.5`, `true`, `{"a":1}`, `1e40`, `99999999999999999999`, `[1]`} {
		bad := `{"id":"` + idN(0) + `","action":"allow","kind":"domain","value":"example.com","direction":"both","until":` + until + `}`
		p := filepath.Join(t.TempDir(), "firewall.json")
		writeFile(t, p, `{"version":1,"enabled":true,"rules":[`+bad+`,`+good+`],"lists":{}}`)
		s, err := Load(p)
		if err != nil {
			t.Errorf("until %s: %v", until, err)
			continue
		}
		if !s.Enabled || len(s.Rules) != 1 || s.Rules[0].Value != "keep.example" {
			t.Errorf("until %s: rules %+v", until, s.Rules)
		}
	}
}

func TestLoadStillFailsOnABrokenFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "firewall.json")
	for _, body := range []string{
		`{"version":1,"enabled":true,"rules":[{"id":"` + idN(0) + `","action":"allow","kind":"domain","value":"example.com","direction":"both","until":"x","extra":1}],"lists":{}}`,
		`{"version":1,"enabled":true,"rules":[{"id":"` + idN(0) + `","action":"allow","kind":"domain","value":"example.com","direction":"both","until":"x"}`,
		`{"version":1,"enabled":true,"rules":"no","lists":{}}`,
		`{"version":1,"enabled":true,"rules":[{"id":1}],"lists":{}}`,
	} {
		writeFile(t, p, body)
		mustRefuse(t, p, body)
	}
}

func TestARequestWithABadUntilIsStillRefused(t *testing.T) {
	for _, until := range []string{`"soon"`, `1.5`, `true`, `1e40`} {
		var r Rule
		body := `{"action":"allow","kind":"domain","value":"example.com","direction":"both","until":` + until + `}`
		if err := json.Unmarshal([]byte(body), &r); err == nil {
			t.Errorf("until %s was taken: %+v", until, r)
		}
	}
	neg := rule(Allow, KindDomain, "example.com", Both)
	neg.Until = -1
	if _, err := neg.withID(idN(0)).Normalized(); err == nil {
		t.Error("a negative end time was taken")
	}
}

// A damaged timed allow drops only itself; a damaged block still makes the file
// a damaged one.
func TestADamagedTimedAllowDropsOnlyItself(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firewall.json")
	file := func(action string) {
		body := `{"version":1,"enabled":true,"lists":{},"rules":[` +
			`{"id":"0123456789abcdef","action":"block","kind":"ip","value":"203.0.113.7","direction":"out"},` +
			`{"id":"1123456789abcdef","action":"` + action + `","kind":"domain","value":"bad name","direction":"out","until":4000000000}]}`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file("allow")
	if st, err := Load(path); err != nil || len(st.Rules) != 1 || !st.Enabled {
		t.Errorf("%+v %v", st, err)
	}
	file("block")
	if st, err := Load(path); err == nil {
		t.Errorf("a damaged block was dropped: %+v", st)
	}
}
