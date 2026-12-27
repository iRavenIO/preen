package scan

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// A rule that only says "suspicious" must never stand in a group a plan takes
// without the person picking it.
func TestSuspiciousMatchIsNotPicked(t *testing.T) {
	x := newFx(t)
	p := testHome + "/Downloads/a.sh"
	x.put(p, []byte("#!/bin/sh\nexit 0\n# first-mark\n"), 0o755)
	r := x.scan(x.opts(rules.PreenEntry{ID: "s", Family: "F", Severity: "suspicious", Desc: "D.",
		Type: "script", Patterns: []rules.PreenPattern{{Text: "first-mark"}}}))
	f := find(r, p)
	if f == nil || f.Group != GroupSuspicious || f.Severity != "suspicious" || f.RuleID != "s" {
		t.Fatalf("%+v", f)
	}
}

// A field lost between the data file and the matcher would widen a rule.
func TestPreenEntryKeepsEveryField(t *testing.T) {
	e := datafile.MalwareEntry{ID: "i", Family: "f", Severity: "s", Desc: "d", Hash: "h", Team: "t", CDHash: "c",
		Name: "n", Path: "p", Bytes: []string{"b"}, Type: "script", MaxSize: 7, Source: "src",
		Patterns: []datafile.MalwarePattern{{Text: "x", Hex: "y", NoCase: true}}}
	v := reflect.ValueOf(e)
	for i := range v.NumField() {
		if v.Field(i).IsZero() {
			t.Fatalf("set %s here", v.Type().Field(i).Name)
		}
	}
	want, _ := json.Marshal(e)
	got, _ := json.Marshal(preenEntry(e))
	if string(got) != string(want) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
