// Package wifi lists the remembered Wi-Fi networks and forgets the ones it is
// given, with the system's own networksetup. It runs that tool and ipconfig
// with fixed arguments through package owner, never a shell. A network name is
// chosen by a stranger: its bytes are kept as they are, and no name is ever
// part of an error.
package wifi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
)

// The two programs, by their one path each.
const (
	Networksetup = "/usr/sbin/networksetup"
	Ipconfig     = "/usr/sbin/ipconfig"
)

// Bounds of one reading and of one request.
const (
	MaxNetworks = 1000
	MaxName     = 32
	MaxPick     = 100
)

// timeout is the time one run of a tool gets. A test shortens it.
var timeout = 10 * time.Second

// What became of a name that was asked to be forgotten.
const (
	StateGone      = "gone"
	StateStillHere = "still_there"
	StateNotListed = "not_listed"
	StateInUse     = "in_use"
	// StateUnknown is a removal that ran when the list could not be read after.
	StateUnknown = "unknown"
)

var (
	// ErrNoWifi says that this Mac has no Wi-Fi port.
	ErrNoWifi = errors.New("wifi: this Mac has no Wi-Fi")
	// ErrRefused is wrapped by every refusal of a request before anything ran.
	ErrRefused = errors.New("wifi: the request was refused")
)

var deviceShape = regexp.MustCompile(`^en[0-9]{1,3}$`)

// DeviceShape says whether s is shaped like the name of a network device.
func DeviceShape(s string) bool { return deviceShape.MatchString(s) }

// Check says why a name cannot be picked, or "" when it can.
func Check(name string) string {
	switch {
	case name == "":
		return "the name is empty"
	case len(name) > MaxName:
		return "the name is longer than 32 bytes"
	case !utf8.ValidString(name):
		return "the name is not readable text"
	case strings.IndexFunc(name, unsafeRune) >= 0:
		return "the name holds a control or direction-changing character"
	case strings.HasPrefix(name, "-"):
		return "the name starts with a hyphen, which the system tool would read as an option"
	}
	return ""
}

func unsafeRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
}

// Shown is a name as text that is safe to print: a byte or a character that
// could change the screen is written as an escape, and so is a space at the
// start or the end, so that two names never look the same. It is for display
// only: the system tools get the name as it is.
func Shown(name string) string {
	if name == "" {
		return "(no name)"
	}
	var b strings.Builder
	// The bytes from lead up to tail are the name without its outer spaces.
	lead := len(name) - len(strings.TrimLeft(name, " "))
	tail := len(strings.TrimRight(name, " "))
	for i, n := 0, 0; i < len(name); n++ {
		if n == 128 {
			b.WriteString("...")
			break
		}
		r, size := utf8.DecodeRuneInString(name[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, name[i])
		case unsafeRune(r), r == ' ' && (i < lead || i >= tail):
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// parseDevice finds the device of the Wi-Fi port in the output of
// -listallhardwareports.
func parseDevice(out []byte) (string, error) {
	wifiPort := false
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(line, "Hardware Port: "); ok {
			wifiPort = v == "Wi-Fi" || v == "AirPort"
		} else if v, ok := strings.CutPrefix(line, "Device: "); ok && wifiPort && DeviceShape(v) {
			return v, nil
		}
	}
	return "", ErrNoWifi
}

// parseNetworks reads the output of -listpreferredwirelessnetworks: a heading,
// then one name a line behind one tab. A line without the tab is the rest of a
// name that holds a line break, and joins the line before it, so that such a
// name shows as one that cannot be picked. Equal names are one. A name that
// holds a line break followed by a tab reads as two networks: the tool's text
// cannot tell them apart. No wrong network can go, because the tool gets only
// names the person picked.
func parseNetworks(out []byte) ([]string, error) {
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if !strings.HasPrefix(lines[0], "Preferred networks on ") {
		return nil, errors.New("wifi: the list of networks is not the expected one")
	}
	var all []string
	for _, line := range lines[1:] {
		if v, ok := strings.CutPrefix(line, "\t"); ok {
			all = append(all, v)
		} else if len(all) > 0 {
			all[len(all)-1] += "\n" + line
		} else {
			return nil, errors.New("wifi: the list of networks is not the expected one")
		}
	}
	seen := map[string]bool{}
	names := []string{}
	for _, n := range all {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) > MaxNetworks {
		return nil, fmt.Errorf("wifi: there are more than %d networks", MaxNetworks)
	}
	return names, nil
}

// run runs one of the two programs, vetted again each time. The C locale keeps
// the port names and the heading in English. Nothing else is passed on.
func run(ctx context.Context, path string, args ...string) (owner.Output, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "wifi", Binaries: []string{path}})
	if err != nil {
		return owner.Output{}, err
	}
	return owner.Run(ctx, b, args, []string{"LANG=C", "LC_ALL=C"}, timeout, owner.LogLimit)
}

// read is run for a reading: anything but a whole output with status 0 is an
// error.
func read(ctx context.Context, path string, args ...string) ([]byte, error) {
	out, err := run(ctx, path, args...)
	switch {
	case err != nil:
		return nil, err
	case out.Canceled:
		return nil, context.Canceled
	case out.TimedOut:
		return nil, errors.New("wifi: the system tool ran out of time")
	case out.StdoutCut:
		return nil, errors.New("wifi: the system tool wrote too much")
	case out.Signaled || out.Incomplete || out.Exit != 0:
		return nil, errors.New("wifi: the system tool failed")
	}
	return out.Stdout, nil
}

// Device is the device of the Wi-Fi port of this Mac.
func Device(ctx context.Context) (string, error) {
	out, err := read(ctx, Networksetup, "-listallhardwareports")
	if err != nil {
		return "", err
	}
	return parseDevice(out)
}

// List is the remembered networks of the device, by their exact bytes.
func List(ctx context.Context, device string) ([]string, error) {
	if !DeviceShape(device) {
		return nil, fmt.Errorf("%w: not a network device", ErrRefused)
	}
	out, err := read(ctx, Networksetup, "-listpreferredwirelessnetworks", device)
	if err != nil {
		return nil, err
	}
	return parseNetworks(out)
}

// Current is the network the device is on, when the system says it. ipconfig
// writes "SSID : <redacted>" where it hides the name, and then, or on any
// doubt, known is false. networksetup -getairportnetwork is not used: on a
// Mac that hides the name it says that the Mac is on no network.
func Current(ctx context.Context, device string) (name string, known bool) {
	if !DeviceShape(device) {
		return "", false
	}
	out, err := read(ctx, Ipconfig, "getsummary", device)
	if err != nil {
		return "", false
	}
	n := 0
	for _, line := range bytes.Split(out, []byte("\n")) {
		if v, ok := bytes.CutPrefix(bytes.TrimLeft(line, " \t"), []byte("SSID : ")); ok {
			name, n = string(v), n+1
		}
	}
	if n != 1 || name == "" || name == "<redacted>" {
		return "", false
	}
	return name, true
}

// Forget forgets the named networks of the device and says what became of each,
// in the order asked. It trusts nothing it is handed: the device must be the
// Wi-Fi one, every name must pass Check, and only a name the list holds, byte
// for byte, is given to the tool. The network in use is left when it is known.
// asked runs once before the first removal, and an error from it stops all.
// The answer comes from the list read again, never from an exit status. A
// cancelled ctx stops the removals.
func Forget(ctx context.Context, device string, names []string, asked func() error) ([]string, error) {
	if !DeviceShape(device) {
		return nil, fmt.Errorf("%w: not a network device", ErrRefused)
	}
	if len(names) == 0 || len(names) > MaxPick {
		return nil, fmt.Errorf("%w: a request names 1 to %d networks", ErrRefused, MaxPick)
	}
	picked := map[string]bool{}
	for _, n := range names {
		if Check(n) != "" || picked[n] {
			return nil, fmt.Errorf("%w: a name cannot be picked or is named twice", ErrRefused)
		}
		picked[n] = true
	}
	real, err := Device(context.WithoutCancel(ctx))
	if err != nil {
		return nil, err
	}
	if real != device {
		return nil, fmt.Errorf("%w: the device is not the Wi-Fi one", ErrRefused)
	}
	listed, err := set(context.WithoutCancel(ctx), device)
	if err != nil {
		return nil, err
	}
	current, known := Current(context.WithoutCancel(ctx), device)
	states := make([]string, len(names))
	var todo []int
	for i, n := range names {
		switch {
		case !listed[n]:
			states[i] = StateNotListed
		case known && n == current:
			states[i] = StateInUse
		default:
			todo = append(todo, i)
		}
	}
	if len(todo) == 0 {
		return states, nil
	}
	if err := asked(); err != nil {
		return nil, err
	}
	reached := map[int]bool{}
	for _, i := range todo {
		if ctx.Err() != nil {
			break
		}
		reached[i] = true
		// Neither an error nor the status is looked at: the list decides. A
		// removal that has started is left to end.
		_, _ = run(context.WithoutCancel(ctx), Networksetup, "-removepreferredwirelessnetwork", device, names[i])
	}
	after, err := set(context.WithoutCancel(ctx), device)
	for _, i := range todo {
		switch {
		case !reached[i]:
			states[i] = StateStillHere
		case err != nil:
			states[i] = StateUnknown
		case after[names[i]]:
			states[i] = StateStillHere
		default:
			states[i] = StateGone
		}
	}
	return states, nil
}

func set(ctx context.Context, device string) (map[string]bool, error) {
	names, err := List(ctx, device)
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m, nil
}
