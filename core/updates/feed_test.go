package updates

import (
	"encoding/base64"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

var sig = base64.StdEncoding.EncodeToString(make([]byte, 64))

func feedOf(items string) []byte {
	return []byte(`<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle" xmlns:dc="http://purl.org/dc/elements/1.1/">
<channel><title>App</title><link>https://feed.example.com/</link>` + items + `</channel></rss>`)
}

// plain is an item with one full archive at version v, with extra elements.
func plain(v, extra string) string {
	return `<item><title>` + v + `</title>` + extra + `<enclosure url="https://dl.example.com/` + v + `.zip" length="10" type="application/octet-stream" sparkle:version="` + v + `" sparkle:edSignature="` + sig + `"/></item>`
}

func parse(t *testing.T, data []byte) []Item {
	t.Helper()
	u, _ := url.Parse("https://feed.example.com/dir/appcast.xml")
	items, err := ParseFeed(data, u)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestParseShapes(t *testing.T) {
	full := Item{Build: "42", Short: "1.2", Full: true, Archive: "https://dl.example.com/a.zip", Length: 10,
		Type: "application/octet-stream", Signature: sig}
	attrs := `<item><description><![CDATA[<h1>New</h1>` + strings.Repeat("x", 100000) + `]]></description>
<enclosure url="https://dl.example.com/a.zip" length="10" type="application/octet-stream" sparkle:version="42" sparkle:shortVersionString="1.2" sparkle:edSignature="` + sig + `"/></item>`
	elements := `<item><sparkle:version> 42 </sparkle:version><sparkle:shortVersionString>1.2</sparkle:shortVersionString>
<enclosure url="https://dl.example.com/a.zip" length="10" type="application/octet-stream" sparkle:edSignature="` + sig + `"></enclosure></item>`
	for name, data := range map[string][]byte{
		"attributes": feedOf(attrs),
		"elements":   feedOf(elements),
		"prefix":     []byte(strings.NewReplacer("sparkle:", "s:", "xmlns:sparkle", "xmlns:s").Replace(string(feedOf(elements)))),
		"mark":       []byte("\ufeff" + string(feedOf(attrs))),
	} {
		if got := parse(t, data); len(got) != 1 || !reflect.DeepEqual(got[0], full) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// Another namespace under the usual prefix says nothing.
	got := parse(t, []byte(strings.Replace(string(feedOf(elements)), "andymatuschak.org", "other.example", 1)))
	if got[0].Build != "" || got[0].Signature != "" {
		t.Errorf("%+v", got[0])
	}
}

func TestParseFields(t *testing.T) {
	got := parse(t, feedOf(plain("3", `<sparkle:channel>beta</sparkle:channel>`)+
		plain("2", `<sparkle:minimumSystemVersion>13.0</sparkle:minimumSystemVersion><sparkle:maximumSystemVersion>15.9</sparkle:maximumSystemVersion><sparkle:hardwareRequirements>arm64</sparkle:hardwareRequirements>`)+
		plain("1", `<sparkle:channel/>`)))
	if len(got) != 3 || !got[0].Channel || got[1].Channel || !got[2].Channel || got[1].MinOS != "13.0" || got[1].MaxOS != "15.9" || got[1].Hardware != "arm64" {
		t.Errorf("%+v", got)
	}
}

func TestParseArchives(t *testing.T) {
	enc := func(attrs string) Item {
		return parse(t, feedOf(`<item><enclosure sparkle:version="2" `+attrs+`/></item>`))[0]
	}
	for raw, want := range map[string]string{
		"a.zip":                    "https://feed.example.com/dir/a.zip",
		"/a.zip":                   "https://feed.example.com/a.zip",
		"//dl.example.com/a.zip":   "https://dl.example.com/a.zip",
		"http://example.com/a.zip": "",
		"file:///tmp/a.zip":        "",
		"https://u:p@example.com/": "",
		"https:///a.zip":           "",
		"%zz":                      "",
	} {
		if it := enc(`url="` + raw + `"`); !it.Full || it.Archive != want {
			t.Errorf("%q: %+v", raw, it)
		}
	}
	for _, bad := range []string{``, `url=""`, `url="a" sparkle:deltaFrom="1"`, `url="a" sparkle:os="windows"`} {
		if it := enc(bad); it.Full {
			t.Errorf("%q: %+v", bad, it)
		}
	}
	for _, s := range []string{"", "abc", "!!!!", base64.StdEncoding.EncodeToString(make([]byte, 63))} {
		if it := enc(`url="a" length="-5" sparkle:edSignature="` + s + `"`); it.Signature != "" || it.Length != 0 {
			t.Errorf("%q: %+v", s, it)
		}
	}
	// Deltas are never the full archive, before or after it.
	delta := `<sparkle:deltas><enclosure url="d.delta" sparkle:version="2" sparkle:deltaFrom="1"/></sparkle:deltas>`
	only := parse(t, feedOf(`<item><sparkle:version>2</sparkle:version>`+delta+`</item>`))
	if only[0].Full {
		t.Errorf("%+v", only[0])
	}
	both := parse(t, feedOf(`<item>`+delta+`<enclosure url="f.zip" sparkle:version="2"/></item>`))
	if both[0].Archive != "https://feed.example.com/dir/f.zip" {
		t.Errorf("%+v", both[0])
	}
}

func TestParseRefuses(t *testing.T) {
	long := strings.Repeat("9", 1<<20)
	ok := string(feedOf(plain("1", "")))
	bomb := `<?xml version="1.0"?><!DOCTYPE rss [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">]><rss><channel><title>&b;</title></channel></rss>`
	for name, data := range map[string]string{
		"entity bomb":     bomb,
		"DTD":             `<!DOCTYPE rss SYSTEM "file:///etc/passwd"><rss><channel/></rss>`,
		"own entity":      `<rss><channel><title>&none;</title></channel></rss>`,
		"broken":          `<rss><channel><item></channel></rss>`,
		"cut":             ok[:len(ok)/2],
		"empty":           "",
		"not rss":         `<html><body/></html>`,
		"two roots":       `<rss/><rss/>`,
		"text after":      `<rss/>junk`,
		"deep":            `<rss><channel>` + strings.Repeat("<a>", 40) + strings.Repeat("</a>", 40) + `</channel></rss>`,
		"many items":      string(feedOf(strings.Repeat("<item/>", MaxItems+1))),
		"long version":    string(feedOf(`<item><sparkle:version>` + long + `</sparkle:version></item>`)),
		"long attribute":  string(feedOf(`<item><enclosure url="` + long + `"/></item>`)),
		"long signature":  string(feedOf(`<item><enclosure url="a" sparkle:edSignature="` + long + `"/></item>`)),
		"other encoding":  `<?xml version="1.0" encoding="utf-7"?><rss/>`,
		"too large":       "<rss>" + strings.Repeat(" ", MaxFeed) + "</rss>",
		"rss with prefix": `<x:rss xmlns:x="urn:x"/>`,
	} {
		if items, err := ParseFeed([]byte(data), nil); !errors.Is(err, ErrFeed) || items != nil {
			t.Errorf("%s: %d items, %v", name, len(items), err)
		}
	}
	if got := parse(t, feedOf(strings.Repeat("<item/>", MaxItems))); len(got) != MaxItems {
		t.Error(len(got))
	}
	// A long text that is not kept does no harm.
	if got := parse(t, feedOf(`<item><title>`+long+`</title></item>`)); len(got) != 1 {
		t.Error(len(got))
	}
}

func TestChoose(t *testing.T) {
	min14 := `<sparkle:minimumSystemVersion>14.0</sparkle:minimumSystemVersion>`
	min99 := `<sparkle:minimumSystemVersion>99.0</sparkle:minimumSystemVersion>`
	arm := `<sparkle:hardwareRequirements>arm64</sparkle:hardwareRequirements>`
	for _, tc := range []struct {
		name, items, installed string
		intel                  bool
		state                  State
		build                  string
	}{
		{"out of order", plain("5", "") + plain("12", "") + plain("9", ""), "5", false, StateNewer, "12"},
		{"current", plain("5", "") + plain("4", ""), "5", false, StateCurrent, ""},
		{"installed is higher", plain("5", ""), "6", false, StateCurrent, ""},
		{"channel", plain("9", `<sparkle:channel>beta</sparkle:channel>`) + plain("5", ""), "5", false, StateCurrent, ""},
		{"only channels", plain("9", `<sparkle:channel>beta</sparkle:channel>`), "5", false, StateFailed, ""},
		{"minimum met", plain("9", min14), "5", false, StateNewer, "9"},
		{"minimum above ours", plain("9", min99) + plain("5", ""), "5", false, StateNeedsNewerMacOS, "9"},
		{"older one fits", plain("9", min99) + plain("7", ""), "5", false, StateNewer, "7"},
		{"newer macOS only, not higher", plain("5", min99), "5", false, StateCurrent, ""},
		{"maximum below ours", plain("9", `<sparkle:maximumSystemVersion>13.9</sparkle:maximumSystemVersion>`), "5", false, StateNotForThisMac, "9"},
		{"arm64 on arm64", plain("9", arm), "5", false, StateNewer, "9"},
		{"arm64 on Intel", plain("9", arm) + plain("5", ""), "5", true, StateNotForThisMac, "9"},
		{"unknown hardware", plain("9", `<sparkle:hardwareRequirements>quantum</sparkle:hardwareRequirements>`), "5", false, StateNotForThisMac, "9"},
		{"only delta", `<item><sparkle:version>9</sparkle:version><sparkle:deltas><enclosure url="d" sparkle:deltaFrom="5"/></sparkle:deltas></item>`, "5", false, StateNewerInApp, "9"},
		{"no items", "", "5", false, StateFailed, ""},
		{"no version", `<item><enclosure url="a.zip"/></item>`, "5", false, StateFailed, ""},
		{"no signature", `<item><enclosure url="a.zip" sparkle:version="9"/></item>`, "5", false, StateNewer, "9"},
	} {
		state, rel := choose(parse(t, feedOf(tc.items)), tc.installed, "14.2.0", !tc.intel)
		build := ""
		if rel != nil {
			build = rel.Build
		}
		if state != tc.state || build != tc.build {
			t.Errorf("%s: %s %q, want %s %q", tc.name, state, build, tc.state, tc.build)
		}
	}
}

func FuzzParseFeed(f *testing.F) {
	f.Add(feedOf(plain("1.0", "")))
	f.Add(feedOf(`<item><sparkle:deltas><enclosure/></sparkle:deltas></item>`))
	f.Add([]byte(`<!DOCTYPE a><rss/>`))
	f.Add([]byte(`<rss><channel><item>`))
	base, _ := url.Parse("https://feed.example.com/a")
	f.Fuzz(func(t *testing.T, data []byte) {
		items, err := ParseFeed(data, base)
		if err != nil {
			return
		}
		if len(items) > MaxItems {
			t.Fatal(len(items))
		}
		for _, it := range items {
			if len(it.Build) > maxVersion || len(it.Archive) > maxURL || it.Archive != "" && !strings.HasPrefix(it.Archive, "https://") {
				t.Fatalf("%+v", it)
			}
		}
		choose(items, "1.0", "14.2.0", true)
	})
}
