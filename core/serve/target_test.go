package serve

import (
	"testing"

	"gitlab.com/koushamad/preen/core/perms"
)

// An Automation row names the app it controls; when that is a path, only its
// file name leaves the engine, as a program path of a client does.
func TestAutomationTargetThatIsAPathIsShownByItsFileName(t *testing.T) {
	for in, want := range map[string]string{
		"/Applications/Acme Foo.app/Contents/MacOS/Foo": "Foo",
		"/Users/x/bin/tool":                             "tool",
		"com.example.target":                            "com.example.target",
		"":                                              "",
	} {
		row := perms.Row{ID: "r", TargetShown: in, Shown: "com.example.client", ClientKind: perms.KindBundle}
		if got := permRowOf(row).Target; got != want {
			t.Errorf("target %q is shown as %q, want %q", in, got, want)
		}
	}
}
