//go:build !preentest

package apps

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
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

// The handle reads, on the real "/" and on Calculator, by open handles and not
// by name: the restricted flag is on Calculator and its volume is mounted on
// "/". Only paths below /System and "/" itself are opened.
func TestRealHandleReadsOfTheSystemVolume(t *testing.T) {
	calc := "/System/Applications/Calculator.app"
	if _, err := os.Lstat(calc); err != nil {
		t.Skipf("no %s: %v", calc, err)
	}
	rootFD, err := openDir(-1, "/")
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(rootFD)
	_, rootVol, err := fdFacts(rootFD, "/")
	if err != nil {
		t.Fatal(err)
	}
	if rootVol.Mount != "/" || rootVol.ID == "" {
		t.Errorf("the volume of /: %+v", rootVol)
	}
	fd, err := openDir(-1, calc)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	flags, vol, err := fdFacts(fd, calc)
	if err != nil {
		t.Fatal(err)
	}
	if flags&sfRestricted == 0 {
		t.Errorf("Calculator: flags %#x, no restricted flag", flags)
	}
	if vol.Mount != "/" || vol.ID != rootVol.ID {
		t.Errorf("Calculator: volume %+v, the volume of / is %+v", vol, rootVol)
	}
	// The same chain by openat, one name at a time, with no link followed.
	fd2, err := openDir(rootFD, "System")
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd2)
	if f, _, err := fdFacts(fd2, "/System"); err != nil || f&sfRestricted == 0 {
		t.Errorf("/System: flags %#x err %v", f, err)
	}
	// A real path of the real root is cut with the root "/" in the form the
	// judgement uses: no doubled slash anywhere.
	if j, err := JudgeBundleAt("/", []string{"System", "Applications", "Calculator.app"}, nil); err != nil || !j.Kept {
		t.Errorf("JudgeBundleAt with the real root: %+v %v", j, err)
	}
}
