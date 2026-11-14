//go:build preentest

package engine

import "testing"

func TestRunningInsideHook(t *testing.T) {
	if who, ok, err := runningInside("/a/Foo"); err != nil || ok || who != "" {
		t.Errorf("nothing declared: got (%q, %v, %v), want not running", who, ok, err)
	}
	restore := SetRunningExesForTest([]string{"/a/Foo/bin/tool", "/a/FooBar/x"})
	if who, ok, err := runningInside("/a/Foo"); err != nil || !ok || who != "tool" {
		t.Errorf("declared inside: got (%q, %v, %v), want (tool, true, nil)", who, ok, err)
	}
	if _, ok, err := runningInside("/a/Foo/bin/tool"); err != nil || !ok {
		t.Errorf("declared equal: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := runningInside("/a/Fo"); ok {
		t.Error("a name prefix must not match")
	}
	if _, _, err := runningInside("a/Foo"); err == nil {
		t.Error("relative dir must be refused")
	}
	restore()
	if _, ok, err := runningInside("/a/Foo"); err != nil || ok {
		t.Errorf("after restore: ok=%v err=%v, want not running", ok, err)
	}
}
