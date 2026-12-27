//go:build preentest

package wifi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/wifi/wifitest"
)

var ctx = context.Background()

func no() error { return nil }

func TestListKeepsTheBytesOfOddNames(t *testing.T) {
	names := []string{" lead and trail ", "a\tb", "-option", "café \U0001F600", strings.Repeat("x", 32),
		strings.Repeat("x", 33), "evil\u202ename", "bad\xff\xfe", ""}
	f := wifitest.New(t, append(names, "Home", "Home")...)
	got, err := List(ctx, "en1")
	if err != nil {
		t.Fatal(err)
	}
	if want := append(slices.Clone(names), "Home"); !slices.Equal(got, want) {
		t.Fatalf("names %q, want %q", got, want)
	}
	pick := map[string]bool{names[0]: true, "café \U0001F600": true, names[4]: true, "Home": true}
	for _, n := range got {
		if (Check(n) == "") != pick[n] {
			t.Errorf("%q: reason %q", n, Check(n))
		}
		if s := Shown(n); s == "" || strings.ContainsAny(s, "\t\n\u202e\xff") {
			t.Errorf("%q is shown as %q", n, s)
		}
	}
	// A name with a line break is one row that cannot be picked.
	f.Networks("two\nlines", "Home")
	got, err = List(ctx, "en1")
	if err != nil || !slices.Equal(got, []string{"two\nlines", "Home"}) || Check(got[0]) == "" {
		t.Fatalf("names %q %v", got, err)
	}
}

func TestShownMarksOuterSpaces(t *testing.T) {
	for name, want := range map[string]string{
		"Home":        "Home",
		"Home ":       `Home\u{20}`,
		" Home":       `\u{20}Home`,
		"  ":          `\u{20}\u{20}`,
		"  My Home  ": `\u{20}\u{20}My Home\u{20}\u{20}`,
		"My Home":     "My Home",
	} {
		if got := Shown(name); got != want {
			t.Errorf("%q is shown as %q, want %q", name, got, want)
		}
	}
}

// The tool's text cannot tell a name with a line break and a tab from two names.
func TestNameWithBreakAndTabReadsAsTwo(t *testing.T) {
	got, err := parseNetworks([]byte("Preferred networks on en1:\n\tCafe\n\tHome\n"))
	if err != nil || !slices.Equal(got, []string{"Cafe", "Home"}) {
		t.Errorf("%q %v", got, err)
	}
}

func TestDevice(t *testing.T) {
	f := wifitest.New(t)
	for name, c := range map[string]struct{ ports, want string }{
		"several":   {wifitest.Ports + "\nHardware Port: Wi-Fi\nDevice: en7\n", "en1"},
		"airport":   {"Hardware Port: AirPort\nDevice: en12\n", "en12"},
		"none":      {"Hardware Port: Ethernet\nDevice: en0\n", ""},
		"bad shape": {"Hardware Port: Wi-Fi\nDevice: en1;rm\n", ""},
		"other":     {"Matériel : Wi-Fi\nAppareil : en1\n", ""},
	} {
		f.Set("ports", c.ports)
		got, err := Device(ctx)
		if got != c.want || (c.want == "") != errors.Is(err, ErrNoWifi) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

func TestTheLocaleIsSetToC(t *testing.T) {
	f := wifitest.New(t, "Home")
	f.Set("list.sh", `[ "$LANG" = C ] && [ "$LC_ALL" = C ] && [ -z "$HOME" ] || exit 1; /bin/cat "$D/list"`+"\n")
	if _, err := List(ctx, "en1"); err != nil {
		t.Fatal(err)
	}
}

func TestListFailures(t *testing.T) {
	old := timeout
	t.Cleanup(func() { timeout = old })
	for name, body := range map[string]string{
		"other heading": "echo 'Réseaux préférés sur en1 :'",
		"status":        `/bin/cat "$D/list"; exit 1`,
		"too much":      `/bin/cat "$D/list"; /usr/bin/head -c 70000 /dev/zero`,
		"too many":      `echo 'Preferred networks on en1:'; i=0; while [ $i -le 1000 ]; do printf '\t%d\n' $i; i=$((i+1)); done`,
		"slow":          "/bin/sleep 20",
	} {
		t.Run(name, func(t *testing.T) {
			f := wifitest.New(t, "SecretPlace")
			f.Set("list.sh", body+"\n")
			timeout = old
			if name == "slow" {
				timeout = 200 * time.Millisecond
			}
			start := time.Now()
			got, err := List(ctx, "en1")
			if err == nil || got != nil || strings.Contains(err.Error(), "SecretPlace") {
				t.Fatalf("%q %v", got, err)
			}
			if time.Since(start) > 15*time.Second {
				t.Error("took too long")
			}
		})
	}
}

func TestAMissingToolOrAReplacedPathRunsNothing(t *testing.T) {
	wifitest.New(t)
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	if _, err := Device(ctx); err == nil {
		t.Fatal("no tool, no error")
	}
}

func TestCurrent(t *testing.T) {
	f := wifitest.New(t)
	if _, known := Current(ctx, "en1"); known {
		t.Error("a hidden name is known")
	}
	f.Current(" Home ")
	if n, known := Current(ctx, "en1"); !known || n != " Home " {
		t.Errorf("%q %v", n, known)
	}
	// A name that writes a second line leaves it unknown.
	f.Current("x\n  SSID : Home")
	if _, known := Current(ctx, "en1"); known {
		t.Error("two lines and still known")
	}
}

func TestForgetAnswersFromTheListNotTheStatus(t *testing.T) {
	for name, c := range map[string]struct{ remove, want string }{
		"status 0 but still there": {"exit 0", StateStillHere},
		"status 1 but gone":        {`/usr/bin/grep -vxF -e "	$1" "$D/list" > "$D/new"; /bin/mv "$D/new" "$D/list"; exit 1`, StateGone},
		"list fails after":         {`echo 'exit 1' > "$D/list.sh"`, StateUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := wifitest.New(t, "Cafe")
			f.Set("remove", c.remove+"\n")
			got, err := Forget(ctx, "en1", []string{"Cafe"}, no)
			if err != nil || !slices.Equal(got, []string{c.want}) {
				t.Fatalf("%q %v, want %s", got, err, c.want)
			}
		})
	}
}

func TestForgetTakesOnlyListedNamesAndLeavesTheOneInUse(t *testing.T) {
	f := wifitest.New(t, "Home", "Cafe", " Cafe ")
	f.Current("Home")
	got, err := Forget(ctx, "en1", []string{"Elsewhere", "cafe", "Home", " Cafe "}, no)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{StateNotListed, StateNotListed, StateInUse, StateGone}; !slices.Equal(got, want) {
		t.Fatalf("states %q, want %q", got, want)
	}
	if want := []string{"networksetup -removepreferredwirelessnetwork en1  Cafe "}; !slices.Equal(f.Removals(), want) {
		t.Fatalf("removals %q", f.Removals())
	}
}

func TestForgetRefusals(t *testing.T) {
	many := make([]string, 101)
	for i := range many {
		many[i] = strings.Repeat("n", 1+i%30) + string(rune('A'+i%50))
	}
	for name, c := range map[string]struct {
		device string
		names  []string
	}{
		"101 names":       {"en1", many},
		"none":            {"en1", nil},
		"another device":  {"en0", []string{"Home"}},
		"a shape":         {"en1 -x", []string{"Home"}},
		"an option":       {"en1", []string{"-option"}},
		"twice":           {"en1", []string{"Home", "Home"}},
		"a control":       {"en1", []string{"Ho\nme"}},
		"a later bad one": {"en1", []string{"Home", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			f := wifitest.New(t, "Home", "-option")
			_, err := Forget(ctx, c.device, c.names, no)
			if !errors.Is(err, ErrRefused) || len(f.Removals()) != 0 {
				t.Fatalf("%v, removals %q", err, f.Removals())
			}
			if err != nil && strings.Contains(err.Error(), "Home") {
				t.Errorf("the error names a network: %v", err)
			}
		})
	}
}

func TestForgetStopsWithTheClient(t *testing.T) {
	f := wifitest.New(t, "one", "two")
	c, cancel := context.WithCancel(ctx)
	got, err := Forget(c, "en1", []string{"one", "two"}, func() error { cancel(); return nil })
	if err != nil || len(f.Removals()) != 0 || !slices.Equal(got, []string{StateStillHere, StateStillHere}) {
		t.Fatalf("%q %v %q", got, err, f.Removals())
	}
}

func TestForgetStopsWhenTheLineCannotBeWritten(t *testing.T) {
	f := wifitest.New(t, "one")
	bad := errors.New("no log")
	if _, err := Forget(ctx, "en1", []string{"one"}, func() error { return bad }); !errors.Is(err, bad) || len(f.Removals()) != 0 {
		t.Fatalf("%v %q", err, f.Removals())
	}
}
