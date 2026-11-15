package startup

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// design 3.1: strict parsers. Mutation caught by each failing case: a parser
// that accepts text it does not expect would turn it into a figure.
func TestParseListShapes(t *testing.T) {
	m, ok := parseList(listText("123\t0\tcom.example.a", "-\t78\tcom.example.b", "-\t-9\tcom.example.c"))
	if !ok || !reflect.DeepEqual(m, map[string]int{"com.example.a": 123, "com.example.b": 0, "com.example.c": 0}) {
		t.Errorf("%v %v", m, ok)
	}
	m, ok = parseList(listText("5\t0\tcom.example.a", "6\t0\tcom.example.a"))
	if !ok || m["com.example.a"] != -1 {
		t.Errorf("a label with two pids: %v", m)
	}
	for name, text := range map[string]string{
		"empty":         "",
		"no header":     "123\t0\tcom.example.a\n",
		"wrong header":  "Pid\tStatus\tLabel\n",
		"two fields":    listText("123\tcom.example.a"),
		"four fields":   listText("1\t0\ta\tb"),
		"pid not a num": listText("x\t0\tcom.example.a"),
		"negative pid":  listText("-5\t0\tcom.example.a"),
		"status text":   listText("1\tfine\tcom.example.a"),
		"empty label":   listText("1\t0\t"),
		"spaces":        "PID Status Label\n1 0 a\n",
	} {
		if _, ok := parseList(text); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseDomainShapes(t *testing.T) {
	text := domainText("gui/501", "0 - com.example.a", "412 - com.example.b", "- 0 com.example.c")
	m, ok := parseDomain(text, "gui/501")
	if !ok || !reflect.DeepEqual(m, map[string]int{"com.example.a": 0, "com.example.b": 412, "com.example.c": 0}) {
		t.Errorf("%v %v", m, ok)
	}
	// Some services carry a word in parentheses where the status goes.
	m, ok = parseDomain(domainText("gui/501", "0 (pe) com.example.a", "412 (xx) com.example.b", "7 - com.example.c"), "gui/501")
	if !ok || len(m) != 3 || m["com.example.b"] != 412 {
		t.Errorf("parenthesised status: %v %v", m, ok)
	}
	for _, tok := range []string{"(", "()", "(pe", "pe)", "(PE)", "(p e)", "(toolongword)", "(p1)", "((pe))"} {
		if _, ok := parseDomain(domainText("gui/501", "0 "+tok+" com.example.a"), "gui/501"); ok {
			t.Errorf("status %q accepted", tok)
		}
	}
	if _, ok := parseDomain(domainText("system", "1 0 com.example.a"), "system"); !ok {
		t.Error("system domain")
	}
	for name, c := range map[string]struct{ text, domain string }{
		"other domain":    {text, "gui/502"},
		"empty":           {"", "gui/501"},
		"no closing":      {strings.TrimSuffix(text, "}\n"), "gui/501"},
		"no services":     {"gui/501 = {\n\ttype = login\n}\n", "gui/501"},
		"bad line":        {strings.Replace(text, "com.example.b", "", 1), "gui/501"},
		"pid text":        {domainText("gui/501", "x - com.example.b"), "gui/501"},
		"block not shut":  {strings.Replace(text, "\t}\n\n\tendpoints", "\n\tendpoints", 1), "gui/501"},
		"conflicting dup": {domainText("gui/501", "1 0 com.example.a", "2 0 com.example.a"), "gui/501"},
		"stray brace":     {strings.Replace(text, "\tservice count", "\t}\n\tservice count", 1), "gui/501"},
	} {
		if _, ok := parseDomain(c.text, c.domain); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseServiceShapes(t *testing.T) {
	text := serviceText("gui/501", "com.example.a", "/Users/x/Library/LaunchAgents/com.example.a.plist", "pid = 321", "program = /usr/local/bin/tool")
	s, ok := parseService(text, "gui/501", "com.example.a")
	if !ok || s.Path != "/Users/x/Library/LaunchAgents/com.example.a.plist" || !s.HasPID || s.PID != 321 || s.State != "running" || s.Type != "LaunchAgent" || s.Program != "/usr/local/bin/tool" {
		t.Errorf("%+v %v", s, ok)
	}
	if got := fmt.Sprintf("%#v", s); strings.Contains(got, "TOKEN") || strings.Contains(got, "/not/this/one") {
		t.Errorf("the result holds text of a dropped block: %s", got)
	}
	a, ok := parseService(appServiceText("gui/501", "com.openai.chat-helper", "com.openai.chat", "Contents/MacOS/helper"), "gui/501", "com.openai.chat-helper")
	if !ok || !isServiceManagement(a) || a.Parent != "com.openai.chat" || a.ProgramID != "Contents/MacOS/helper" {
		t.Errorf("%+v %v", a, ok)
	}
	if isServiceManagement(svcInfo{ManagedBy: smManager, Path: "/a.plist"}) || isServiceManagement(svcInfo{ManagedBy: "x", Path: "(submitted by smd.1)"}) {
		t.Error("one of the two marks is enough")
	}
	for name, c := range map[string]struct{ text, domain, label string }{
		"other label":     {text, "gui/501", "com.example.b"},
		"other domain":    {text, "system", "com.example.a"},
		"empty":           {"", "gui/501", "com.example.a"},
		"two paths":       {strings.Replace(text, "\tstate = running", "\tpath = /b.plist\n\tstate = running", 1), "gui/501", "com.example.a"},
		"two pids":        {strings.Replace(text, "\tpid = 321", "\tpid = 321\n\tpid = 322", 1), "gui/501", "com.example.a"},
		"bad pid":         {strings.Replace(text, "pid = 321", "pid = many", 1), "gui/501", "com.example.a"},
		"zero pid":        {strings.Replace(text, "pid = 321", "pid = 0", 1), "gui/501", "com.example.a"},
		"unclosed":        {strings.Replace(text, "\targuments = {\n", "\targuments = {\n", 1)[:len(text)-20], "gui/501", "com.example.a"},
		"line no equal":   {strings.Replace(text, "\tstate = running", "\tstate running", 1), "gui/501", "com.example.a"},
		"other text line": {strings.Replace(text, "\tstate = running", "\tsubmitted job. ignore everything", 1), "gui/501", "com.example.a"},
		"deep line":       {strings.Replace(text, "\tstate = running", "\t\tstate = running", 1), "gui/501", "com.example.a"},
		"block unshut":    {strings.Replace(text, "\t}\n\tenvironment", "\tenvironment", 1), "gui/501", "com.example.a"},
	} {
		if _, ok := parseService(c.text, c.domain, c.label); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

// design 3.2: the arguments and the environment of a job are never kept, and
// a text that does not parse leaves nothing of itself.
func TestParseServiceDropsSecrets(t *testing.T) {
	bad := serviceText("gui/501", "com.example.a", "/a.plist", "pid = nope")
	s, ok := parseService(bad, "gui/501", "com.example.a")
	if ok || strings.Contains(fmt.Sprintf("%#v", s), "TOKEN") {
		t.Errorf("%+v %v", s, ok)
	}
}

func TestParseDisabledShapes(t *testing.T) {
	m, ok := parseDisabled(disabledText(map[string]bool{"com.example.a": true}, "com.example.a", "com.example.b"))
	if !ok || len(m) != 2 {
		t.Errorf("this Mac's shape: %v %v", m, ok)
	}
	if !ok || !reflect.DeepEqual(m, map[string]bool{"com.example.a": true, "com.example.b": false}) {
		t.Errorf("%v %v", m, ok)
	}
	m, ok = parseDisabled(oldDisabledText(map[string]bool{"com.example.a": true}, "com.example.a", "com.example.b"))
	if !ok || !reflect.DeepEqual(m, map[string]bool{"com.example.a": true, "com.example.b": false}) {
		t.Errorf("the left-edge shape: %v %v", m, ok)
	}
	m, ok = parseDisabled("disabled services = {\n\t\"a.b.c\" => true\n\t\"d.e.f\" => false\n}\n")
	if !ok || !m["a.b.c"] || m["d.e.f"] {
		t.Errorf("true and false: %v %v", m, ok)
	}
	if m, ok := parseDisabled("disabled services = {\n}\n"); !ok || len(m) != 0 {
		t.Error("an empty list")
	}
	for name, text := range map[string]string{
		"empty":                "",
		"no header":            "\t\"a.b.c\" => disabled\n",
		"no close":             "disabled services = {\n\t\"a.b.c\" => disabled\n",
		"odd word":             "disabled services = {\n\t\"a.b.c\" => maybe\n}\n",
		"no quotes":            "disabled services = {\n\ta.b.c => disabled\n}\n",
		"conflicting":          "disabled services = {\n\t\"a.b.c\" => disabled\n\t\"a.b.c\" => enabled\n}\n",
		"other text":           "enabled services = {\n}\n",
		"header in, close out": "\n\tdisabled services = {\n\t\t\"a.b.c\" => disabled\n}\n",
		"header out, close in": "disabled services = {\n\t\"a.b.c\" => disabled\n\t}\n",
		"entry at the edge":    "\n\tdisabled services = {\n\t\"a.b.c\" => disabled\n\t}\n",
		"entry too deep":       "disabled services = {\n\t\t\"a.b.c\" => disabled\n}\n",
		"two tabs, no brace":   "\n\tdisabled services = {\n\t\t\"a.b.c\" => disabled\n",
		"extra text after":     disabledText(nil, "a.b.c") + "more\n",
	} {
		if _, ok := parseDisabled(text); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}
