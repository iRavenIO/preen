//go:build preentest

package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/extensions/extensionstest"
	"github.com/iRavenIO/preen/core/protect/scan"
)

const previewPoint = "com.apple.quicklook.preview"

func extServer(t *testing.T, browsers scan.ExtensionList) (*client, *server, *extensionstest.Fake) {
	t.Helper()
	f := extensionstest.New(t)
	s := testServer(&fakeEngine{})
	s.browserExtensions = func(context.Context, scan.Options) (scan.ExtensionList, error) { return browsers, nil }
	c := start(t, s)
	c.hello()
	return c, s, f
}

// extList asks for the list and gives its rows and note.
func extList(t *testing.T, c *client, req string) ([]extensionBody, string) {
	t.Helper()
	c.send(`{"type":"extensions_list","request_id":"` + req + `"}`)
	e := c.next()
	if e.str("type") != "extensions_list" {
		t.Fatalf("got %v", e)
	}
	b, _ := json.Marshal(e)
	var ev extensionsListEvent
	if err := json.Unmarshal(b, &ev); err != nil {
		t.Fatal(err)
	}
	return ev.Extensions, ev.Note
}

func extSet(c *client, req, item string, on bool) {
	c.send(fmt.Sprintf(`{"type":"extension_set","request_id":%q,"item":%q,"on":%t}`, req, item, on))
}

func TestExtensionsListRows(t *testing.T) {
	c, _, f := extServer(t, scan.ExtensionList{
		Extensions: []scan.Listed{
			{Browser: "Chrome", Profile: "Default", ID: "abc", Name: "Bad\x07 name" + strings.Repeat("x", 500), Version: "1", Flag: "adware"},
			{Browser: "Safari", ID: "com.x.safari", Flag: "pup"},
		},
		NotRead: []string{"/Users/x/Library/Application Support/Google/Chrome/Default (no permission)",
			"/Users/x/Library/Application Support/Firefox/Profiles/p/extensions.json (not a valid extensions list)"},
	})
	safariAt := f.Bundle("S.app/b.appex", "com.x.safari")
	f.Set(previewPoint, extensionstest.Line("+", "com.x.look", "1.0", f.Bundle("My\tApp.app/a.appex", "com.x.look"))+"junk\n")
	f.Set("com.apple.Safari.web-extension", extensionstest.Line("-", "com.x.safari", "2", safariAt))
	rows, note := extList(t, c, "l1")
	if len(rows) != 3 {
		t.Fatalf("%+v", rows)
	}
	look, safari, chrome := rows[0], rows[1], rows[2]
	if look.Kind != "quick-look" || !look.CanSwitch || look.State != "on" || look.App != "" || look.Browser != "" {
		t.Errorf("%+v", look)
	}
	if safari.Kind != "browser" || safari.Browser != "Safari" || safari.CanSwitch || safari.State != "unknown" ||
		safari.Flag != "pup" || safari.App != filepath.Dir(safariAt) {
		t.Errorf("%+v", safari)
	}
	if chrome.Kind != "browser" || chrome.State != "unknown" || chrome.CanSwitch || chrome.Flag != "adware" ||
		chrome.Profile != "Default" || len([]rune(chrome.Name)) != maxExtensionText || !strings.HasPrefix(chrome.Name, "Bad? name") {
		t.Errorf("%+v", chrome)
	}
	want := "Some extensions of apps could not be read. " +
		"macOS did not let Preen read some folders of Chrome, so some extensions may be missing. Some extensions of Firefox could not be read."
	if note != want {
		t.Errorf("note %q", note)
	}
	// A row that cannot be switched.
	for i, id := range []string{safari.ID, chrome.ID} {
		extSet(c, fmt.Sprint("n", i), id, false)
		errorFor(t, c, fmt.Sprint("n", i), codeBadRequest)
	}
	for _, call := range f.Calls() {
		if strings.HasPrefix(call, "-e|") {
			t.Error("changed:", call)
		}
	}
}

func TestExtensionSetTakesOnlyAnItemOfTheNewestList(t *testing.T) {
	c, _, f := extServer(t, scan.ExtensionList{})
	f.Set(previewPoint, extensionstest.Line("+", "com.x.look", "1", f.Bundle("a.appex", "com.x.look"))+
		extensionstest.Line("+", "-r", "1", f.Bundle("b.appex", "-r")))
	rows, _ := extList(t, c, "l1")
	if len(rows) != 2 || rows[0].CanSwitch || !rows[1].CanSwitch {
		t.Fatalf("%+v", rows)
	}
	old := rows[1].ID
	rows, _ = extList(t, c, "l2")
	listed := len(f.Calls())
	for req, item := range map[string]string{"stale": old, "identifier": "com.x.look", "other": "e0-0", "empty": ""} {
		extSet(c, req, item, false)
		errorFor(t, c, req, codeUnknownExtension)
	}
	extSet(c, "dash", rows[0].ID, false)
	errorFor(t, c, "dash", codeBadRequest)
	for req, line := range map[string]string{
		"noon":  `{"type":"extension_set","request_id":"noon","item":"` + rows[1].ID + `"}`,
		"field": `{"type":"extension_set","request_id":"field","item":"` + rows[1].ID + `","on":false,"id":"com.x"}`,
	} {
		c.send(line)
		errorFor(t, c, req, codeBadRequest)
	}
	if len(f.Calls()) != listed {
		t.Fatal("the tool ran", f.Calls()[listed:])
	}
	// Status 0 and no change: the answer is what was read.
	extSet(c, "set", rows[1].ID, false)
	if e := c.next(); e.str("type") != "extension_set_done" || e.str("state") != "on" || e.str("item") != rows[1].ID {
		t.Fatalf("%v", e)
	}
	if !slices.Contains(f.Calls(), "-e|ignore|-i|com.x.look|") {
		t.Error(f.Calls())
	}
}

func TestOneExtensionChangeAtATimeAndCancel(t *testing.T) {
	c, _, f := extServer(t, scan.ExtensionList{})
	at := f.Bundle("a.appex", "com.x.look")
	f.Set(previewPoint, extensionstest.Line("+", "com.x.look", "1", at))
	rows, _ := extList(t, c, "l1")
	f.Set("off", extensionstest.Line("-", "com.x.look", "1", at))
	f.Set("change", `: > "$D/started"; while [ ! -f "$D/go" ]; do /bin/sleep 0.05; done; /bin/cp "$D/off" "$D/`+previewPoint+`"`+"\n")
	extSet(c, "one", rows[0].ID, false)
	extSet(c, "two", rows[0].ID, false)
	errorFor(t, c, "two", codeBusy)
	// The cancel is sent only once the tool runs: before that a cancel rightly
	// refuses the change.
	for !exists(filepath.Join(f.Dir, "started")) {
		time.Sleep(5 * time.Millisecond)
	}
	// A change that has started is not stopped, and its state is still read.
	c.send(`{"type":"cancel","request_id":"c","target":"one"}`)
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	if e := c.next(); e.str("type") != "helper_state" {
		t.Fatalf("%v", e)
	}
	f.Set("go", "")
	if e := c.next(); e.str("type") != "extension_set_done" || e.str("state") != "off" {
		t.Fatalf("%v", e)
	}
}

func TestCancelledExtensionsList(t *testing.T) {
	c, s, _ := extServer(t, scan.ExtensionList{})
	s.browserExtensions = func(ctx context.Context, _ scan.Options) (scan.ExtensionList, error) {
		<-ctx.Done()
		return scan.ExtensionList{}, errors.New("stopped")
	}
	c.send(`{"type":"extensions_list","request_id":"l"}`)
	c.send(`{"type":"cancel","request_id":"c","target":"l"}`)
	errorFor(t, c, "l", codeCancelled)
}

func TestExtensionsAreRefusedAsRoot(t *testing.T) {
	f := extensionstest.New(t)
	s := testServer(&fakeEngine{})
	s.uid = func() uint32 { return 0 }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"extensions_list","request_id":"l"}`)
	errorFor(t, c, "l", codeExtensionsAsRoot)
	extSet(c, "s", "e0-0", true)
	errorFor(t, c, "s", codeExtensionsAsRoot)
	if c := f.Calls(); c != nil {
		t.Error(c)
	}
}

func TestExtensionsBrowsersThatFail(t *testing.T) {
	c, s, _ := extServer(t, scan.ExtensionList{})
	s.browserExtensions = func(context.Context, scan.Options) (scan.ExtensionList, error) {
		return scan.ExtensionList{}, errors.New("no")
	}
	if rows, note := extList(t, c, "l"); len(rows) != 0 || note != extensionsNoBrowser {
		t.Errorf("%v %q", rows, note)
	}
}

func TestExtensionsSafariRowsOfTheScanAndLongText(t *testing.T) {
	long := strings.Repeat("\u6f22", 200)
	// Longer than macOS takes, so it cannot be looked at and stays listed.
	apps := "/nowhere/" + strings.Repeat("d/", 600) + "A.app"
	c, _, f := extServer(t, scan.ExtensionList{
		Extensions: []scan.Listed{
			{Browser: "Safari", ID: "com.x.both", Flag: "malware", Path: "/nowhere/B.app/Contents/PlugIns/b.appex"},
			{Browser: "Safari", ID: "com.x.both", Flag: "pup", Path: "/nowhere/B2.app/Contents/PlugIns/b.appex"},
			{Browser: "Safari", ID: "com.x.only", Name: long, Flag: "adware", Path: "/nowhere/O.app/Contents/PlugIns/o.appex"},
			{Browser: "Safari", ID: "com.apple.sys", Path: "/System/Applications/S.app/Contents/PlugIns/s.appex"},
			{Browser: "Chrome", ID: "abc", Name: "a" + long, Profile: long},
		},
		NotRead:   []string{"/Applications/Closed.app (no permission)"},
		Unchecked: true,
	})
	f.Set("com.apple.Safari.web-extension", extensionstest.Line(" ", "com.x.both", "1", f.Bundle("B.app/b.appex", "com.x.both")))
	f.Set(previewPoint, extensionstest.Line(" ", "com.x.deep", "1", apps+"/a.appex")+"  (no matches)\n")
	rows, note := extList(t, c, "l")
	if len(rows) != 4 {
		t.Fatalf("%+v", rows)
	}
	deep, both, only, chrome := rows[0], rows[1], rows[2], rows[3]
	if deep.State != "default" || deep.App != "" {
		t.Errorf("%+v", deep)
	}
	if both.Flag != "malware" || both.State != "unknown" {
		t.Errorf("%+v", both)
	}
	if only.Browser != "Safari" || only.App != "/nowhere/O.app" || only.State != "unknown" || only.CanSwitch ||
		only.Flag != "adware" || only.Name != strings.Repeat("\u6f22", 160) || only.Developer == "" {
		t.Errorf("%+v", only)
	}
	// Cut between two characters, never inside one.
	if chrome.Name != "a"+strings.Repeat("\u6f22", 159) || len(chrome.Profile) != 480 {
		t.Errorf("%d %d", len(chrome.Name), len(chrome.Profile))
	}
	want := "macOS did not let Preen read some folders of Safari, so some extensions may be missing. " + extensionsUnchecked
	if note != want {
		t.Errorf("note %q", note)
	}
}

// Apple's own is not listed, and it does not hide another with its name.
func TestExtensionsAppleCopyHidesNoPretender(t *testing.T) {
	c, _, _ := extServer(t, scan.ExtensionList{Extensions: []scan.Listed{
		{Browser: "Safari", ID: "com.apple.x", Path: "/System/Applications/S.app/Contents/PlugIns/x.appex"},
		{Browser: "Safari", ID: "com.apple.x", Flag: "malware", Path: "/nowhere/P.app/Contents/PlugIns/x.appex"},
	}})
	rows, _ := extList(t, c, "l")
	if len(rows) != 1 || rows[0].App != "/nowhere/P.app" || rows[0].Flag != "malware" {
		t.Fatalf("%+v", rows)
	}
}
