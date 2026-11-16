//go:build !preentest

package apps

import (
	"os"
	"testing"
)

// The real flag and volume reads, on paths below /System only. No /Applications
// path is read. A path that is not there skips the test.
func TestRealFlagsAndVolumesBelowSystem(t *testing.T) {
	calc := "/System/Applications/Calculator.app"
	if _, err := os.Lstat(calc); err != nil {
		t.Skipf("no %s: %v", calc, err)
	}
	flags, err := statFlags(calc)
	if err != nil {
		t.Fatal(err)
	}
	if flags&sfRestricted == 0 {
		t.Errorf("%s: flags %#x, the restricted flag is not set", calc, flags)
	}
	info, err := volumeInfo(calc)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mount != "/" || !volumeKeptByMacOS(calc) {
		t.Errorf("%s: volume %+v, kept by macOS %v", calc, info, volumeKeptByMacOS(calc))
	}
	if !protectedByMacOS(calc, "") {
		t.Errorf("%s is not protected", calc)
	}

	safari := "/System/Cryptexes/App/System/Applications/Safari.app"
	if _, err := os.Lstat(safari); err != nil {
		t.Logf("no %s: %v", safari, err)
		return
	}
	si, err := volumeInfo(safari)
	if err != nil {
		t.Fatal(err)
	}
	if !volumeKeptByMacOS(safari) {
		t.Errorf("%s: volume %+v is not kept by macOS", safari, si)
	}
	if si.Mount == dataVolumePath {
		t.Errorf("%s is on the Data volume", safari)
	}
}
