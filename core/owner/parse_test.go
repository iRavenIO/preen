package owner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
)

func recorded(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "catalogue", "testdata", "tools", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func builtinTool(t *testing.T, id string) catalogue.Tool {
	t.Helper()
	catalogueRoot(t)
	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	tool, ok := c.Tool(id)
	if !ok {
		t.Fatalf("tool %q missing", id)
	}
	return tool
}

func builtinList(t *testing.T, tool, name string) catalogue.ToolList {
	t.Helper()
	for _, l := range builtinTool(t, tool).Lists {
		if l.Name == name {
			return l
		}
	}
	t.Fatalf("list %s/%s missing", tool, name)
	return catalogue.ToolList{}
}

func builtinEntry(t *testing.T, id string) catalogue.Entry {
	t.Helper()
	catalogueRoot(t)
	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := c.Entry(id)
	if !ok {
		t.Fatalf("entry %q missing", id)
	}
	return e
}

func TestParseSimctlDevices(t *testing.T) {
	l := builtinList(t, "xcrun", "devices")
	recs, err := parseList(l, recorded(t, "simctl-devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1: %+v", len(recs), recs)
	}
	r := recs[0]
	if r.Fields["udid"] != "A1B2C3D4-0000-4000-8000-000000000001" || r.Fields["name"] != "Test iPhone" ||
		r.Fields["isAvailable"] != "true" || r.Fields["state"] != "Shutdown" {
		t.Errorf("fields %+v", r.Fields)
	}
	if !strings.HasSuffix(r.Path, "/data") || r.Path != r.Fields["dataPath"] {
		t.Errorf("path %q", r.Path)
	}
	if _, ok := r.Fields["logPath"]; ok {
		t.Error("a field that was not named is kept")
	}
	if len(r.Fields) != len(l.Fields) {
		t.Errorf("%d fields, want %d", len(r.Fields), len(l.Fields))
	}
}

func TestParseSimctlDevicesUnavailable(t *testing.T) {
	l := builtinList(t, "xcrun", "devices")
	recs, err := parseList(l, recorded(t, "simctl-devices-unavailable.json"))
	if err != nil {
		t.Fatal(err)
	}
	var no int
	for _, r := range recs {
		if r.Fields["isAvailable"] == "false" {
			no++
		}
	}
	if len(recs) < 2 || no != 1 {
		t.Errorf("records %d, unavailable %d", len(recs), no)
	}
}

func TestParseSimctlRuntimes(t *testing.T) {
	l := builtinList(t, "xcrun", "runtimes")
	recs, err := parseList(l, recorded(t, "simctl-runtime-list.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 {
		t.Fatal("no runtimes")
	}
	for _, r := range recs {
		if r.Fields["identifier"] == "" || r.Fields["build"] == "" {
			t.Errorf("record %+v", r.Fields)
		}
		if r.Path != r.Fields["mountPath"] {
			t.Errorf("path %q, mountPath %q", r.Path, r.Fields["mountPath"])
		}
	}
	// Order does not depend on map order.
	again, _ := parseList(l, recorded(t, "simctl-runtime-list.json"))
	for i := range recs {
		if recs[i].Fields["identifier"] != again[i].Fields["identifier"] {
			t.Fatal("the order of records changes between runs")
		}
	}
}

func TestParseJSONMissingFieldsAndShapes(t *testing.T) {
	l := catalogue.ToolList{Parse: catalogue.ParseJSON, Field: "a.b", Fields: []string{"x", "y.z", "n", "nil", "flag"}, PathField: "x"}
	recs, err := parseList(l, []byte(`{"a":{"b":[{"x":"/p","y":{"z":"deep"},"n":12345678901234567890,"nil":null,"flag":false},{"x":"/q"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("%+v", recs)
	}
	f := recs[0].Fields
	if f["x"] != "/p" || f["y.z"] != "deep" || f["n"] != "12345678901234567890" || f["nil"] != "" || f["flag"] != "false" {
		t.Errorf("fields %+v", f)
	}
	if recs[0].Path != "/p" || recs[1].Path != "/q" || recs[1].Fields["n"] != "" {
		t.Errorf("records %+v", recs)
	}
}

func TestParseJSONMalformed(t *testing.T) {
	l := catalogue.ToolList{Parse: catalogue.ParseJSON, Field: "devices", Fields: []string{"udid"}}
	for name, in := range map[string]string{
		"empty":         ``,
		"not json":      `devices: none`,
		"truncated":     `{"devices":{"r":[{"udid":"a"`,
		"two values":    `{"devices":{}} {"devices":{}}`,
		"missing field": `{"other":{}}`,
		"scalar":        `{"devices":7}`,
		"item scalar":   `{"devices":{"r":[1]}}`,
		"value scalar":  `{"devices":{"r":"x"}}`,
	} {
		if recs, err := parseList(l, []byte(in)); err == nil {
			t.Errorf("%s: accepted: %+v", name, recs)
		}
	}
}

func TestParseJSONTooMany(t *testing.T) {
	l := catalogue.ToolList{Parse: catalogue.ParseJSON, Fields: []string{"a"}}
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i <= MaxRecords; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("{}")
	}
	b.WriteString("]")
	if _, err := parseList(l, []byte(b.String())); err == nil {
		t.Error("more than the cap was accepted")
	}
}

func TestParseOllamaTable(t *testing.T) {
	l := builtinList(t, "ollama", "models")
	recs, err := parseList(l, recorded(t, "ollama-list.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("%+v", recs)
	}
	a, b := recs[0].Fields, recs[1].Fields
	if a["name"] != "huihui_ai/gemma-4-abliterated:12b-qat" || a["id"] != "00d9951e4140" || a["size"] != "7.6 GB" || a["modified"] != "7 days ago" {
		t.Errorf("first %+v", a)
	}
	if b["name"] != "nomic-embed-text:latest" || b["size"] != "274 MB" || b["modified"] != "7 weeks ago" {
		t.Errorf("second %+v", b)
	}
	if recs[0].Path != "" {
		t.Errorf("path %q", recs[0].Path)
	}
}

func TestParseTableEdges(t *testing.T) {
	l := catalogue.ToolList{Parse: catalogue.ParseTable, Header: []string{"NAME", "SIZE"}, Fields: []string{"name", "size"}}
	hdr := "NAME      SIZE\n"
	if recs, err := parseList(l, []byte(hdr)); err != nil || len(recs) != 0 {
		t.Errorf("header only: %v %v", recs, err)
	}
	if recs, err := parseList(l, []byte(hdr+"short\n\n")); err != nil || len(recs) != 1 || recs[0].Fields["size"] != "" {
		t.Errorf("short row: %v %v", recs, err)
	}
	if recs, err := parseList(l, []byte(hdr+"ünï/é:1   1 GB\n")); err != nil || recs[0].Fields["name"] != "ünï/é:1" || recs[0].Fields["size"] != "1 GB" {
		t.Errorf("wide runes: %v %v", recs, err)
	}
}

func TestParseTableMalformed(t *testing.T) {
	l := builtinList(t, "ollama", "models")
	for name, in := range map[string]string{
		"empty":        "",
		"blank":        "\n\n",
		"other header": "NAME  ID  SIZE  CHANGED\nx  y  z  w\n",
		"fewer words":  "NAME  ID  SIZE\nx  y  z\n",
		"extra word":   "NAME  ID  SIZE  MODIFIED  MORE\n",
		"json":         `{"models":[]}`,
		"misaligned":   "NAME      ID        SIZE      MODIFIED\nabcdefghijkl  1  2  3\n",
		"bad utf8":     "NAME      ID        SIZE      MODIFIED\n\xff\xfe\n",
	} {
		if recs, err := parseList(l, []byte(in)); err == nil {
			t.Errorf("%s: accepted: %+v", name, recs)
		}
	}
}

func TestParseLocate(t *testing.T) {
	line := &catalogue.Locate{Parse: catalogue.ParseLine}
	got, err := parseLocate(line, []byte("  /Users/x/go/pkg/mod \n\n"))
	if err != nil || len(got) != 1 || got[0] != "/Users/x/go/pkg/mod" {
		t.Errorf("line: %v %v", got, err)
	}
	js := &catalogue.Locate{Parse: catalogue.ParseJSON, Field: "a.dir"}
	got, err = parseLocate(js, []byte(`{"a":{"dir":"/x/y"}}`))
	if err != nil || len(got) != 1 || got[0] != "/x/y" {
		t.Errorf("json string: %v %v", got, err)
	}
	got, err = parseLocate(js, []byte(`{"a":{"dir":["/x/y","/z"]}}`))
	if err != nil || len(got) != 2 {
		t.Errorf("json array: %v %v", got, err)
	}
	for name, tc := range map[string]struct {
		l  *catalogue.Locate
		in string
	}{
		"line empty":       {line, "\n \n"},
		"line relative":    {line, "x/y\n"},
		"line unclean":     {line, "/x/../y\n"},
		"line trailing /":  {line, "/x/\n"},
		"line root":        {line, "/\n"},
		"line one bad":     {line, "/ok\nbad\n"},
		"json not json":    {js, "/x"},
		"json no field":    {js, `{"a":{}}`},
		"json number":      {js, `{"a":{"dir":3}}`},
		"json array mixed": {js, `{"a":{"dir":["/x",3]}}`},
		"json empty array": {js, `{"a":{"dir":[]}}`},
		"json relative":    {js, `{"a":{"dir":"rel"}}`},
	} {
		if got, err := parseLocate(tc.l, []byte(tc.in)); err == nil {
			t.Errorf("%s: accepted %v", name, got)
		}
	}
}

func TestCommandArgs(t *testing.T) {
	dev := builtinEntry(t, "developer.simulators.unavailable")
	const id = "A1B2C3D4-0000-4000-8000-000000000001"
	got, err := CommandArgs(dev, id)
	if err != nil || strings.Join(got, "|") != "--no-cache|simctl|delete|"+id {
		t.Fatalf("%v %v", got, err)
	}
	for name, v := range map[string]string{
		"empty":        "",
		"dash":         "-" + id[1:],
		"double dash":  "--force",
		"lower case":   strings.ToLower(id),
		"suffix":       id + "x",
		"prefix":       "x" + id,
		"newline":      id + "\n",
		"nul":          id + "\x00",
		"space":        id + " ",
		"another flag": "-f " + id,
	} {
		if got, err := CommandArgs(dev, v); err == nil {
			t.Errorf("%s: accepted %v", name, got)
		}
	}
	// A value that has no placeholder to go to, and a placeholder with no value.
	fixed := catalogue.Entry{Args: []string{"clean", "-modcache"}}
	if got, err := CommandArgs(fixed, ""); err != nil || len(got) != 2 {
		t.Errorf("fixed args: %v %v", got, err)
	}
	if _, err := CommandArgs(fixed, "x"); err == nil {
		t.Error("a value without a placeholder was accepted")
	}
	// A pattern that would let the checks pass is still stopped by the fixed ones.
	loose := catalogue.Entry{Args: []string{"x", "{value}"}}
	if _, err := CommandArgs(loose, "a"); err == nil {
		t.Error("a placeholder without a pattern was accepted")
	}
	twice := catalogue.Entry{Args: []string{"{value}", "{value}"}}
	if _, err := CommandArgs(twice, "a"); err == nil {
		t.Error("two placeholders were accepted")
	}
}

func TestCommandArgsEveryBuiltinEntry(t *testing.T) {
	catalogueRoot(t)
	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Entries() {
		if e.Remove != catalogue.RemoveCommand {
			continue
		}
		hasValue := false
		for _, a := range e.Args {
			hasValue = hasValue || a == "{value}"
		}
		if !hasValue {
			if _, err := CommandArgs(e, ""); err != nil {
				t.Errorf("%s: %v", e.ID, err)
			}
			continue
		}
		if _, err := CommandArgs(e, ""); err == nil {
			t.Errorf("%s: empty value accepted", e.ID)
		}
	}
}

func TestListRecordPathIsChecked(t *testing.T) {
	l := catalogue.ToolList{Parse: catalogue.ParseJSON, Fields: []string{"name", "p"}, PathField: "p"}
	for name, in := range map[string]string{
		"relative":      `[{"name":"a","p":"x/y"}]`,
		"dot dot":       `[{"name":"a","p":"/x/../y"}]`,
		"dot":           `[{"name":"a","p":"/x/./y"}]`,
		"double slash":  `[{"name":"a","p":"/x//y"}]`,
		"trailing /":    `[{"name":"a","p":"/x/"}]`,
		"nul":           `[{"name":"a","p":"/x\u0000y"}]`,
		"root":          `[{"name":"a","p":"/"}]`,
		"empty":         `[{"name":"a","p":""}]`,
		"object":        `[{"name":"a","p":{"q":"/x"}}]`,
		"array":         `[{"name":"a","p":["/x"]}]`,
		"number":        `[{"name":"a","p":7}]`,
		"null":          `[{"name":"a","p":null}]`,
		"missing":       `[{"name":"a"}]`,
		"second is bad": `[{"name":"a","p":"/ok"},{"name":"b","p":"rel"}]`,
	} {
		_, err := parseList(l, []byte(in))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "record") {
			t.Errorf("%s: the error does not name the record: %v", name, err)
		}
	}
	recs, err := parseList(l, []byte(`[{"name":"a","p":"/x/y"}]`))
	if err != nil || recs[0].Path != "/x/y" {
		t.Errorf("%v %v", recs, err)
	}
	// A table with a path column is held to the same rule.
	tl := catalogue.ToolList{Parse: catalogue.ParseTable, Header: []string{"NAME", "WHERE"}, Fields: []string{"name", "where"}, PathField: "where"}
	if _, err := parseList(tl, []byte("NAME  WHERE\na     rel\n")); err == nil {
		t.Error("a relative table path was accepted")
	}
	if recs, err := parseList(tl, []byte("NAME  WHERE\na     /p/q\n")); err != nil || recs[0].Path != "/p/q" {
		t.Errorf("%v %v", recs, err)
	}
}

func TestCommandArgsSlashValues(t *testing.T) {
	e := builtinEntry(t, "ai.ollama.models")
	for _, ok := range []string{"nomic-embed-text:latest", "huihui_ai/gemma-4-abliterated:12b-qat", "a/b/c"} {
		if _, err := CommandArgs(e, ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"a//b", "a/", "a/./b", "a/../b", "a/b/.", "a/b/..", "x/..", "a/b//"} {
		if got, err := CommandArgs(e, bad); err == nil {
			t.Errorf("%s accepted: %v", bad, got)
		}
	}
	// A pattern that lets "/" lead is also stopped.
	if got, err := CommandArgs(e, "/etc"); err == nil {
		t.Errorf("accepted %v", got)
	}
}
