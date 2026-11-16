//go:build preentest

package records

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/pkgdir"
)

// searchFolderCases makes the fake home's folders and returns one case per
// refusal, and the folders that must pass.
func searchFolderCases(t *testing.T, home string) (refused, allowed map[string]string) {
	t.Helper()
	good := mkdir(t, filepath.Join(home, "Sites", "ok"))
	mkdir(t, filepath.Join(good, "sub"))
	file := filepath.Join(home, "Sites", "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "Sites", "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	homeLink := filepath.Join(filepath.Dir(home), "homelink")
	if err := os.Symlink(home, homeLink); err != nil {
		t.Fatal(err)
	}
	outside := mkdir(t, filepath.Join(filepath.Dir(home), "outside"))
	refused = map[string]string{
		"empty":                  "",
		"relative":               "Sites/ok",
		"not clean, dot dot":     good + "/../ok",
		"not clean, trailing":    good + "/",
		"not clean, dot":         good + "/./",
		"not clean, double":      home + "//Sites",
		"outside the home":       outside,
		"the parent of the home": filepath.Dir(home),
		"a sibling of the home":  home + "2",
		"the root of the disk":   "/",
		"a system place":         "/System/Library",
		"another volume":         "/Volumes/Backup/Files",
		"protected":              mkdir(t, filepath.Join(home, ".ssh")),
		"protected, below":       mkdir(t, filepath.Join(home, ".ssh", "keys")),
		"missing":                filepath.Join(home, "Sites", "nope"),
		"a file":                 file,
		"a link":                 link,
		"below a link":           filepath.Join(link, "sub"),
		"a link to the home":     homeLink,
		"library":                mkdir(t, filepath.Join(home, "Library", "x")),
		"the library itself":     mkdir(t, filepath.Join(home, "Library")),
		"mobile documents":       mkdir(t, filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs")),
		"applications":           mkdir(t, filepath.Join(home, "Applications", "tools")),
		"hidden tool home":       mkdir(t, filepath.Join(home, ".nvm", "versions")),
		"inside a bundle":        mkdir(t, filepath.Join(home, "Sites", "Ed.app", "Contents")),
		"a photos library":       mkdir(t, filepath.Join(home, "Pictures", "Photos Library.photoslibrary", "originals")),
		"inside node_modules":    mkdir(t, filepath.Join(home, "Sites", "ok", "node_modules", "npm")),
		"node_modules itself":    filepath.Join(home, "Sites", "ok", "node_modules"),
	}
	allowed = map[string]string{
		"the home itself":      home,
		"a folder":             good,
		"a folder below it":    filepath.Join(good, "sub"),
		"documents":            mkdir(t, filepath.Join(home, "Documents")),
		"downloads":            mkdir(t, filepath.Join(home, "Downloads")),
		"desktop":              mkdir(t, filepath.Join(home, "Desktop")),
		"a folder in a folder": mkdir(t, filepath.Join(home, "Movies", "2026", "trip")),
		// The stored check refuses a hidden folder only at the home's top, and a
		// package only when it is a bundle in a tool's place; CheckFilesFolder
		// refuses more (see TestCheckFilesFolder).
		"a hidden folder below the top": mkdir(t, filepath.Join(home, "Sites", ".cache", "x")),
	}
	return refused, allowed
}

func TestCheckSearchFolderRefusesWhatTheStoreRefuses(t *testing.T) {
	home := fakeHome(t)
	s, _ := open(t)
	refused, allowed := searchFolderCases(t, home)
	for name, p := range refused {
		t.Run("refuse "+name, func(t *testing.T) {
			err := CheckSearchFolder(p)
			if !errors.Is(err, ErrRoot) {
				t.Fatalf("CheckSearchFolder(%q) = %v, want ErrRoot", p, err)
			}
			ok, storeErr := s.AddRoot("developer", p)
			if ok || !errors.Is(storeErr, ErrRoot) {
				t.Fatalf("AddRoot(%q) = %v, %v, want ErrRoot", p, ok, storeErr)
			}
			if err.Error() != storeErr.Error() {
				t.Errorf("reasons differ:\n exported: %v\n stored:   %v", err, storeErr)
			}
		})
	}
	for name, p := range allowed {
		t.Run("allow "+name, func(t *testing.T) {
			if err := CheckSearchFolder(p); err != nil {
				t.Fatalf("CheckSearchFolder(%q) = %v", p, err)
			}
			if ok, err := s.AddRoot("developer", p); !ok || err != nil {
				t.Fatalf("AddRoot(%q) = %v, %v", p, ok, err)
			}
		})
	}
}

// fakeDevices makes every path under the folder on another device.
func fakeDevices(t *testing.T, other string) {
	t.Helper()
	prev := deviceOf
	deviceOf = func(p string) (uint64, error) {
		d, err := prev(p)
		if p == other || len(p) > len(other) && p[:len(other)+1] == other+"/" {
			d++
		}
		return d, err
	}
	t.Cleanup(func() { deviceOf = prev })
}

func TestCheckFilesFolder(t *testing.T) {
	home := fakeHome(t)
	refusedBySearch, allowed := searchFolderCases(t, home)

	// Everything the stored check refuses is refused, with the same reason.
	for name, p := range refusedBySearch {
		t.Run("search refusal "+name, func(t *testing.T) {
			want := CheckSearchFolder(p)
			got := CheckFilesFolder(p)
			if !errors.Is(got, ErrRoot) || want == nil || got.Error() != want.Error() {
				t.Fatalf("CheckFilesFolder(%q) = %v, want %v", p, got, want)
			}
		})
	}

	mounted := mkdir(t, filepath.Join(home, "Mounted", "disk"))
	fakeDevices(t, filepath.Join(home, "Mounted"))
	pkgBit := mkdir(t, filepath.Join(home, "Work", "Looks Like Plain", "inner"))
	info := make([]byte, 32)
	info[8], info[9] = 0x20, 0x00 // kHasBundle
	if err := unix.Setxattr(filepath.Join(home, "Work", "Looks Like Plain"), "com.apple.FinderInfo", info, 0); err != nil {
		t.Skipf("cannot set Finder info here: %v", err)
	}
	refused := map[string]string{
		"another device (a mounted image)":   mounted,
		"below another device":               mkdir(t, filepath.Join(home, "Mounted", "disk", "sub")),
		"inside an app":                      mkdir(t, filepath.Join(home, "Sites", "Tool.app", "Contents")),
		"inside a framework":                 mkdir(t, filepath.Join(home, "Sites", "X.framework", "Versions")),
		"a package itself":                   mkdir(t, filepath.Join(home, "Sites", "Thing.bundle")),
		"inside an app library":              mkdir(t, filepath.Join(home, "Movies", "Edit.fcpbundle", "Event")),
		"an app library itself":              mkdir(t, filepath.Join(home, "Music", "Music Library.musiclibrary")),
		"inside a virtual machine":           mkdir(t, filepath.Join(home, "VMs", "Dev.utm", "Data")),
		"inside a virtual machine, capitals": mkdir(t, filepath.Join(home, "VMs", "Dev2.UTM", "Data")),
		"the package bit":                    pkgBit,
		"hidden, one level down":             mkdir(t, filepath.Join(home, "Sites", ".cache")),
		"hidden, deeper":                     mkdir(t, filepath.Join(home, "Sites", ".cache", "x", "y")),
		"hidden, in the middle":              mkdir(t, filepath.Join(home, "Documents", "a", ".git", "objects")),
	}
	for name, p := range refused {
		t.Run("refuse "+name, func(t *testing.T) {
			err := CheckFilesFolder(p)
			if !errors.Is(err, ErrRoot) {
				t.Fatalf("CheckFilesFolder(%q) = %v, want ErrRoot", p, err)
			}
		})
	}
	// These pass the stored check, so the Files check is the one that refuses.
	for _, name := range []string{"another device (a mounted image)", "below another device", "inside an app", "inside a framework",
		"a package itself", "inside an app library", "an app library itself", "inside a virtual machine",
		"inside a virtual machine, capitals", "the package bit", "hidden, one level down", "hidden, deeper", "hidden, in the middle"} {
		p := refused[name]
		switch name {
		case "inside an app", "inside a framework", "a package itself":
			continue // the stored check already refuses bundles
		}
		if err := CheckSearchFolder(p); err != nil {
			t.Errorf("%s: the stored check refused it as well (%v), so the case proves nothing about the Files check", name, err)
		}
	}
	for name, p := range allowed {
		if name == "a hidden folder below the top" {
			continue
		}
		t.Run("allow "+name, func(t *testing.T) {
			if err := CheckFilesFolder(p); err != nil {
				t.Fatalf("CheckFilesFolder(%q) = %v", p, err)
			}
		})
	}
}

// A folder the system calls a package, with an ending the catalogue does not list,
// is refused like any other package; one it does not call a package passes.
func TestCheckFilesFolderRefusesWhatTheSystemCallsAPackage(t *testing.T) {
	home := fakeHome(t)
	novel := mkdir(t, filepath.Join(home, "Writing", "Novel.scriv", "Files"))
	plain := mkdir(t, filepath.Join(home, "Writing", "Plain.thing", "Files"))
	prev := pkgdir.SystemSays
	defer func() { pkgdir.SystemSays = prev }()
	pkgdir.SystemSays = func(p string) bool { return strings.HasSuffix(p, ".scriv") }
	if err := CheckFilesFolder(novel); !errors.Is(err, ErrRoot) {
		t.Errorf("CheckFilesFolder(%q) = %v, want ErrRoot", novel, err)
	}
	if err := CheckFilesFolder(plain); err != nil {
		t.Errorf("CheckFilesFolder(%q) = %v", plain, err)
	}
}
