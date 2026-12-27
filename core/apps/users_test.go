//go:build preentest

package apps

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// Mutation caught: BuildForUsers asks the process list of the engine's own
// user, or ignores what it says about the list being complete.
func TestBuildForUsersAsksForTheGivenUsers(t *testing.T) {
	f := newFake(t)
	t.Cleanup(SetRunningIDsForUsersForTest(nil))
	var asked []uint32
	t.Cleanup(SetRunningIDsForUsersForTest(func(uids []uint32) ([]string, bool, error) {
		asked = append([]uint32(nil), uids...)
		return []string{"com.running.app"}, true, nil
	}))
	// The seam of the engine's own user must not be asked.
	t.Cleanup(SetRunningIDsForTest(func() ([]string, bool, error) { return []string{"com.own.app"}, true, nil }))
	ix, err := BuildForUsers(context.Background(), f.home, []uint32{501, 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[0] != 501 || asked[1] != 0 {
		t.Errorf("asked for %v", asked)
	}
	if !ix.Installed("com.running.app") || ix.Installed("com.own.app") {
		t.Error("the running ids of the given users are not the ones that count")
	}
	if !ix.Complete() {
		t.Errorf("incomplete: %s", reasons(ix))
	}
	SetRunningIDsForUsersForTest(func([]uint32) ([]string, bool, error) { return nil, false, nil })
	if ix, _ := BuildForUsers(context.Background(), f.home, []uint32{501}); ix.Complete() {
		t.Error("a process that could not be read left the index complete")
	}
	SetRunningIDsForUsersForTest(func([]uint32) ([]string, bool, error) { return nil, true, errors.New("denied") })
	if ix, _ := BuildForUsers(context.Background(), f.home, []uint32{501}); ix.Complete() {
		t.Error("a failed process list left the index complete")
	}
	if _, err := BuildForUsers(context.Background(), f.home, nil); err == nil {
		t.Error("no user was accepted")
	}
}

// Mutation caught: Build changes what it asks for, or BuildFor reads the home
// of the engine's own user.
func TestBuildAndBuildForKeepTheirSeams(t *testing.T) {
	f := newFake(t)
	t.Cleanup(SetRunningIDsForTest(func() ([]string, bool, error) { return []string{"com.own.app"}, true, nil }))
	ix, err := Build(context.Background())
	if err != nil || !ix.Installed("com.own.app") {
		t.Fatalf("Build: %v", err)
	}
	ix, err = BuildFor(context.Background(), f.home)
	if err != nil || !ix.Installed("com.own.app") {
		t.Fatalf("BuildFor: %v", err)
	}
	f.app(f.user, "Mine.app", "com.mine.app")
	if !has(ix, filepath.Join(f.user, "Mine.app")) {
		ix, _ = BuildFor(context.Background(), f.home)
	}
	if !has(ix, filepath.Join(f.user, "Mine.app")) {
		t.Error("the home given is not the one read")
	}
	for _, bad := range []string{"", "relative", f.home + "/"} {
		if _, err := RootsFor(bad); err == nil {
			t.Errorf("RootsFor accepted %q", bad)
		}
	}
}

// Mutation caught: a key of the launchd plist is read from the wrong place, or
// a bad plist is taken for a good one.
func TestParsePrograms(t *testing.T) {
	good := `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>x</string>` +
		`<key>Program</key><string>/a/prog</string><key>ProgramArguments</key><array><string>/b/arg0</string><string>--x</string></array>` +
		`<key>BundleProgram</key><string>Contents/MacOS/c</string></dict></plist>`
	got, err := ParsePrograms([]byte(good), "x.plist")
	if err != nil || strings.Join(got, "|") != "/a/prog|/b/arg0|Contents/MacOS/c" {
		t.Errorf("%v %v", got, err)
	}
	for name, doc := range map[string]string{
		"nothing":       `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>x</string></dict></plist>`,
		"empty array":   `<?xml version="1.0"?><plist version="1.0"><dict><key>ProgramArguments</key><array/></dict></plist>`,
		"not a string":  `<?xml version="1.0"?><plist version="1.0"><dict><key>Program</key><integer>1</integer></dict></plist>`,
		"array element": `<?xml version="1.0"?><plist version="1.0"><dict><key>ProgramArguments</key><array><integer>1</integer></array></dict></plist>`,
	} {
		got, err := ParsePrograms([]byte(doc), "x.plist")
		if err != nil || len(got) != 0 {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	for name, doc := range map[string]string{"junk": "junk", "empty": "", "array root": `<?xml version="1.0"?><plist version="1.0"><array/></plist>`} {
		if _, err := ParsePrograms([]byte(doc), "x.plist"); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if only, err := ParsePrograms([]byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>ProgramArguments</key><array><string>/only</string></array></dict></plist>`), "x"); err != nil || len(only) != 1 || only[0] != "/only" {
		t.Errorf("%v %v", only, err)
	}
}

// Mutation caught: an entry of ProgramArguments other than the first is
// dropped, the order changes, or a list that is not all strings is accepted.
func TestParseProgramArguments(t *testing.T) {
	const head = `<?xml version="1.0"?><plist version="1.0"><dict>`
	got, err := ParseProgramArguments([]byte(head+`<key>Program</key><string>/p</string><key>ProgramArguments</key><array>`+
		`<string>/bin/sh</string><string>-c</string><string>exec /Library/PrivilegedHelperTools/x</string></array></dict></plist>`), "x.plist")
	if err != nil || strings.Join(got, "|") != "/bin/sh|-c|exec /Library/PrivilegedHelperTools/x" {
		t.Errorf("%q %v", got, err)
	}
	if got, err := ParseProgramArguments([]byte(head+`<key>Label</key><string>x</string></dict></plist>`), "x"); err != nil || len(got) != 0 {
		t.Errorf("no key: %q %v", got, err)
	}
	if got, err := ParseProgramArguments([]byte(head+`<key>ProgramArguments</key><array/></dict></plist>`), "x"); err != nil || len(got) != 0 {
		t.Errorf("empty list: %q %v", got, err)
	}
	for name, doc := range map[string]string{
		"junk":           "junk",
		"empty":          "",
		"array root":     `<?xml version="1.0"?><plist version="1.0"><array/></plist>`,
		"not an array":   head + `<key>ProgramArguments</key><string>/bin/sh</string></dict></plist>`,
		"a later number": head + `<key>ProgramArguments</key><array><string>/bin/sh</string><integer>1</integer></array></dict></plist>`,
		"a NUL":          head + `<key>ProgramArguments</key><array><string>/bin/sh</string><string>a&#0;b</string></array></dict></plist>`,
	} {
		if got, err := ParseProgramArguments([]byte(doc), "x.plist"); err == nil {
			t.Errorf("%s was accepted: %q", name, got)
		}
	}
	var many strings.Builder
	many.WriteString(head + `<key>ProgramArguments</key><array>`)
	for i := 0; i <= maxProgramArguments; i++ {
		many.WriteString("<string>a</string>")
	}
	many.WriteString(`</array></dict></plist>`)
	if _, err := ParseProgramArguments([]byte(many.String()), "x"); err == nil {
		t.Error("a list longer than the limit was accepted")
	}
}

// Mutation caught: BuildForEveryone asks for the programs of some users only,
// or ignores what the list says about being complete.
func TestBuildForEveryoneAsksForEveryUser(t *testing.T) {
	f := newFake(t)
	t.Cleanup(SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) {
		return []string{"com.someone.else"}, true, nil
	}))
	t.Cleanup(SetRunningIDsForUsersForTest(func([]uint32) ([]string, bool, error) { return nil, true, nil }))
	t.Cleanup(SetRunningIDsForTest(func() ([]string, bool, error) { return nil, true, nil }))
	ix, err := BuildForEveryone(context.Background(), f.home)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.Installed("com.someone.else") {
		t.Error("a program another user runs does not count")
	}
	if !ix.Complete() {
		t.Errorf("incomplete: %s", reasons(ix))
	}
	SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return nil, false, nil })
	if ix, _ := BuildForEveryone(context.Background(), f.home); ix.Complete() {
		t.Error("a process that could not be read left the index complete")
	}
	SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return nil, true, errors.New("denied") })
	if ix, _ := BuildForEveryone(context.Background(), f.home); ix.Complete() {
		t.Error("a failed process list left the index complete")
	}
}
