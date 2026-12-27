//go:build preentest

package perms

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const clientsXML = plistHead + `<dict>
<key>k1</key><dict><key>BundleId</key><string>com.example.alpha</string><key>Authorized</key><true/></dict>
<key>k2</key><dict><key>BundleId</key><string>com.example.beta</string><key>Authorized</key><false/></dict>
<key>k3</key><dict><key>Executable</key><string>/opt/tool</string></dict>
</dict>` + plistTail

const ncprefsXML = plistHead + `<dict><key>apps</key><array>
<dict><key>bundle-id</key><string>com.example.alpha</string><key>auth</key><integer>7</integer></dict>
</array></dict>` + plistTail

func (f fixture) clientsPath() string {
	return filepath.Join(f.sys, "var", "db", "locationd", "clients.plist")
}
func (f fixture) ncprefsPath() string {
	return filepath.Join(f.home, "Library", "Preferences", "com.apple.ncprefs.plist")
}

func put(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func wantListUnknown(t *testing.T, r ListResult, name, reason string) {
	t.Helper()
	if r.Source.Name != name || r.Source.State != StateUnknown || r.Source.Reason != reason ||
		r.Source.Detail != ReasonText(reason) || len(r.Apps) != 0 {
		t.Fatalf("want %s unknown %s, got %+v", name, reason, r)
	}
}

func TestReadLocation(t *testing.T) {
	f := newFixture(t)
	put(t, f.clientsPath(), clientsXML, 0o644)
	r := ReadLocation(context.Background())
	want := []ListedApp{{BundleID: "com.example.alpha", State: AuthAllowed}, {BundleID: "com.example.beta", State: AuthDenied}}
	if r.Source.State != StateOK || r.Source.Skipped != 1 || !strings.Contains(r.Source.Note, "1 entry") || !reflect.DeepEqual(r.Apps, want) {
		t.Fatalf("%+v", r)
	}
}

func TestReadNotifications(t *testing.T) {
	f := newFixture(t)
	put(t, f.ncprefsPath(), ncprefsXML, 0o600)
	r := ReadNotifications(context.Background())
	if r.Source.State != StateOK || !reflect.DeepEqual(r.Apps, []ListedApp{{BundleID: "com.example.alpha", State: StateHasSettings}}) {
		t.Fatalf("%+v", r)
	}
}

func TestPlistReadersNeverSayNone(t *testing.T) {
	f := newFixture(t)
	_ = f
	wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonNotFound)
	wantListUnknown(t, ReadNotifications(context.Background()), SourceNotifications, ReasonNotFound)
}

func TestPlistReadersWithNoRoot(t *testing.T) {
	wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonNoHome)
	wantListUnknown(t, ReadNotifications(context.Background()), SourceNotifications, ReasonNoHome)
}

func TestPlistBrokenFormsAreUnknown(t *testing.T) {
	for name, text := range map[string]string{
		"not a plist": "hello",
		"array":       plistHead + `<array/>` + plistTail,
		"entry shape": plistHead + `<dict><key>k</key><string>x</string></dict>` + plistTail,
		"empty":       "",
	} {
		f := newFixture(t)
		put(t, f.clientsPath(), text, 0o644)
		wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonMalformed)
		_ = name
	}
	f := newFixture(t)
	put(t, f.ncprefsPath(), plistHead+`<dict/>`+plistTail, 0o600)
	wantListUnknown(t, ReadNotifications(context.Background()), SourceNotifications, ReasonMalformed)
}

func TestPlistRefusals(t *testing.T) {
	t.Run("link", func(t *testing.T) {
		f := newFixture(t)
		put(t, f.clientsPath()+".real", clientsXML, 0o644)
		if err := os.Symlink(f.clientsPath()+".real", f.clientsPath()); err != nil {
			t.Fatal(err)
		}
		wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonLink)
	})
	t.Run("not a regular file", func(t *testing.T) {
		f := newFixture(t)
		if err := os.MkdirAll(f.clientsPath(), 0o755); err != nil {
			t.Fatal(err)
		}
		wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonNotRegular)
	})
	t.Run("wrong owner", func(t *testing.T) {
		f := newFixture(t)
		put(t, f.ncprefsPath(), ncprefsXML, 0o600)
		defer SetPlistOwnerForTest(uint32(os.Getuid()) + 1)()
		wantListUnknown(t, ReadNotifications(context.Background()), SourceNotifications, ReasonWrongOwner)
	})
	t.Run("writable by others", func(t *testing.T) {
		f := newFixture(t)
		put(t, f.clientsPath(), clientsXML, 0o666)
		wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonWritableByOther)
		put(t, f.clientsPath(), clientsXML, 0o664)
		wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonWritableByOther)
	})
	t.Run("too large", func(t *testing.T) {
		f := newFixture(t)
		put(t, f.clientsPath(), strings.Repeat("x", maxPlistBytes+1), 0o644)
		wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonTooLarge)
	})
	t.Run("too many entries", func(t *testing.T) {
		f := newFixture(t)
		var b strings.Builder
		b.WriteString(plistHead + "<dict>")
		for i := 0; i <= maxPlistEntries; i++ {
			b.WriteString("<key>k" + itoa(i) + "</key><dict/>")
		}
		b.WriteString("</dict>" + plistTail)
		put(t, f.clientsPath(), b.String(), 0o644)
		wantListUnknown(t, ReadLocation(context.Background()), SourceLocation, ReasonTooLarge)
	})
	t.Run("folder is a link", func(t *testing.T) {
		f := newFixture(t)
		put(t, filepath.Join(f.sys, "elsewhere", "clients.plist"), clientsXML, 0o644)
		if err := os.MkdirAll(filepath.Join(f.sys, "var", "db"), 0o755); err != nil {
			t.Fatal(err)
		}
		// A link inside the path is the system's own layout (/var): the folder
		// is resolved once and the file below it is read.
		if err := os.Symlink(filepath.Join(f.sys, "elsewhere"), filepath.Join(f.sys, "var", "db", "locationd")); err != nil {
			t.Fatal(err)
		}
		if r := ReadLocation(context.Background()); r.Source.State != StateOK {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		f := newFixture(t)
		put(t, f.clientsPath(), clientsXML, 0o644)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		wantListUnknown(t, ReadLocation(ctx), SourceLocation, ReasonCancelled)
		wantListUnknown(t, ReadNotifications(ctx), SourceNotifications, ReasonCancelled)
	})
}

func TestReadingAPlistChangesNothing(t *testing.T) {
	f := newFixture(t)
	put(t, f.clientsPath(), clientsXML, 0o644)
	put(t, f.ncprefsPath(), ncprefsXML, 0o600)
	a, b := listing(t, f.sys), listing(t, f.home)
	for i := 0; i < 3; i++ {
		ReadLocation(context.Background())
		ReadNotifications(context.Background())
	}
	if listing(t, f.sys) != a || listing(t, f.home) != b {
		t.Error("a file appeared, vanished or changed")
	}
	if got, _ := os.ReadFile(f.clientsPath()); string(got) != clientsXML {
		t.Error("the plist was changed")
	}
}

func stubCommands(answers map[string]string) (restore func(), calls *[][]string) {
	var got [][]string
	r := SetCommandForTest(func(id string, args []string) (int, string, error) {
		got = append(got, append([]string{id}, args...))
		if out, ok := answers[id]; ok {
			return 0, out, nil
		}
		return 1, "", nil
	})
	return r, &got
}

func TestReadSystemExtensionsAndVPN(t *testing.T) {
	restore, calls := stubCommands(map[string]string{"systemextensions": extGood, "vpn": vpnGood})
	defer restore()
	ext := ReadSystemExtensions(context.Background())
	if ext.Source.State != StateOK || len(ext.Apps) != 2 || ext.Apps[0].BundleID != "com.example.vpn.ext" ||
		ext.Apps[0].Detail != "network_extension" || ext.Apps[0].State != StateHasSettings {
		t.Fatalf("%+v", ext)
	}
	vpn := ReadVPN(context.Background())
	if vpn.Source.State != StateOK || len(vpn.Apps) != 2 || vpn.Source.Skipped != 1 {
		t.Fatalf("%+v", vpn)
	}
	want := [][]string{{"systemextensions", "list"}, {"vpn", "--nc", "list"}}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls: %v", *calls)
	}
}

func TestReadProfilesNote(t *testing.T) {
	restore, _ := stubCommands(map[string]string{"profiles": "There are no configuration profiles installed for the user\n"})
	r := ReadProfiles(context.Background())
	restore()
	if r.Source.State != StateOK || r.Count != 0 || r.Source.Note != "" {
		t.Fatalf("%+v", r)
	}
	restore, _ = stubCommands(map[string]string{"profiles": "_computerlevel[1] attribute: profileIdentifier: com.example.p\n"})
	defer restore()
	r = ReadProfiles(context.Background())
	if r.Count != 1 || !strings.Contains(r.Source.Note, "1 configuration profile") || strings.Contains(r.Source.Note, "com.example") {
		t.Fatalf("%+v", r)
	}
}

func TestCommandFailuresAreUnknown(t *testing.T) {
	// No stub: no program can be started.
	r := ReadSystemExtensions(context.Background())
	if r.Source.State != StateUnknown || r.Source.Reason != ReasonNoProgram {
		t.Fatalf("no stub: %+v", r)
	}
	restore := SetCommandForTest(func(string, []string) (int, string, error) { return 1, extGood, nil })
	r = ReadSystemExtensions(context.Background())
	restore()
	if r.Source.Reason != ReasonRunFailed || len(r.Apps) != 0 {
		t.Fatalf("exit 1: %+v", r)
	}
	restore = SetCommandForTest(func(string, []string) (int, string, error) { return 0, "", errors.New("boom") })
	r = ReadVPN(context.Background())
	restore()
	if r.Source.Reason != ReasonNoProgram {
		t.Fatalf("error: %+v", r)
	}
	restore = SetCommandForTest(func(string, []string) (int, string, error) { return 0, "garbage", nil })
	r = ReadVPN(context.Background())
	p := ReadProfiles(context.Background())
	restore()
	if r.Source.Reason != ReasonMalformed || p.Source.Reason != ReasonMalformed {
		t.Fatalf("garbage: %+v %+v", r, p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ReadVPN(ctx); got.Source.Reason != ReasonCancelled {
		t.Fatalf("cancelled: %+v", got)
	}
}
