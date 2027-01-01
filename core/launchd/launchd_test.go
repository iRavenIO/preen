package launchd

import (
	"strings"
	"testing"
)

func TestValidLabel(t *testing.T) {
	bad := []string{"", ".", "..", "a", "a.b", "com.foo", "com..foo", ".com.foo.bar", "com.foo.bar.", "com.foo/bar.x",
		"com.foo bar.x", "com.foo.bar\n", "com.foo.bar\x00", "system/com.foo.bar", "-x.y.z/", "-x.y.z", "com.föö.bar",
		"com.foo.bar;x", "com." + strings.Repeat("a", 200), strings.Repeat("a.", 100) + "a"}
	for _, l := range bad {
		if ValidLabel(l) == nil {
			t.Errorf("accepted %q", l)
		}
	}
	for _, l := range []string{"com.foo.bar", "com.foo-x.bar_y", "a.b.c", "com.example.Daemon.helper2",
		strings.Repeat("a", 66) + "." + strings.Repeat("b", 66) + "." + strings.Repeat("c", 66)} {
		if err := ValidLabel(l); err != nil {
			t.Errorf("refused %q: %v", l, err)
		}
	}
}

func TestParsePrintPath(t *testing.T) {
	ok := "com.x.y = {\n\tactive count = 1\n\tpath = /Library/LaunchDaemons/com.x.y.plist\n\tendpoints = {\n\t\tpath = /elsewhere\n\t}\n}\n"
	if p, found := ParsePrintPath(ok); !found || p != "/Library/LaunchDaemons/com.x.y.plist" {
		t.Errorf("%q %v", p, found)
	}
	for name, text := range map[string]string{
		"none":      "com.x.y = {\n\tstate = running\n}\n",
		"two":       "x = {\n\tpath = /a\n\tpath = /b\n}\n",
		"deep only": "x = {\n\t\tpath = /a\n}\n",
		"empty":     "x = {\n\tpath = \n}\n",
	} {
		if _, found := ParsePrintPath(text); found {
			t.Errorf("%s: found", name)
		}
	}
}
