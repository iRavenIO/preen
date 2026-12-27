package perms

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// Every text below is written by hand in the shape the design describes, with
// ids of the example domain. Nothing is pasted from a real Mac.

const extGood = "2 extension(s)\n" +
	"--- com.apple.system_extension.network_extension\n" +
	"enabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n" +
	"*\t*\tTEAM000001\tcom.example.vpn.ext (1.2/34)\tExample VPN\t[activated enabled]\n" +
	"--- com.apple.system_extension.endpoint_security\n" +
	"enabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n" +
	"\t*\tTEAM000002\tcom.example.guard (2.0/5)\tExample Guard\t[activated waiting for user]\n"

func TestParseSystemExtensions(t *testing.T) {
	got, ok := parseSystemExtensions(extGood)
	want := []SysExt{{"com.example.vpn.ext", "network_extension"}, {"com.example.guard", "endpoint_security"}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v", got, ok)
	}
	if got, ok := parseSystemExtensions(strings.ReplaceAll(extGood, "\n", "\r\n")); !ok || len(got) != 2 {
		t.Errorf("CRLF: %v %v", got, ok)
	}
	if got, ok := parseSystemExtensions("0 extension(s)\n"); !ok || len(got) != 0 {
		t.Errorf("none: %v %v", got, ok)
	}
}

// Today's macOS ends a category line with a hint in brackets.
func TestParseSystemExtensionsCategoryWithAHint(t *testing.T) {
	text := "2 extension(s)\n" +
		"--- com.apple.system_extension.network_extension (Go to 'System Settings > General > Login Items & Extensions > Network Extensions' to modify these system extension(s))\n" +
		"enabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n" +
		"*\t*\tTEAM000001\tcom.example.vpn.ext (1.2/34)\tExample VPN\t[activated enabled]\n" +
		"--- com.apple.system_extension.endpoint_security (Go to 'System Settings > Privacy & Security > Endpoint Security Extensions' to modify these system extension(s))\n" +
		"enabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n" +
		"\t*\tTEAM000002\tcom.example.guard (2.0/5)\tExample Guard\t[activated waiting for user]\n"
	got, ok := parseSystemExtensions(text)
	want := []SysExt{{"com.example.vpn.ext", "network_extension"}, {"com.example.guard", "endpoint_security"}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v", got, ok)
	}
	for name, line := range map[string]string{
		"open bracket":   "--- com.apple.system_extension.x (no end",
		"tab in hint":    "--- com.apple.system_extension.x (a\tb)",
		"text after":     "--- com.apple.system_extension.x (hint) more",
		"no space":       "--- com.apple.system_extension.x(hint)",
		"bad characters": "--- bad category! (hint)",
	} {
		bad := "1 extension(s)\n" + line + "\nenabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n*\t*\tT\tcom.example.a (1)\tn\t[s]\n"
		if got, ok := parseSystemExtensions(bad); ok || got != nil {
			t.Errorf("%s: %v %v", name, got, ok)
		}
	}
}

func TestParseSystemExtensionsBrokenForms(t *testing.T) {
	cases := map[string]string{
		"empty":                "",
		"no count":             "--- com.apple.system_extension.x\n",
		"count too high":       strings.Replace(extGood, "2 extension(s)", "3 extension(s)", 1),
		"count too low":        strings.Replace(extGood, "2 extension(s)", "1 extension(s)", 1),
		"row before header":    "1 extension(s)\n--- c\n*\t*\tT\tcom.example.a (1)\tn\t[s]\n",
		"row without category": "1 extension(s)\nenabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n*\t*\tT\tcom.example.a (1)\tn\t[s]\n",
		"other header":         strings.Replace(extGood, "teamID\tbundleID", "team\tbundleID", 1),
		"five fields":          strings.Replace(extGood, "TEAM000001\t", "", 1),
		"seven fields":         strings.Replace(extGood, "Example VPN\t", "Example VPN\tx\t", 1),
		"bad bundle id":        strings.Replace(extGood, "com.example.vpn.ext (1.2/34)", "not an id (1.2/34)", 1),
		"no version":           strings.Replace(extGood, "com.example.guard (2.0/5)", "com.example.guard", 1),
		"bad category":         strings.Replace(extGood, "--- com.apple.system_extension.network_extension", "--- bad category!", 1),
		"prose":                "Something else entirely\n",
		"too many lines":       "1 extension(s)\n" + strings.Repeat("\n--- c", maxLines+1),
	}
	for name, text := range cases {
		if got, ok := parseSystemExtensions(text); ok || got != nil {
			t.Errorf("%s: %v %v", name, got, ok)
		}
	}
}

const vpnGood = "Available network connection services in the current set (*=enabled):\n" +
	"* (Connected)      11111111-2222-3333-4444-555555555555 VPN (com.example.vpn) \"Example\"   [VPN:com.example.vpn]\n" +
	"* (Disconnected)   66666666-7777-8888-9999-000000000000 PPP --> en0 \"Other\"   [PPP:L2TP]\n" +
	"  (Disconnected)   aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee VPN (com.example.second) \"Two\"   [VPN:com.example.second]\n"

func TestParseVPN(t *testing.T) {
	ids, skipped, ok := parseVPN(vpnGood)
	if !ok || skipped != 1 || !reflect.DeepEqual(ids, []string{"com.example.vpn", "com.example.second"}) {
		t.Fatalf("%v %d %v", ids, skipped, ok)
	}
	if ids, _, ok := parseVPN(ncHeader + "\n"); !ok || len(ids) != 0 {
		t.Errorf("header only: %v %v", ids, ok)
	}
	if ids, _, ok := parseVPN(vpnGood + vpnGood[len(ncHeader)+1:]); !ok || len(ids) != 2 {
		t.Errorf("repeated lines must not repeat ids: %v %v", ids, ok)
	}
}

func TestParseVPNBrokenForms(t *testing.T) {
	cases := map[string]string{
		"empty":        "",
		"other header": "Services:\n",
		"no tail":      ncHeader + "\n* (Connected) 1111 VPN (com.example.vpn) \"x\"\n",
		"bad id":       ncHeader + "\n* (Connected) 1111 VPN \"x\" [VPN:not an id]\n",
		"empty id":     ncHeader + "\n* (Connected) 1111 VPN \"x\" [VPN:]\n",
		"no id":        ncHeader + "\n* (Connected) 1111 VPN \"x\" [VPN]\n",
		"prose":        "scutil: connection failed\n",
	}
	for name, text := range cases {
		if ids, _, ok := parseVPN(text); ok || ids != nil {
			t.Errorf("%s: %v %v", name, ids, ok)
		}
	}
}

func TestParseProfiles(t *testing.T) {
	if n, ok := parseProfiles("There are no configuration profiles installed for the user\n"); !ok || n != 0 {
		t.Errorf("none: %d %v", n, ok)
	}
	two := "_computerlevel[1] attribute: profileIdentifier: com.example.one\n_computerlevel[2] attribute: profileIdentifier: com.example.two\n"
	if n, ok := parseProfiles(two); !ok || n != 2 {
		t.Errorf("two: %d %v", n, ok)
	}
	for name, text := range map[string]string{
		"empty":   "",
		"prose":   "profiles: needs root\n",
		"mixed":   two + "There are no configuration profiles installed\n",
		"spaces":  "   \n",
		"no list": "attribute: name: x\n",
	} {
		if n, ok := parseProfiles(text); ok {
			t.Errorf("%s: %d %v", name, n, ok)
		}
	}
}

func TestValidBundleID(t *testing.T) {
	for _, ok := range []string{"com.example.app", "org.x", "a.b-c_d.E1"} {
		if !validBundleID(ok) {
			t.Errorf("%q must pass", ok)
		}
	}
	for _, bad := range []string{"", "nodot", "com..app", ".com.app", "com.app.", "com.exa mple", "com.ex/ample", "com.example\x00", strings.Repeat("a.", 130)} {
		if validBundleID(bad) {
			t.Errorf("%q must fail", bad)
		}
	}
}

func TestCommandFormsAreFixed(t *testing.T) {
	for id, f := range cmdForms {
		if !strings.HasPrefix(f.Binary, "/") || len(f.Args) == 0 {
			t.Errorf("%s: %+v", id, f)
		}
		for _, a := range f.Args {
			if a != "list" && a != "--nc" {
				t.Errorf("%s: argument %q is not a read form", id, a)
			}
		}
		if err := vetCommand(id, f.Args); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	for _, bad := range []struct {
		id   cmdID
		args []string
	}{
		{cmdProfiles, []string{"remove", "-all"}},
		{cmdProfiles, nil},
		{cmdVPN, []string{"list"}},
		{cmdVPN, []string{"--nc", "list", "x"}},
		{cmdSystemExtensions, []string{"uninstall"}},
		{cmdID("other"), []string{"list"}},
	} {
		if vetCommand(bad.id, bad.args) == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

func TestRunCommandStartsOnlyTheTable(t *testing.T) {
	var got [][]string
	start := func(ctx context.Context, id cmdID, binary string, args []string) (runOutput, error) {
		got = append(got, append([]string{string(id), binary}, args...))
		return runOutput{}, nil
	}
	if _, err := runCommand(context.Background(), cmdVPN, start); err != nil {
		t.Fatal(err)
	}
	if _, err := runCommand(context.Background(), cmdID("shell"), start); err == nil {
		t.Error("a command outside the table ran")
	}
	want := [][]string{{"vpn", "/usr/sbin/scutil", "--nc", "list"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestParseEntriesLocation(t *testing.T) {
	xml := plistHead + `<dict>
<key>k1</key><dict><key>BundleId</key><string>com.example.zeta</string><key>Authorized</key><true/><key>BundlePath</key><string>/x</string></dict>
<key>k2</key><dict><key>BundleId</key><string>com.example.alpha</string><key>Authorized</key><false/></dict>
<key>k3</key><dict><key>BundleId</key><string>com.example.beta</string><key>Authorized</key><string>yes</string></dict>
<key>k4</key><dict><key>BundleId</key><string>com.example.gamma</string></dict>
<key>k5</key><dict><key>Executable</key><string>/opt/tool</string><key>Authorized</key><true/></dict>
<key>k6</key><dict><key>BundleId</key><integer>5</integer></dict>
<key>k7</key><dict><key>BundleId</key><string></string></dict>
</dict>` + plistTail
	got, skipped, fail := parseEntries([]byte(xml), listLocation)
	want := []listEntry{{"com.example.alpha", 0}, {"com.example.beta", -1}, {"com.example.gamma", -1}, {"com.example.zeta", 1}}
	if fail != 0 || skipped != 3 || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %d %d", got, skipped, fail)
	}
}

// The list of Location Services on a real Mac holds a number among its
// dictionaries, some entries with a string BundleId, some with a boolean
// Authorized, many with neither. The number is no entry and is counted.
func TestParseEntriesLocationWithANumberAmongTheEntries(t *testing.T) {
	xml := plistHead + `<dict>
<key>k1</key><dict><key>BundleId</key><string>com.example.zeta</string><key>Authorized</key><true/></dict>
<key>k2</key><dict><key>Executable</key><string>/opt/tool</string><key>Authorized</key><false/></dict>
<key>k3</key><dict><key>Other</key><integer>3</integer></dict>
<key>Version</key><real>7.5</real>
</dict>` + plistTail
	got, skipped, fail := parseEntries([]byte(xml), listLocation)
	want := []listEntry{{"com.example.zeta", 1}}
	if fail != 0 || skipped != 3 || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %d %d", got, skipped, fail)
	}
	// A list in which nothing is a dictionary is not this list.
	only := plistHead + `<dict><key>a</key><real>1.5</real><key>b</key><string>x</string></dict>` + plistTail
	if got, _, fail := parseEntries([]byte(only), listLocation); fail != parseShape || got != nil {
		t.Errorf("no entry at all: %v %d", got, fail)
	}
	// The notification list stays strict: an app that is not a dictionary is a failure.
	nc := plistHead + `<dict><key>apps</key><array><dict><key>bundle-id</key><string>com.example.a</string></dict><real>1.5</real></array></dict>` + plistTail
	if got, _, fail := parseEntries([]byte(nc), listNotifications); fail != parseShape || got != nil {
		t.Errorf("notifications: %v %d", got, fail)
	}
}

func TestParseEntriesNotifications(t *testing.T) {
	xml := plistHead + `<dict><key>apps</key><array>
<dict><key>bundle-id</key><string>com.example.two</string><key>auth</key><integer>7</integer><key>path</key><string>/secret</string></dict>
<dict><key>bundle-id</key><string>com.example.one</string></dict>
<dict><key>path</key><string>/only/a/path</string></dict>
</array></dict>` + plistTail
	got, skipped, fail := parseEntries([]byte(xml), listNotifications)
	want := []listEntry{{"com.example.one", -1}, {"com.example.two", -1}}
	if fail != 0 || skipped != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %d %d", got, skipped, fail)
	}
}

const (
	plistHead = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">`
	plistTail = `</plist>`
)

func TestParseEntriesBrokenForms(t *testing.T) {
	loc := map[string]struct {
		text string
		want int
	}{
		"empty":           {"", parseNotPlist},
		"not a plist":     {"hello", parseNotPlist},
		"array on top":    {plistHead + `<array><dict/></array>` + plistTail, parseNotPlist},
		"entry is string": {plistHead + `<dict><key>k</key><string>x</string></dict>` + plistTail, parseShape},
		"entry is array":  {plistHead + `<dict><key>k</key><array/></dict>` + plistTail, parseShape},
		"truncated":       {plistHead + `<dict><key>k</key><dict>`, parseNotPlist},
	}
	for name, c := range loc {
		if got, _, fail := parseEntries([]byte(c.text), listLocation); fail != c.want || got != nil {
			t.Errorf("location %s: %v %d", name, got, fail)
		}
	}
	nc := map[string]struct {
		text string
		want int
	}{
		"no apps key":   {plistHead + `<dict/>` + plistTail, parseShape},
		"apps is dict":  {plistHead + `<dict><key>apps</key><dict/></dict>` + plistTail, parseShape},
		"app is string": {plistHead + `<dict><key>apps</key><array><string>x</string></array></dict>` + plistTail, parseShape},
		"array on top":  {plistHead + `<array/>` + plistTail, parseNotPlist},
	}
	for name, c := range nc {
		if got, _, fail := parseEntries([]byte(c.text), listNotifications); fail != c.want || got != nil {
			t.Errorf("notifications %s: %v %d", name, got, fail)
		}
	}
}

func TestParseEntriesBound(t *testing.T) {
	entry := `<key>k%d</key><dict><key>BundleId</key><string>com.example.a</string></dict>`
	var b strings.Builder
	b.WriteString(plistHead + "<dict>")
	for i := 0; i < maxPlistEntries+1; i++ {
		b.WriteString(strings.Replace(entry, "%d", itoa(i), 1))
	}
	b.WriteString("</dict>" + plistTail)
	if _, _, fail := parseEntries([]byte(b.String()), listLocation); fail != parseTooMany {
		t.Errorf("over the bound: %d", fail)
	}
	var c strings.Builder
	c.WriteString(plistHead + "<dict>")
	for i := 0; i < maxPlistEntries; i++ {
		c.WriteString(strings.Replace(entry, "%d", itoa(i), 1))
	}
	c.WriteString("</dict>" + plistTail)
	if got, _, fail := parseEntries([]byte(c.String()), listLocation); fail != 0 || len(got) != maxPlistEntries {
		t.Errorf("at the bound: %d %d", len(got), fail)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var d []byte
	for ; i > 0; i /= 10 {
		d = append([]byte{byte('0' + i%10)}, d...)
	}
	return string(d)
}

func TestPlistIDsAreCappedAt1024Bytes(t *testing.T) {
	ok := "com.example." + strings.Repeat("a", 1024-len("com.example."))
	long := ok + "a"
	xml := plistHead + `<dict><key>k1</key><dict><key>BundleId</key><string>` + ok + `</string></dict>` +
		`<key>k2</key><dict><key>BundleId</key><string>` + long + `</string></dict></dict>` + plistTail
	got, skipped, fail := parseEntries([]byte(xml), listLocation)
	if fail != 0 || skipped != 1 || len(got) != 1 || got[0].ID != ok {
		t.Fatalf("%d %d %d", len(got), skipped, fail)
	}
}
