package helper

import (
	"encoding/xml"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The launch daemon property list of the helper lives in the app bundle
// sources. The Makefile copies it to Contents/Library/LaunchDaemons.
const daemonPlistPath = "../../app/Bundle/dev.koushamad.preen.helper.plist"

// plistTop reads the keys of the top dict of a property list as flat text:
// a string or a boolean as its text, a dict as "{k=v,...}", an array as
// "[a,b]". Nothing is guessed: an element it does not know fails the test.
func plistTop(t *testing.T, b []byte) map[string]string {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(string(b)))
	d.Strict = true
	d.Entity = xml.HTMLEntity
	var value func(start xml.StartElement) string
	value = func(start xml.StartElement) string {
		switch start.Name.Local {
		case "string":
			var s string
			if err := d.DecodeElement(&s, &start); err != nil {
				t.Fatal(err)
			}
			return s
		case "true", "false":
			_ = d.Skip()
			return start.Name.Local
		case "array":
			var parts []string
			for {
				tok, err := d.Token()
				if err != nil {
					t.Fatal(err)
				}
				switch e := tok.(type) {
				case xml.StartElement:
					parts = append(parts, value(e))
				case xml.EndElement:
					return "[" + strings.Join(parts, ",") + "]"
				}
			}
		case "dict":
			m := dictOf(t, d, value)
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			// Stable text for a nested dict.
			for i := range keys {
				for j := i + 1; j < len(keys); j++ {
					if keys[j] < keys[i] {
						keys[i], keys[j] = keys[j], keys[i]
					}
				}
			}
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, k+"="+m[k])
			}
			return "{" + strings.Join(parts, ",") + "}"
		}
		t.Fatalf("unknown plist element %s", start.Name.Local)
		return ""
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			t.Fatal("no dict in the property list")
		}
		if err != nil {
			t.Fatal(err)
		}
		if s, ok := tok.(xml.StartElement); ok && s.Name.Local == "dict" {
			return dictOf(t, d, value)
		}
	}
}

// dictOf reads the children of a dict whose start element was just read.
func dictOf(t *testing.T, d *xml.Decoder, value func(xml.StartElement) string) map[string]string {
	t.Helper()
	out := map[string]string{}
	key := ""
	for {
		tok, err := d.Token()
		if err != nil {
			t.Fatal(err)
		}
		switch e := tok.(type) {
		case xml.StartElement:
			if e.Name.Local == "key" {
				if err := d.DecodeElement(&key, &e); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if key == "" {
				t.Fatalf("a value with no key: %s", e.Name.Local)
			}
			if _, dup := out[key]; dup {
				t.Fatalf("the key %s is twice in the plist", key)
			}
			out[key] = value(e)
			key = ""
		case xml.EndElement:
			return out
		}
	}
}

// The helper starts at boot, so the firewall the person turned on is applied
// again after a restart of the Mac. The Mach
// services start it on demand, and there is no KeepAlive.
func TestDaemonPlistRunsAtLoad(t *testing.T) {
	b, err := os.ReadFile(daemonPlistPath)
	if err != nil {
		t.Fatal(err)
	}
	got := plistTop(t, b)
	want := map[string]string{
		"Label":                       "dev.koushamad.preen.helper",
		"BundleProgram":               "Contents/MacOS/preen-helper",
		"MachServices":                "{dev.koushamad.preen.helper=true,dev.koushamad.preen.helper.monitor=true,dev.koushamad.preen.helper.network=true}",
		"AssociatedBundleIdentifiers": "[dev.koushamad.preen]",
		"ProcessType":                 "Interactive",
		"RunAtLoad":                   "true",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the daemon plist is %v, want %v", got, want)
	}
	// A plist without RunAtLoad, with it false, or with a KeepAlive added does
	// not pass.
	for name, edit := range map[string]func(string) string{
		"no RunAtLoad": func(s string) string { return strings.Replace(s, "<key>RunAtLoad</key>\n\t<true/>\n", "", 1) },
		"RunAtLoad false": func(s string) string {
			return strings.Replace(s, "<key>RunAtLoad</key>\n\t<true/>", "<key>RunAtLoad</key>\n\t<false/>", 1)
		},
		"KeepAlive added": func(s string) string {
			return strings.Replace(s, "</dict>\n</plist>", "<key>KeepAlive</key><true/></dict>\n</plist>", 1)
		},
	} {
		mod := edit(string(b))
		if mod == string(b) {
			t.Fatalf("%s: the edit changed nothing", name)
		}
		if reflect.DeepEqual(plistTop(t, []byte(mod)), want) {
			t.Errorf("%s: the changed plist still passes", name)
		}
	}
}
