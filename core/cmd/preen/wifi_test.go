//go:build preentest

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/wifi/wifitest"
)

func TestWifiCommandListsAndForgetsNothing(t *testing.T) {
	f := wifitest.New(t, "Home", "evil\u202ename")
	f.Current("Home")
	var out, errw bytes.Buffer
	if code := run([]string{"wifi"}, strings.NewReader(""), &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	want := "Home  (in use)\nevil\\u{202e}name\nForget networks in the window.\n"
	if out.String() != want || len(f.Removals()) != 0 {
		t.Fatalf("%q %q", out.String(), f.Removals())
	}
}
