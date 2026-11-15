//go:build preentest

package startup

import (
	"strings"
	"testing"
)

// design 3.1: the seven read forms only. Mutation caught: a form that is not
// one of the seven, or one with a label that fails the rule, reaches the
// runner.
func TestTheSevenForms(t *testing.T) {
	t.Cleanup(SetUIDForTest(501))
	for f, want := range map[form]string{
		formList:                "list",
		formPrintGUI:            "print gui/501",
		formPrintSystem:         "print system",
		formPrintDisabledGUI:    "print-disabled gui/501",
		formPrintDisabledSystem: "print-disabled system",
	} {
		args, err := argsFor(f, 501, "")
		if err != nil || strings.Join(args, " ") != want {
			t.Errorf("%v: %v %v", f, args, err)
		}
		if vetArgs(args) != nil {
			t.Errorf("%v: vet refused %v", f, args)
		}
	}
	for f, want := range map[form]string{
		formPrintGUIService:    "print gui/501/com.example.job",
		formPrintSystemService: "print system/com.example.job",
	} {
		args, err := argsFor(f, 501, "com.example.job")
		if err != nil || strings.Join(args, " ") != want || vetArgs(args) != nil {
			t.Errorf("%v: %v %v", f, args, err)
		}
	}
}

func TestFormsRefuseABadLabel(t *testing.T) {
	t.Cleanup(SetUIDForTest(501))
	for _, l := range []string{"", "a.b", "com.foo/bar.x", "com.foo bar.x", "system/com.foo.bar", "com.foo.bar\n", "..", "com..x.y", "com.foo.bar;x"} {
		for _, f := range []form{formPrintGUIService, formPrintSystemService} {
			if _, err := argsFor(f, 501, l); err == nil {
				t.Errorf("%v accepted %q", f, l)
			}
		}
	}
	if _, err := argsFor(form(99), 501, ""); err == nil {
		t.Error("an unknown form")
	}
}

func TestVetRefusesEverythingElse(t *testing.T) {
	t.Cleanup(SetUIDForTest(501))
	for _, args := range [][]string{
		nil, {}, {"disable", "gui/501/com.example.job"}, {"enable", "gui/501/com.example.job"},
		{"bootout", "gui/501/com.example.job"}, {"bootstrap", "gui/501", "/a.plist"}, {"kickstart", "-k", "gui/501/com.example.job"},
		{"load", "/a.plist"}, {"unload", "/a.plist"}, {"remove", "com.example.job"}, {"submit"}, {"kill", "9", "gui/501/com.example.job"},
		{"list", "com.example.job"}, {"print"}, {"print", "user/501"}, {"print", "gui/"}, {"print", "gui/x"},
		{"print", "gui/501/a.b"}, {"print", "system/a.b"}, {"print", "gui/501/com.foo bar.x"}, {"print", "gui/501", "x"},
		{"print-disabled", "gui/501/com.example.job"}, {"print-disabled", "system/com.example.job"}, {"print-disabled"},
		{"print", "gui/501/com.example.job", "-x"}, {"list-x"}, {"print-disabled", "gui/99999999999"},
	} {
		if vetArgs(args) == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

// The user id is the engine's own, not any user id. Mutation caught: a vet
// that takes any gui/<number>.
func TestVetPinsTheUserID(t *testing.T) {
	t.Cleanup(SetUIDForTest(501))
	for _, args := range [][]string{
		{"print", "gui/502"}, {"print-disabled", "gui/0"}, {"print", "gui/502/com.example.job"}, {"print", "gui/5010/com.example.job"},
		{"print", "gui/50/com.example.job"},
	} {
		if vetArgs(args) == nil {
			t.Errorf("accepted %v", args)
		}
	}
	t.Cleanup(SetUIDForTest(502))
	if vetArgs([]string{"print", "gui/502/com.example.job"}) != nil || vetArgs([]string{"print", "gui/501"}) == nil {
		t.Error("the user id does not follow the engine's own")
	}
}
