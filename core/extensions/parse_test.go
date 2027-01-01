package extensions

import (
	"strings"
	"testing"
)

const uu = "\t01234567-89AB-CDEF-0123-456789ABCDEF\t2026-01-02 03:04:05 +0000\t"

func TestParseEveryTagAndBrokenLines(t *testing.T) {
	var in strings.Builder
	for _, tag := range []string{"+", "-", "!", "=", "?", " "} {
		in.WriteString(tag + "    com.x.e(1.0)" + uu + "/Applications/My App.app/Contents/PlugIns/a\tb\x01.appex\n")
	}
	in.WriteString("\n     com.x.null((null))" + uu + "/a.appex\n")
	broken := []string{"garbage", "* com.x(1)" + uu + "/a", "+ com.x(1)\tnot-a-uuid\td\t/a", "+ com.x" + uu + "/a",
		"+ (1)" + uu + "/a", "+ com.x(1)" + uu + "relative", "+ com.x(1)\t/a"}
	in.WriteString(strings.Join(broken, "\n") + "\n")
	in.WriteString(" (19 plug-ins)\n (1 plug-in)\n  (no matches)\n")
	got, skipped := parse([]byte(in.String()))
	if len(got) != 7 || skipped != len(broken) {
		t.Fatalf("%d entries, %d skipped", len(got), skipped)
	}
	want := []string{StateOn, StateOff, StateUnknown, StateUnknown, StateUnknown, StateDefault}
	for i, s := range want {
		if state(got[i].tag) != s || got[i].id != "com.x.e" || got[i].version != "1.0" ||
			got[i].path != "/Applications/My App.app/Contents/PlugIns/a\tb\x01.appex" {
			t.Errorf("%d: %q", i, got[i])
		}
	}
	if got[6].id != "com.x.null" || got[6].version != "(null)" {
		t.Errorf("%q", got[6])
	}
}

func TestCurrentCopy(t *testing.T) {
	got := current([]entry{
		{tag: '=', id: "a", version: "9"}, {tag: '-', id: "a", version: "2"}, {tag: '+', id: "a", version: "10"}, {tag: '=', id: "a", version: "11"},
		{tag: '=', id: "b", version: "1.2"}, {tag: '=', id: "b", version: "1.10"},
	})
	if len(got) != 2 || got[0].version != "10" || got[0].tag != '+' || got[1].version != "1.10" {
		t.Errorf("%q", got)
	}
}

func TestValidID(t *testing.T) {
	for _, id := range []string{"com.example.App_1-x", strings.Repeat("a", 255)} {
		if !ValidID(id) {
			t.Errorf("refused %q", id)
		}
	}
	for _, id := range []string{"", "-e", "-com.x", "a b", "a;b", "a/b", "a\n", "é", strings.Repeat("a", 256)} {
		if ValidID(id) {
			t.Errorf("taken %q", id)
		}
	}
}

func TestOutermostApp(t *testing.T) {
	if g := appOf("/Applications/A.app/Contents/Library/B.app/x.appex"); g != "/Applications/A.app" {
		t.Error(g)
	}
	if g := appOf("/opt/x.appex"); g != "" {
		t.Error(g)
	}
}

func TestCompareVersionsOfAnySize(t *testing.T) {
	big := "9223372036854775807"
	if compareVersions(big, "-1") <= 0 || compareVersions("-1", big) >= 0 || compareVersions(big, big) != 0 {
		t.Errorf("%d %d", compareVersions(big, "-1"), compareVersions("-1", big))
	}
}
