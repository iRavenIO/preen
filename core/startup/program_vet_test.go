package startup

import (
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
)

// launchctl prints the program identifier of an app service as a path inside
// the app, followed by a mode in brackets. The mode is not part of the path.
func TestParseServiceStripsTheModeOfTheProgramIdentifier(t *testing.T) {
	for in, want := range map[string]string{
		"Contents/MacOS/helper (mode: 1)":     "Contents/MacOS/helper",
		"Contents/MacOS/helper (mode: 12)":    "Contents/MacOS/helper",
		"Contents/MacOS/helper":               "Contents/MacOS/helper",
		"Contents/MacOS/helper (mode: x)":     "Contents/MacOS/helper (mode: x)",
		"Contents/MacOS/helper (mode: 1) (a)": "Contents/MacOS/helper (mode: 1) (a)",
		"Contents/MacOS/helper(mode: 1)":      "Contents/MacOS/helper(mode: 1)",
		"(mode: 1)":                           "(mode: 1)",
	} {
		s, ok := parseService(appServiceText("gui/501", "com.openai.chat-helper", "com.openai.chat", in), "gui/501", "com.openai.chat-helper")
		if !ok || s.ProgramID != want {
			t.Errorf("%q: ProgramID = %q (ok %v), want %q", in, s.ProgramID, ok, want)
		}
	}
}

// A program that is built by joining a name to an app's path is kept only when
// the shown-path rule holds for the result. Otherwise the row has no program,
// the program is hidden, its state is unknown and the row is not broken.
func TestJoinedProgramsFollowTheShownPathRule(t *testing.T) {
	chat := theApp("com.openai.chat", "ChatGPT")
	check := func(t *testing.T, r Row, program string, hidden bool, state string) {
		t.Helper()
		if r.Program != program || r.ProgramHidden != hidden || r.ProgramState != state || r.Broken {
			t.Errorf("program %q hidden %v state %s broken %v (%q), want %q %v %s false", r.Program, r.ProgramHidden, r.ProgramState, r.Broken, r.BrokenWhy, program, hidden, state)
		}
	}

	t.Run("program identifier of a service", func(t *testing.T) {
		for name, c := range map[string]struct {
			id     string
			want   string
			hidden bool
			state  string
		}{
			"plain":       {"Contents/MacOS/helper", "/Applications/ChatGPT.app/Contents/MacOS/helper", false, ProgramPresent},
			"mode left":   {"Contents/MacOS/helper (mode: 1)", "", true, Unknown},
			"query":       {"Contents/MacOS/helper?x=1", "", true, Unknown},
			"token":       {"Contents/MacOS/helper@secret", "", true, Unknown},
			"tab":         {"Contents/MacOS/he\tlper", "", true, Unknown},
			"spaced name": {"Contents/MacOS/my helper", "", true, Unknown},
		} {
			w := newWorld(chat)
			// The path is not under the program states of the fixture, so a
			// missing one would show as broken if the text were taken.
			w.st["/Applications/ChatGPT.app/Contents/MacOS/helper (mode: 1)"] = ProgramMissing
			w.st["/Applications/ChatGPT.app/Contents/MacOS/my helper"] = ProgramMissing
			w.in.LD.AppServices = []domainService{{Domain: "gui", Label: "com.openai.svc",
				Info: svcInfo{Path: "(submitted by smd.2)", ManagedBy: smManager, Parent: "com.openai.chat", ProgramID: c.id}}}
			r := rowOf(t, w.rows(), "com.openai.svc")
			t.Run(name, func(t *testing.T) { check(t, r, c.want, c.hidden, c.state) })
		}
	})

	t.Run("a spaced name is kept when the file is found", func(t *testing.T) {
		w := newWorld(chat)
		w.in.LD.AppServices = []domainService{{Domain: "gui", Label: "com.openai.svc",
			Info: svcInfo{Path: "(submitted by smd.2)", ManagedBy: smManager, Parent: "com.openai.chat", ProgramID: "Contents/MacOS/my helper"}}}
		check(t, rowOf(t, w.rows(), "com.openai.svc"), "/Applications/ChatGPT.app/Contents/MacOS/my helper", false, ProgramPresent)
	})

	t.Run("BundleProgram of a bundled plist", func(t *testing.T) {
		for name, c := range map[string]struct {
			bp     string
			inApp  bool
			want   string
			hidden bool
			state  string
		}{
			"plain":        {"Contents/MacOS/x", true, "/Applications/ChatGPT.app/Contents/MacOS/x", false, ProgramPresent},
			"unvetted":     {"Contents/MacOS/x?token=abc", true, "", true, Unknown},
			"command line": {"Contents/MacOS/x --token abc", true, "", true, Unknown},
			"no container": {"Contents/MacOS/x", false, "", true, Unknown},
		} {
			w := newWorld(chat)
			w.st["/Applications/ChatGPT.app/Contents/MacOS/x --token abc"] = ProgramMissing
			p := w.plist(srcBundleAgents, "com.openai.b.plist", launchPlistText(`<key>Label</key><string>com.openai.b</string><key>BundleProgram</key><string>`+c.bp+`</string>`))
			if c.inApp {
				p.App = &w.idx.list[0]
			}
			w.notLoaded("gui", "com.openai.b")
			r := rowOf(t, w.rows(), "com.openai.b")
			t.Run(name, func(t *testing.T) { check(t, r, c.want, c.hidden, c.state) })
		}
	})

	t.Run("login helper path", func(t *testing.T) {
		for name, c := range map[string]struct {
			file   string
			state  string // what the look-up says
			want   string
			hidden bool
			pstate string
		}{
			"plain":              {"Launcher.app", ProgramPresent, "/Applications/ChatGPT.app/Contents/Library/LoginItems/Launcher.app", false, ProgramPresent},
			"unvetted":           {"Launch@er.app", ProgramMissing, "", true, Unknown},
			"spaced found":       {"My Launcher.app", ProgramPresent, "/Applications/ChatGPT.app/Contents/Library/LoginItems/My Launcher.app", false, ProgramPresent},
			"spaced not found":   {"My Launcher.app", ProgramMissing, "", true, Unknown},
			"spaced not certain": {"My Launcher.app", Unknown, "", true, Unknown},
		} {
			w := newWorld(chat)
			path := "/Applications/ChatGPT.app/Contents/Library/LoginItems/" + c.file
			w.st[path] = c.state
			w.in.Helpers = []helperItem{{ID: "com.openai.chat.launcher", Name: c.file, Path: path, App: &w.idx.list[0]}}
			r := rowOf(t, w.rows(), "com.openai.chat.launcher")
			t.Run(name, func(t *testing.T) { check(t, r, c.want, c.hidden, c.pstate) })
		}
	})
}

// A row is broken for a missing program only when the look-up said that a
// vetted path does not exist.
func TestBrokenNeedsAVettedMissingProgram(t *testing.T) {
	w := newWorld()
	w.st["/opt/gone"] = ProgramMissing
	w.agent("com.example.gone", "/opt/gone", "")
	r := rowOf(t, w.rows(), "com.example.gone")
	if r.ProgramState != ProgramMissing || !r.Broken {
		t.Errorf("a vetted missing program: %+v", r)
	}
}

// A login helper that only the map names is looked up by its label in the
// LoginItems folder of the app the map names. Found: that bundle. Not found: no
// program, not hidden, state unknown, not broken.
func TestRecordOnlyLoginHelperIsLookedUpByItsLabel(t *testing.T) {
	chat := theApp("com.openai.chat", "ChatGPT")
	for name, c := range map[string]struct {
		found bool
		want  string
		state string
	}{
		"found":     {true, "/Applications/ChatGPT.app/Contents/Library/LoginItems/L.app", ProgramPresent},
		"not found": {false, "", Unknown},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(chat)
			w.in.FindHelper = func(a apps.App, id string) (string, bool) {
				if c.found && id == "com.openai.chat.launcher" && a.BundleID == "com.openai.chat" {
					return c.want, true
				}
				return "", false
			}
			w.in.Records = loginRecords{Records: map[string]string{"com.openai.chat.launcher": "com.openai.chat"}}
			r := rowOf(t, w.rows(), "com.openai.chat.launcher")
			if r.Program != c.want || r.ProgramState != c.state || r.ProgramHidden || r.Broken {
				t.Errorf("%+v", r)
			}
		})
	}
}

// bundleIDShape accepts ids and nothing that is a path, a name or text.
func TestBundleIDShape(t *testing.T) {
	for id, want := range map[string]bool{
		"com.vendor.helper": true, "a.b": true, "com.Vendor.my-helper_2": true,
		"helper": false, "": false, "a..b": false, ".a.b": false, "a.b.": false,
		"com.a/b": false, "com.a b": false, "com.a:b": false, "com.a?b": false,
	} {
		if bundleIDShape(id) != want {
			t.Errorf("%q: %v", id, !want)
		}
	}
}
