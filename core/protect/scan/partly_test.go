//go:build preentest

package scan

import (
	"encoding/hex"
	"os"
	"slices"
	"testing"

	"github.com/iRavenIO/preen/core/protect/rules"
)

const lateMark = "PREEN-MADE-UP-MARK"

// big writes a sparse program a little over 64 MiB with the mark at an offset.
func (x *fx) big(p string, at int64) {
	x.t.Helper()
	x.put(p, macho(""), 0o755)
	f, err := os.OpenFile(x.disk(p), os.O_WRONLY, 0)
	if err != nil {
		x.t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(rules.YaraMax + 4096); err != nil {
		x.t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(lateMark), at); err != nil {
		x.t.Fatal(err)
	}
}

func markRule(sev string) rules.PreenEntry {
	return rules.PreenEntry{ID: "test.mark", Family: "F", Severity: sev, Desc: "d",
		Bytes: []string{hex.EncodeToString([]byte(lateMark))}}
}

func TestProgramReadInPartIsNotClean(t *testing.T) {
	x := newFx(t)
	p := testHome + "/Downloads/big"
	x.big(p, rules.YaraMax+100)
	o := x.opts(markRule("malware"))
	line := p + " (checked only in the first 64 MB)"

	for name, r := range map[string]Result{"scan": x.scan(o), "file": x.one(o, p), "path": x.checkPath(o, p)} {
		if r.Verdict != VerdictIncomplete || len(r.Findings) != 0 || !slices.Equal(r.Incomplete, []string{line}) || r.Cancelled {
			t.Errorf("%s: %s %v %v", name, r.Verdict, r.Incomplete, r.Findings)
		}
	}
	c := x.checker(o)
	for _, program := range []bool{true, false} {
		r := x.check(c, p, program)
		if r.Verdict != CheckUnknown || !r.PartOnly || r.Why != partHead {
			t.Errorf("check, program %v: %+v", program, r)
		}
	}
}

func TestMarkInThePartReadIsFound(t *testing.T) {
	for sev, want := range map[string]CheckVerdict{"malware": CheckMalware, "adware": CheckUnwanted} {
		x := newFx(t)
		p := testHome + "/Downloads/big"
		x.big(p, 100)
		o := x.opts(markRule(sev))
		for name, r := range map[string]Result{"scan": x.scan(o), "file": x.one(o, p)} {
			if r.Verdict != VerdictFound || find(r, p) == nil {
				t.Errorf("%s, %s: %s %v", sev, name, r.Verdict, r.Incomplete)
			}
		}
		if r := x.check(x.checker(o), p, true); r.Verdict != want || r.PartOnly {
			t.Errorf("%s: %+v", sev, r)
		}
	}
}
