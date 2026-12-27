package procs

import "testing"

func appSet(ps ...Process) Set { return NewSet(Snap{Procs: ps}) }

func mainProc(exe string, ids ...string) Process { return Process{PID: 1, Exe: exe, BundleIDs: ids} }

func TestAppOfMainExecutable(t *testing.T) {
	s := appSet(mainProc("/Applications/Foo.app/Contents/MacOS/Foo", "com.example.Foo"))
	name, path, ok := s.AppOf("com.example.Foo")
	if !ok || name != "Foo" || path != "/Applications/Foo.app" {
		t.Errorf("got %q %q %v", name, path, ok)
	}
	if _, _, ok := s.AppOf("com.example.Other"); ok {
		t.Error("unknown owner accepted")
	}
}

func TestAppOfHelperInsideBundleNotCounted(t *testing.T) {
	s := appSet(mainProc("/Applications/Foo.app/Contents/Frameworks/Helper.app/Contents/MacOS/Helper", "com.example.Foo.helper", "com.example.Foo"),
		mainProc("/Applications/Bar.app/Contents/Helpers/agent", "com.example.Bar"))
	if _, _, ok := s.AppOf("com.example.Foo"); ok {
		t.Error("helper counted for the outer app")
	}
	if _, _, ok := s.AppOf("com.example.Bar"); ok {
		t.Error("agent counted")
	}
}

func TestAppOfPathOwnerRefused(t *testing.T) {
	s := appSet(mainProc("/Applications/Foo.app/Contents/MacOS/Foo", "com.example.Foo"))
	if _, _, ok := s.AppOf("/Applications/Foo.app/Contents/MacOS/Foo"); ok {
		t.Error("path owner accepted")
	}
}

func TestAppOfOutsideApplicationsRefused(t *testing.T) {
	s := appSet(mainProc("/opt/Foo.app/Contents/MacOS/Foo", "com.example.Foo"))
	if _, _, ok := s.AppOf("com.example.Foo"); ok {
		t.Error("app outside Applications accepted")
	}
}

func TestAppOfCaseInsensitive(t *testing.T) {
	s := appSet(mainProc("/Applications/Foo.app/Contents/MacOS/Foo", "com.example.Foo"))
	if _, path, ok := s.AppOf("COM.EXAMPLE.FOO"); !ok || path != "/Applications/Foo.app" {
		t.Errorf("got %q %v", path, ok)
	}
}

// R16: a login item or agent app inside another app is not an app to quit.
func TestAppOfNestedAgentRefused(t *testing.T) {
	s := appSet(mainProc("/Applications/Foo.app/Contents/Library/LoginItems/Agent.app/Contents/MacOS/Agent", "com.example.Foo.agent", "com.example.Foo"))
	if _, _, ok := s.AppOf("com.example.Foo.agent"); ok {
		t.Error("nested agent counted as an app")
	}
}
