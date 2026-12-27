//go:build preentest

// Package wifitest puts stand-ins for networksetup and ipconfig below the fake
// root of a test build, where package owner looks for them. No test build runs
// the real tools.
package wifitest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
)

// Ports is a Mac with a cable port and a Wi-Fi port on en1.
const Ports = "\nHardware Port: Ethernet\nDevice: en0\nEthernet Address: 00:00:00:00:00:00\n\n" +
	"Hardware Port: Wi-Fi\nDevice: en1\nEthernet Address: 00:00:00:00:00:00\n"

// Redacted is a summary that hides the name of the network.
const Redacted = "<dictionary> {\n  BSSID : <redacted>\n  SSID : <redacted>\n}\n"

// Fake is the pair of stand-ins. Their answers are the files of Dir.
type Fake struct {
	t   *testing.T
	Dir string
}

// New installs the stand-ins: Ports, the given networks and a hidden name.
func New(t *testing.T, networks ...string) *Fake {
	t.Helper()
	if !paths.TestRootSet() {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(paths.SetRootForTest(dir))
	}
	root, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	f := &Fake{t: t, Dir: t.TempDir()}
	f.Set("ports", Ports)
	f.Set("summary", Redacted)
	f.Networks(networks...)
	// removed is what a removal does: it takes the one line out of the list.
	f.Set("remove", `/usr/bin/grep -vxF -e "	$1" "$D/list" > "$D/new"; /bin/mv "$D/new" "$D/list"`+"\n")
	f.Set("list.sh", `/bin/cat "$D/list"`+"\n")
	f.Tool(root, "networksetup", `case "$1" in
-listallhardwareports) /bin/cat "$D/ports" ;;
-listpreferredwirelessnetworks) . "$D/list.sh" ;;
-removepreferredwirelessnetwork) shift 2; . "$D/remove" ;;
*) exit 64 ;;
esac
`)
	f.Tool(root, "ipconfig", `/bin/cat "$D/summary"`+"\n")
	return f
}

// Tool writes one stand-in below root. It notes its arguments first.
func (f *Fake) Tool(root, name, body string) {
	f.t.Helper()
	p := filepath.Join(root, "usr", "sbin", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	script := "#!/bin/sh\nD='" + f.Dir + "'\nprintf '" + name + " %s\\n' \"$*\" >> \"$D/calls\"\n" + body
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		f.t.Fatal(err)
	}
}

// Set writes one of the answer files.
func (f *Fake) Set(name, body string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.Dir, name), []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// Networks sets the remembered networks.
func (f *Fake) Networks(names ...string) {
	f.t.Helper()
	s := "Preferred networks on en1:\n"
	for _, n := range names {
		s += "\t" + n + "\n"
	}
	f.Set("list", s)
}

// Current says that ipconfig names the network in use.
func (f *Fake) Current(name string) {
	f.t.Helper()
	f.Set("summary", "<dictionary> {\n  BSSID : <redacted>\n  SSID : "+name+"\n}\n")
}

// Removals is the argument line of every removal that was run, in order.
func (f *Fake) Removals() []string {
	f.t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.Dir, "calls"))
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "networksetup -remove") {
			out = append(out, l)
		}
	}
	return out
}
