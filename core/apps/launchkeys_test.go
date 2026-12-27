package apps

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func launchPlist(body string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>` + body + `</dict></plist>`)
}

func isShell(p string) bool { return p == "/bin/bash" || p == "/usr/bin/python3" }

func TestParseLaunchKeysNamedKeys(t *testing.T) {
	data := launchPlist(`
<key>Label</key><string>com.example.job</string>
<key>ProgramArguments</key><array><string>/bin/bash</string><string>-c</string><string>/opt/x/run.sh</string></array>
<key>BundleProgram</key><string>Contents/MacOS/helper</string>
<key>Disabled</key><false/>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>StartInterval</key><integer>300</integer>
<key>StartCalendarInterval</key><array><dict><key>Hour</key><integer>3</integer></dict></array>
<key>WatchPaths</key><array><string>/tmp/w</string></array>
<key>AssociatedBundleIdentifiers</key><array><string>com.example.a</string><string>com.example.b</string></array>
`)
	k, err := ParseLaunchKeys(data, "t.plist", isShell)
	if err != nil {
		t.Fatal(err)
	}
	if k.Label != "com.example.job" || k.Program != "/bin/bash" || k.Script != "/opt/x/run.sh" || k.BundleProgram != "Contents/MacOS/helper" {
		t.Errorf("strings: %+v", k)
	}
	if k.Disabled == nil || *k.Disabled || k.DisabledBad || !k.RunAtLoad || !k.KeepAlive || k.Interval != 300 || !k.Calendar || !k.WatchPaths {
		t.Errorf("flags: %+v", k)
	}
	if !reflect.DeepEqual(k.Associated, []string{"com.example.a", "com.example.b"}) || k.AssociatedBad {
		t.Errorf("associated: %+v", k)
	}
}

// The program is Program, else the first argument; the script is kept only
// for an interpreter.
func TestParseLaunchKeysProgramAndScript(t *testing.T) {
	args := `<key>ProgramArguments</key><array><string>%s</string><string>--flag</string><string>/opt/x/run.sh</string></array>`
	for name, c := range map[string]struct {
		body, program, script string
	}{
		"first argument":        {fmt.Sprintf(args, "/usr/bin/python3"), "/usr/bin/python3", "/opt/x/run.sh"},
		"program key wins":      {`<key>Program</key><string>/bin/bash</string>` + fmt.Sprintf(args, "other"), "/bin/bash", "/opt/x/run.sh"},
		"not an interpreter":    {fmt.Sprintf(args, "/usr/local/bin/tool"), "/usr/local/bin/tool", ""},
		"no absolute argument":  {`<key>ProgramArguments</key><array><string>/bin/bash</string><string>-c</string><string>relative.sh</string></array>`, "/bin/bash", ""},
		"command line, spaces":  {`<key>ProgramArguments</key><array><string>/bin/bash</string><string>-c</string><string>/opt/x/run.sh --token abc</string></array>`, "/bin/bash", ""},
		"only the program":      {`<key>ProgramArguments</key><array><string>/bin/bash</string></array>`, "/bin/bash", ""},
		"empty argument list":   {`<key>ProgramArguments</key><array/>`, "", ""},
		"argument not a string": {`<key>ProgramArguments</key><array><integer>1</integer></array>`, "", ""},
		"program not a string":  {`<key>Program</key><integer>1</integer>`, "", ""},
	} {
		k, err := ParseLaunchKeys(launchPlist(c.body), "t", isShell)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if k.Program != c.program || k.Script != c.script {
			t.Errorf("%s: program %q script %q, want %q and %q", name, k.Program, k.Script, c.program, c.script)
		}
	}
	// A nil interpreter test never keeps a script.
	k, _ := ParseLaunchKeys(launchPlist(fmt.Sprintf(args, "/usr/bin/python3")), "t", nil)
	if k.Script != "" {
		t.Errorf("script %q without an interpreter test", k.Script)
	}
}

func TestParseLaunchKeysWrongTypesAreLeftOut(t *testing.T) {
	k, err := ParseLaunchKeys(launchPlist(`
<key>Label</key><integer>3</integer>
<key>Disabled</key><string>yes</string>
<key>RunAtLoad</key><string>yes</string>
<key>KeepAlive</key><string>yes</string>
<key>StartInterval</key><string>5</string>
<key>StartCalendarInterval</key><string>x</string>
<key>WatchPaths</key><array/>
<key>AssociatedBundleIdentifiers</key><integer>1</integer>
`), "t", isShell)
	if err != nil {
		t.Fatal(err)
	}
	if k.Label != "" || k.Disabled != nil || !k.DisabledBad || k.RunAtLoad || k.KeepAlive || k.Interval != 0 || k.Calendar || k.WatchPaths || len(k.Associated) != 0 || !k.AssociatedBad {
		t.Errorf("%+v", k)
	}
	k, _ = ParseLaunchKeys(launchPlist(`<key>AssociatedBundleIdentifiers</key><string>com.example.one</string><key>Disabled</key><true/>`), "t", nil)
	if !reflect.DeepEqual(k.Associated, []string{"com.example.one"}) || k.Disabled == nil || !*k.Disabled {
		t.Errorf("single string: %+v", k)
	}
	k, _ = ParseLaunchKeys(launchPlist(`<key>AssociatedBundleIdentifiers</key><array><string>com.example.one</string><integer>2</integer></array>`), "t", nil)
	if !reflect.DeepEqual(k.Associated, []string{"com.example.one"}) || !k.AssociatedBad {
		t.Errorf("mixed list: %+v", k)
	}
}

func TestParseLaunchKeysBadInput(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":    nil,
		"garbage":  []byte("not a plist"),
		"an array": []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><array/></plist>`),
	} {
		if _, err := ParseLaunchKeys(data, "t.plist", isShell); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Nothing outside the named keys is in the result: a token in the arguments,
// in the environment and in a key of no meaning is in no field of it.
func TestParseLaunchKeysDropsEverythingElse(t *testing.T) {
	const token = "TOKEN-9f3a1c77d2b04e55"
	data := launchPlist(`
<key>Label</key><string>com.example.job</string>
<key>ProgramArguments</key><array><string>/usr/local/bin/tool</string><string>--token</string><string>` + token + `-arg</string><string>/opt/` + token + `-path</string></array>
<key>EnvironmentVariables</key><dict><key>API_KEY</key><string>` + token + `-env</string></dict>
<key>SomethingMadeUp</key><string>` + token + `-made</string>
<key>StandardOutPath</key><string>/tmp/` + token + `-out</string>
`)
	k, err := ParseLaunchKeys(data, "t", isShell)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%#v", k); strings.Contains(got, "TOKEN") {
		t.Errorf("a token is in the result: %s", got)
	}
	// An interpreter keeps the script and nothing else of the arguments.
	data = launchPlist(`<key>ProgramArguments</key><array><string>/bin/bash</string><string>--token</string><string>` + token + `-arg</string><string>/opt/run.sh</string><string>` + token + `-late</string></array>`)
	k, _ = ParseLaunchKeys(data, "t", isShell)
	if got := fmt.Sprintf("%#v", k); strings.Contains(got, "TOKEN") || k.Script != "/opt/run.sh" {
		t.Errorf("interpreter: %s", got)
	}
}

func TestParseStringMap(t *testing.T) {
	data := launchPlist(`
<key>com.example.helper</key><string>com.example.app</string>
<key>com.example.other</key><string>/Applications/Other.app</string>
<key>nested</key><dict><key>a</key><string>b</string></dict>
<key>number</key><integer>3</integer>
`)
	m, skipped, err := ParseStringMap(data, "m.plist")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"com.example.helper": "com.example.app", "com.example.other": "/Applications/Other.app"}
	if !reflect.DeepEqual(m, want) || skipped != 2 {
		t.Errorf("map %v skipped %d", m, skipped)
	}
	if m, skipped, err := ParseStringMap(launchPlist(""), "m"); err != nil || len(m) != 0 || skipped != 0 {
		t.Errorf("empty dictionary: %v %d %v", m, skipped, err)
	}
	for name, d := range map[string][]byte{"empty": nil, "garbage": []byte("x"), "array": []byte(`<?xml version="1.0"?><plist version="1.0"><array/></plist>`)} {
		if _, _, err := ParseStringMap(d, "m"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// A program or script is kept only when it is an absolute path that cannot
// hold a secret. Mutation caught: the rule dropped from the program or from
// the script.
func TestParseLaunchKeysKeepsOnlyShownPaths(t *testing.T) {
	curl := launchPlist(`<key>ProgramArguments</key><array><string>/usr/bin/curl -H Authorization:SECRET</string></array>`)
	k, err := ParseLaunchKeys(curl, "t", isShell)
	if err != nil {
		t.Fatal(err)
	}
	if k.Program != "" || !k.ProgramHidden || strings.Contains(fmt.Sprintf("%#v", k), "SECRET") {
		t.Errorf("a command line in one string: %#v", k)
	}
	push := launchPlist(`<key>ProgramArguments</key><array><string>/bin/bash</string><string>-c</string><string>/usr/local/bin/push?token=SECRET</string></array>`)
	k, _ = ParseLaunchKeys(push, "t", isShell)
	if k.Program != "/bin/bash" || k.Script != "" || k.ProgramHidden || strings.Contains(fmt.Sprintf("%#v", k), "SECRET") {
		t.Errorf("a script with a token: %#v", k)
	}
	// The same through the Program key.
	k, _ = ParseLaunchKeys(launchPlist(`<key>Program</key><string>/opt/x y/run</string>`), "t", nil)
	if k.Program != "" || !k.ProgramHidden {
		t.Errorf("a program with a space: %#v", k)
	}
	k, _ = ParseLaunchKeys(launchPlist(`<key>ProgramArguments</key><array><string>tool</string></array>`), "t", nil)
	if k.Program != "" || !k.ProgramHidden {
		t.Errorf("a name that is not a path: %#v", k)
	}
}

func TestShownPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/usr/bin/x": true, "/a": true, "/Users/x/bin/run.sh": true, "/a-b_c.d/e+f": true,
		"": false, "x": false, "./x": false, "/a b": false, "/a\tb": false, "/a\nb": false, "/a\x00b": false,
		"/a?b": false, "/a=b": false, "/a@b": false, "/a:b": false, "/a\x7fb": false,
		"/" + strings.Repeat("a", 1023): true, "/" + strings.Repeat("a", 1024): false,
	} {
		if got := ShownPath(p); got != want {
			t.Errorf("%q: %v want %v", p, got, want)
		}
	}
}
