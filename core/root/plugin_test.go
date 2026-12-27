//go:build preentest

package root

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
)

type fixedSigner codesig.Kind

func (s fixedSigner) VerifyBundle(p string) (codesig.Facts, error) { return s.Bundle(p) }

func (s fixedSigner) Bundle(string) (codesig.Facts, error) {
	return codesig.Facts{Kind: codesig.Kind(s), Valid: true}, nil
}

// invalidSigner names a kind of signer on a signature that does not verify.
type invalidSigner codesig.Kind

func (s invalidSigner) VerifyBundle(p string) (codesig.Facts, error) { return s.Bundle(p) }

func (s invalidSigner) Bundle(string) (codesig.Facts, error) {
	return codesig.Facts{Kind: codesig.Kind(s)}, nil
}

// appleName is a plug-in with Apple's identifier and the signature s.
func appleName(s interface {
	Bundle(path string) (codesig.Facts, error)
	VerifyBundle(path string) (codesig.Facts, error)
}) func(t *testing.T, mw *mworld) string {
	return func(t *testing.T, mw *mworld) string {
		t.Cleanup(SetBundleSignerForTest(s))
		return mw.plugin(onePlugin, "com.apple.thing")
	}
}

// plugin makes a plug-in folder below the fake /Library.
func (mw *mworld) plugin(rel, id string) string {
	p := filepath.Join(mw.sys, "Library", rel)
	mw.write(filepath.Join(p, "Contents", "Info.plist"), `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`+
		`<key>CFBundleIdentifier</key><string>`+id+`</string></dict></plist>`)
	return p
}

func (mw *mworld) pluginReq(p string) MoveRequest {
	mw.t.Helper()
	r := mw.req(p)
	r.Plugin, r.ExpectedOwners = true, nil
	return r
}

const onePlugin = "Spotlight/X.mdimporter"

func TestPluginMovesFromEveryFolderAndRestores(t *testing.T) {
	mw := newMWorld(t)
	for _, f := range paths.PluginFolders() {
		for _, s := range f.Suffixes {
			p := mw.plugin(f.Folder+"/A"+s, "org.example.a")
			outside := filepath.Join(mw.sys, "outside"+s)
			mw.write(outside, "o")
			if err := os.Symlink(outside, filepath.Join(p, "link")); err != nil {
				t.Fatal(err)
			}
			res, err := mw.m.Move(context.Background(), mw.pluginReq(p))
			if err != nil {
				t.Fatalf("%s %s: %v", f.Folder, s, err)
			}
			if exists(p) || !exists(mw.trashPath("A"+s)) || !exists(outside) || !res.Restorable {
				t.Fatalf("%s %s: %+v, trash %v", f.Folder, s, res, mw.trashNames())
			}
			if _, err := mw.m.Restore(context.Background(), res.ID, Options{}); err != nil {
				t.Fatalf("restore %s %s: %v", f.Folder, s, err)
			}
			if !exists(filepath.Join(p, "Contents/Info.plist")) {
				t.Fatalf("restore %s %s put nothing back", f.Folder, s)
			}
		}
	}
}

// The plug-in folders are opened for a plug-in only: a request that does not say
// it is one is refused by the lists of places.
func TestPluginFoldersAreNoPlaces(t *testing.T) {
	mw := newMWorld(t)
	p := mw.plugin(onePlugin, "org.example.a")
	_, err := mw.move(p)
	wantMoveError(t, err, StateRefused, ReasonNotAllowed)
	mw.untouched(p)
}

func TestPluginRefusals(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		setup  func(t *testing.T, mw *mworld) string
	}{
		{"wrong suffix", ReasonNotAllowed, func(t *testing.T, mw *mworld) string { return mw.plugin("Spotlight/X.plugin", "o.e.a") }},
		{"one level deeper", ReasonNotAllowed, func(t *testing.T, mw *mworld) string { return mw.plugin("Spotlight/d/X.mdimporter", "o.e.a") }},
		{"another folder", ReasonNotAllowed, func(t *testing.T, mw *mworld) string { return mw.plugin("Extensions/X.mdimporter", "o.e.a") }},
		{"plain file", ReasonNotAllowed, func(t *testing.T, mw *mworld) string {
			p := filepath.Join(mw.sys, "Library", onePlugin)
			mw.write(p, "x")
			return p
		}},
		{"link item", ReasonLink, func(t *testing.T, mw *mworld) string {
			real := mw.plugin("elsewhere/X.mdimporter", "o.e.a")
			p := filepath.Join(mw.sys, "Library", onePlugin)
			mw.mkdir(filepath.Dir(p))
			os.Symlink(real, p)
			return p
		}},
		{"link folder", ReasonLink, func(t *testing.T, mw *mworld) string {
			real := mw.plugin("elsewhere/X.mdimporter", "o.e.a")
			os.Symlink(filepath.Dir(real), filepath.Join(mw.sys, "Library", "Spotlight"))
			return filepath.Join(mw.sys, "Library", onePlugin)
		}},
		{"link higher up", ReasonLink, func(t *testing.T, mw *mworld) string {
			real := mw.plugin("elsewhere/Plug-Ins/HAL/X.driver", "o.e.a")
			os.Symlink(filepath.Dir(filepath.Dir(filepath.Dir(real))), filepath.Join(mw.sys, "Library", "Audio"))
			return filepath.Join(mw.sys, "Library/Audio/Plug-Ins/HAL/X.driver")
		}},
		{"folder everybody writes", ReasonNotAllowed, func(t *testing.T, mw *mworld) string {
			p := mw.plugin(onePlugin, "o.e.a")
			os.Chmod(filepath.Dir(p), 0o777)
			return p
		}},
		{"Library everybody writes", ReasonNotAllowed, func(t *testing.T, mw *mworld) string {
			p := mw.plugin(onePlugin, "o.e.a")
			os.Chmod(filepath.Join(mw.sys, "Library"), 0o777)
			return p
		}},
		{"system account", ReasonOwnerUnexpected, func(t *testing.T, mw *mworld) string {
			entryUID = func(*unix.Stat_t) uint32 { return 70 }
			return mw.plugin(onePlugin, "o.e.a")
		}},
		{"another person", ReasonOwnerUnexpected, func(t *testing.T, mw *mworld) string {
			uid := mw.uid + 1
			entryUID = func(*unix.Stat_t) uint32 { return uid }
			return mw.plugin(onePlugin, "o.e.a")
		}},
		{"setuid inside", ReasonSetID, func(t *testing.T, mw *mworld) string {
			p := mw.plugin(onePlugin, "o.e.a")
			s := filepath.Join(p, "Contents", "tool")
			mw.write(s, "x")
			if err := unix.Chmod(s, 0o4755); err != nil {
				t.Fatal(err)
			}
			return p
		}},
		{"immutable", ReasonFlags, func(t *testing.T, mw *mworld) string {
			entryFlags = func(*unix.Stat_t) uint32 { return unix.UF_IMMUTABLE }
			return mw.plugin(onePlugin, "o.e.a")
		}},
		{"another device inside", ReasonOtherDevice, func(t *testing.T, mw *mworld) string {
			entryVolume = func(rel string, st *unix.Stat_t) uint64 {
				if rel == "Contents" {
					return 99
				}
				return uint64(uint32(st.Dev))
			}
			return mw.plugin(onePlugin, "o.e.a")
		}},
		{"signed by Apple", ReasonProtected, func(t *testing.T, mw *mworld) string {
			t.Cleanup(SetBundleSignerForTest(fixedSigner(codesig.Apple)))
			return mw.plugin(onePlugin, "com.apple.thing")
		}},
		{"signed by Apple, other name", ReasonProtected, func(t *testing.T, mw *mworld) string {
			t.Cleanup(SetBundleSignerForTest(fixedSigner(codesig.Apple)))
			return mw.plugin(onePlugin, "org.example.a")
		}},
		{"Apple's name, signature unknown", ReasonProtected, func(t *testing.T, mw *mworld) string {
			return mw.plugin(onePlugin, "com.apple.thing")
		}},
		{"Apple's name, broken signature", ReasonProtected, appleName(fixedSigner(codesig.Broken))},
		{"Apple's name, no signature", ReasonProtected, appleName(fixedSigner(codesig.Unsigned))},
		{"Apple's name, ad-hoc signature", ReasonProtected, appleName(fixedSigner(codesig.AdHoc))},
		{"Apple's name, a Developer ID that does not verify", ReasonProtected, appleName(invalidSigner(codesig.DeveloperID))},
		{"Apple's name, an App Store signature", ReasonProtected, appleName(fixedSigner(codesig.AppStore))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mw := newMWorld(t)
			p := c.setup(t, mw)
			st := statOf(t, p)
			req := MoveRequest{Path: mw.logical(p), Plugin: true, Identity: Identity{Dev: uint64(uint32(st.Dev)),
				Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT, Birth: btime(st)}}
			for _, dry := range []bool{true, false} {
				req.DryRun = dry
				_, err := mw.m.Move(context.Background(), req)
				wantMoveError(t, err, StateRefused, c.reason)
			}
			mw.untouched(p)
		})
	}
}

func TestPluginOfAnotherSignerWithAppleName(t *testing.T) {
	mw := newMWorld(t)
	t.Cleanup(SetBundleSignerForTest(fixedSigner(codesig.DeveloperID)))
	p := mw.plugin(onePlugin, "com.apple.thing")
	if _, err := mw.m.Move(context.Background(), mw.pluginReq(p)); err != nil {
		t.Fatal(err)
	}
}

func TestPluginDryRunMovesNothing(t *testing.T) {
	mw := newMWorld(t)
	p := mw.plugin(onePlugin, "o.e.a")
	req := mw.pluginReq(p)
	req.DryRun = true
	if _, err := mw.m.Move(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	mw.untouched(p)
}

// The object is swapped after the scan, and again after the checks: in both the
// new object is never renamed.
func TestPluginSwapped(t *testing.T) {
	for _, when := range []string{"after the scan", "after the checks"} {
		t.Run(when, func(t *testing.T) {
			mw := newMWorld(t)
			p := mw.plugin(onePlugin, "o.e.a")
			req := mw.pluginReq(p)
			swap := func() {
				if err := os.Rename(p, p+".old"); err != nil {
					t.Fatal(err)
				}
				mw.plugin(onePlugin, "o.e.other")
			}
			moved := 0
			if when == "after the scan" {
				swap()
			} else {
				t.Cleanup(SetBeforeMoveForTest(swap))
			}
			t.Cleanup(SetGiveHooksForTest(nil, nil, func(string) { moved++ }))
			_, err := mw.m.Move(context.Background(), req)
			if err == nil {
				t.Fatal("a swapped plug-in was moved")
			}
			if !exists(p) || !exists(p+".old") || len(mw.trashNames()) != 0 || mw.chownCount() != 0 {
				t.Fatalf("trash %v, owners changed %d: %v", mw.trashNames(), mw.chownCount(), err)
			}
			if moved != 0 {
				t.Errorf("an unchecked object was renamed %d times", moved)
			}
		})
	}
}

// A plug-in swapped in after the last check goes into the Trash and stays there:
// the plug-in folder gets nothing back.
func TestPluginSwappedAtTheRename(t *testing.T) {
	mw := newMWorld(t)
	p := mw.plugin(onePlugin, "o.e.a")
	req := mw.pluginReq(p)
	onRename(t, func() {
		if err := os.Rename(p, p+".old"); err != nil {
			t.Fatal(err)
		}
		mw.plugin(onePlugin, "o.e.other")
	})
	_, err := mw.m.Move(context.Background(), req)
	wantMoveError(t, err, StateFailed, ReasonChanged)
	if exists(p) || !exists(p+".old") || len(mw.trashNames()) != 1 || mw.chownCount() != 0 {
		t.Fatalf("trash %v, owners changed %d", mw.trashNames(), mw.chownCount())
	}
}

// Only the Trash of the person of the mover is used, and with none nothing moves.
func TestPluginTrashFails(t *testing.T) {
	mw := newMWorld(t)
	p := mw.plugin(onePlugin, "o.e.a")
	other := filepath.Join(mw.sys, "Users", "other", ".Trash")
	mw.mkdir(other)
	if err := os.RemoveAll(filepath.Join(mw.home, ".Trash")); err != nil {
		t.Fatal(err)
	}
	mw.write(filepath.Join(mw.home, ".Trash"), "not a folder")
	if _, err := mw.m.Move(context.Background(), mw.pluginReq(p)); err == nil {
		t.Fatal("moved with no Trash")
	}
	if !exists(filepath.Join(p, "Contents/Info.plist")) {
		t.Fatal("the plug-in is gone")
	}
	if n, _ := os.ReadDir(other); len(n) != 0 {
		t.Fatalf("another person's Trash holds %v", n)
	}
}

func btime(st unix.Stat_t) time.Time { return time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)) }
